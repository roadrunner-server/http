package https

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"fmt"
	"io"
	"log/slog"
	"math/big"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/roadrunner-server/http/v6/api"
	"github.com/roadrunner-server/http/v6/servers/proxyprotocol"
	"github.com/roadrunner-server/tcplisten"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// testChain is a throwaway certificate chain: a self-signed CA and a leaf signed
// by it. Keeping the fixtures in-process means the package has no dependency on
// files generated outside the module.
type testChain struct {
	caPEM   []byte
	certPEM []byte
	keyPEM  []byte
}

// chainPaths locates the PEM files of a chain written to disk.
type chainPaths struct {
	rootCA string
	cert   string
	key    string
}

func newTestChain() (*testChain, error) {
	notBefore := time.Now().Add(-time.Hour)
	notAfter := time.Now().Add(time.Hour)

	caKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, err
	}

	caTemplate := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: "roadrunner http test root"},
		NotBefore:             notBefore,
		NotAfter:              notAfter,
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageDigitalSignature,
		BasicConstraintsValid: true,
		IsCA:                  true,
	}

	caDER, err := x509.CreateCertificate(rand.Reader, caTemplate, caTemplate, &caKey.PublicKey, caKey)
	if err != nil {
		return nil, err
	}

	caCert, err := x509.ParseCertificate(caDER)
	if err != nil {
		return nil, err
	}

	leafKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, err
	}

	leafTemplate := &x509.Certificate{
		SerialNumber: big.NewInt(2),
		Subject:      pkix.Name{CommonName: "localhost"},
		NotBefore:    notBefore,
		NotAfter:     notAfter,
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		DNSNames:     []string{"localhost"},
		IPAddresses:  []net.IP{net.ParseIP("127.0.0.1"), net.IPv6loopback},
	}

	leafDER, err := x509.CreateCertificate(rand.Reader, leafTemplate, caCert, &leafKey.PublicKey, caKey)
	if err != nil {
		return nil, err
	}

	leafKeyDER, err := x509.MarshalPKCS8PrivateKey(leafKey)
	if err != nil {
		return nil, err
	}

	return &testChain{
		caPEM:   pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: caDER}),
		certPEM: pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: leafDER}),
		keyPEM:  pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: leafKeyDER}),
	}, nil
}

// writeTestChain generates a chain and materializes it in the test's own temp
// dir. P-256 keygen is fast enough that caching it across tests is not worth a
// package-level variable.
func writeTestChain(t *testing.T) chainPaths {
	t.Helper()

	chain, err := newTestChain()
	require.NoError(t, err)

	dir := t.TempDir()
	paths := chainPaths{
		rootCA: filepath.Join(dir, "rootCA.pem"),
		cert:   filepath.Join(dir, "server.pem"),
		key:    filepath.Join(dir, "server-key.pem"),
	}

	require.NoError(t, os.WriteFile(paths.rootCA, chain.caPEM, 0o600))
	require.NoError(t, os.WriteFile(paths.cert, chain.certPEM, 0o600))
	require.NoError(t, os.WriteFile(paths.key, chain.keyPEM, 0o600))

	return paths
}

// markerHandler is comparable by pointer, which http.HandlerFunc is not.
type markerHandler struct{}

func (h *markerHandler) ServeHTTP(http.ResponseWriter, *http.Request) {}

// namedMiddleware replaces the wrapped handler with a fixed one so the test can
// assert by identity which handler ended up on the server.
type namedMiddleware struct {
	name        string
	replacement http.Handler
}

func (m *namedMiddleware) Name() string { return m.name }

func (m *namedMiddleware) Middleware(_ http.Handler) http.Handler { return m.replacement }

func discardLogger() *slog.Logger { return slog.New(slog.DiscardHandler) }

func newTestServer(t *testing.T, cfg *SSL, cfgHTTP2 *HTTP2) *http.Server {
	t.Helper()

	srv, err := NewHTTPSServer(http.NotFoundHandler(), cfg, cfgHTTP2, nil, discardLogger())
	require.NoError(t, err)

	https, ok := srv.Server().(*http.Server)
	require.True(t, ok)

	return https
}

func TestNewHTTPSServerAuthType(t *testing.T) {
	tests := []struct {
		name     string
		authType ClientAuthType
		want     tls.ClientAuthType
	}{
		{"no client cert", NoClientCert, tls.NoClientCert},
		{"request client cert", RequestClientCert, tls.RequestClientCert},
		{"require any client cert", RequireAnyClientCert, tls.RequireAnyClientCert},
		{"verify client cert if given", VerifyClientCertIfGiven, tls.VerifyClientCertIfGiven},
		{"require and verify client cert", RequireAndVerifyClientCert, tls.RequireAndVerifyClientCert},
		{"unknown auth type falls back", ClientAuthType("garbage"), tls.NoClientCert},
		{"empty auth type falls back", "", tls.NoClientCert},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			https := newTestServer(t, &SSL{
				Address:  tcplisten.NewAddresses("127.0.0.1:8443"),
				Port:     8443,
				RootCA:   writeTestChain(t).rootCA,
				AuthType: tt.authType,
			}, nil)

			assert.NotNil(t, https.TLSConfig.ClientCAs)
			assert.Equal(t, tt.want, https.TLSConfig.ClientAuth)
		})
	}
}

// Without a root CA the client auth block is skipped entirely.
func TestNewHTTPSServerNoRootCA(t *testing.T) {
	https := newTestServer(t, &SSL{
		Address:  tcplisten.NewAddresses("127.0.0.1:8443"),
		Port:     8443,
		AuthType: RequireAndVerifyClientCert,
	}, nil)

	assert.Nil(t, https.TLSConfig.ClientCAs)
	assert.Equal(t, tls.NoClientCert, https.TLSConfig.ClientAuth)
	assert.Equal(t, "127.0.0.1:8443", https.Addr)
}

func TestNewHTTPSServerRootCAErrors(t *testing.T) {
	garbage := filepath.Join(t.TempDir(), "garbage.pem")
	require.NoError(t, os.WriteFile(garbage, []byte("not a pem"), 0o600))

	tests := []struct {
		name    string
		rootCA  string
		wantErr string
	}{
		{"missing file", filepath.Join(t.TempDir(), "absent.pem"), "no such file or directory"},
		{"not a pem", garbage, "could not append Certs from PEM"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv, err := NewHTTPSServer(http.NotFoundHandler(), &SSL{
				Address: tcplisten.NewAddresses("127.0.0.1:8443"),
				Port:    8443,
				RootCA:  tt.rootCA,
			}, nil, nil, discardLogger())

			require.Error(t, err)
			assert.Nil(t, srv)
			assert.Contains(t, err.Error(), tt.wantErr)
		})
	}
}

func TestNewHTTPSServerHTTP2(t *testing.T) {
	tests := []struct {
		name    string
		cfg     *HTTP2
		wantH2C bool
	}{
		{"nil config", nil, false},
		{"h2c disabled", &HTTP2{H2C: false, MaxConcurrentStreams: 42}, false},
		{"h2c enabled", &HTTP2{H2C: true, MaxConcurrentStreams: 42}, true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			https := newTestServer(t, &SSL{Address: tcplisten.NewAddresses("127.0.0.1:8443"), Port: 8443}, tt.cfg)

			assert.Equal(t, tt.wantH2C, tt.cfg.EnableHTTP2())
			if !tt.wantH2C {
				assert.Nil(t, https.Protocols)
				assert.Nil(t, https.HTTP2)
				return
			}

			require.NotNil(t, https.Protocols)
			assert.True(t, https.Protocols.HTTP1())
			assert.True(t, https.Protocols.HTTP2())
			assert.False(t, https.Protocols.UnencryptedHTTP2())
			require.NotNil(t, https.HTTP2)
			assert.Equal(t, 42, https.HTTP2.MaxConcurrentStreams)
		})
	}
}

func TestApplyMiddleware(t *testing.T) {
	replacement := &markerHandler{}
	known := &namedMiddleware{name: "known", replacement: replacement}

	t.Run("unknown name is skipped and logged", func(t *testing.T) {
		var logBuf bytes.Buffer
		original := &markerHandler{}
		srv := &http.Server{Handler: original, ReadHeaderTimeout: time.Minute}

		applyMiddleware(srv, map[string]api.Middleware{}, []string{"nope"}, slog.New(slog.NewTextHandler(&logBuf, nil)))

		assert.Same(t, original, srv.Handler)
		assert.Contains(t, logBuf.String(), "requested middleware does not exist")
	})

	t.Run("known name replaces the handler", func(t *testing.T) {
		srv := &http.Server{Handler: &markerHandler{}, ReadHeaderTimeout: time.Minute}

		applyMiddleware(srv, map[string]api.Middleware{"known": known}, []string{"known"}, discardLogger())

		assert.Same(t, replacement, srv.Handler)
	})
}

// A malformed DSN is rejected by the listener factory before anything binds.
func TestServeBadAddress(t *testing.T) {
	cfg := &SSL{Address: tcplisten.NewAddresses("invalid://127.0.0.1:8443"), Port: 8443}

	srv, err := NewHTTPSServer(http.NotFoundHandler(), cfg, nil, nil, discardLogger())
	require.NoError(t, err)

	err = srv.Serve(map[string]api.Middleware{"known": &namedMiddleware{
		name:        "known",
		replacement: http.NotFoundHandler(),
	}}, []string{"known"})

	require.Error(t, err)
	assert.Contains(t, err.Error(), "invalid protocol")
}

func TestServeClosesListenerOnSetupError(t *testing.T) {
	for _, mode := range []string{"disabled", "enabled", "uninitialized"} {
		t.Run(mode, func(t *testing.T) {
			listener, err := new(net.ListenConfig).Listen(t.Context(), "tcp", "127.0.0.1:0")
			require.NoError(t, err)
			address := listener.Addr().String()
			require.NoError(t, listener.Close())

			cfg := &SSL{Address: tcplisten.NewAddresses(address), Cert: "missing.pem", Key: "missing.key"}
			if mode != "disabled" {
				cfg.ProxyProtocol = &proxyprotocol.Config{TrustedProxies: []string{"127.0.0.1"}}
				if mode == "enabled" {
					require.NoError(t, cfg.InitDefaults())
				}
			}
			srv, err := NewHTTPSServer(http.NotFoundHandler(), cfg, nil, nil, discardLogger())
			require.NoError(t, err)
			require.Error(t, srv.Serve(nil, nil))

			// ServeTLS can fail before net/http takes ownership of the listener.
			listener, err = new(net.ListenConfig).Listen(t.Context(), "tcp", address)
			require.NoError(t, err)
			require.NoError(t, listener.Close())
		})
	}
}

func TestServeMultipleAddresses(t *testing.T) {
	chain := writeTestChain(t)
	caPEM, err := os.ReadFile(chain.rootCA)
	require.NoError(t, err)
	roots := x509.NewCertPool()
	require.True(t, roots.AppendCertsFromPEM(caPEM))

	addrs := []string{freeTCPAddr(t, "tcp4", "127.0.0.1:0"), freeTCPAddr(t, "tcp4", "127.0.0.1:0")}
	if hasIPv6Loopback(t) {
		addrs = append(addrs, freeTCPAddr(t, "tcp6", "[::1]:0"))
	}

	cfg := &SSL{
		Address: tcplisten.NewAddresses(addrs...),
		Cert:    chain.cert,
		Key:     chain.key,
	}
	require.NoError(t, cfg.InitDefaults())
	require.NoError(t, cfg.Valid())

	srv, err := NewHTTPSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, "ok")
	}), cfg, &HTTP2{H2C: true, MaxConcurrentStreams: 16}, nil, discardLogger())
	require.NoError(t, err)

	errCh := make(chan error, 1)
	var wg sync.WaitGroup
	wg.Go(func() {
		errCh <- srv.Serve(nil, nil)
	})
	t.Cleanup(func() {
		srv.Stop()
		wg.Wait()
	})

	client := &http.Client{
		Timeout: 5 * time.Second,
		Transport: &http.Transport{
			TLSClientConfig:   &tls.Config{MinVersion: tls.VersionTLS12, RootCAs: roots},
			ForceAttemptHTTP2: true,
		},
	}
	t.Cleanup(client.CloseIdleConnections)

	for _, addr := range addrs {
		require.Eventually(t, func() bool {
			req, reqErr := http.NewRequestWithContext(t.Context(), http.MethodGet, "https://"+addr, nil)
			if reqErr != nil {
				return false
			}
			resp, doErr := client.Do(req)
			if doErr != nil {
				return false
			}
			body, readErr := io.ReadAll(resp.Body)
			_ = resp.Body.Close()
			return readErr == nil && resp.StatusCode == http.StatusOK && string(body) == "ok"
		}, 5*time.Second, 20*time.Millisecond, fmt.Sprintf("https listener %s did not answer", addr))
	}

	srv.Stop()
	require.NoError(t, <-errCh)
}

func freeTCPAddr(t *testing.T, network, address string) string {
	t.Helper()
	ln, err := new(net.ListenConfig).Listen(t.Context(), network, address)
	require.NoError(t, err)
	addr := ln.Addr().String()
	require.NoError(t, ln.Close())
	return addr
}

func hasIPv6Loopback(t *testing.T) bool {
	t.Helper()
	ln, err := new(net.ListenConfig).Listen(t.Context(), "tcp6", "[::1]:0")
	if err != nil {
		return false
	}
	_ = ln.Close()
	return true
}
