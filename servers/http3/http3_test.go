package http3

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"io"
	"log/slog"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	quicHTTP3 "github.com/quic-go/quic-go/http3"
	"github.com/roadrunner-server/http/v6/api"
	"github.com/roadrunner-server/tcplisten"
)

// recordingMiddleware appends its name to trace when the wrapped chain runs.
type recordingMiddleware struct {
	name  string
	trace *[]string
}

func (m recordingMiddleware) Name() string { return m.name }

func (m recordingMiddleware) Middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		*m.trace = append(*m.trace, m.name)
		next.ServeHTTP(w, r)
	})
}

func testServer(t *testing.T, cfg *Config) *Server {
	t.Helper()

	srv, err := NewHTTP3server(http.NotFoundHandler(), nil, cfg, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	return srv.(*Server)
}

func TestNewHTTP3server_WithoutACME_UsesDefaultTLSConfig(t *testing.T) {
	srv := testServer(t, &Config{Address: tcplisten.NewAddresses("127.0.0.1:8443")})

	if srv.server.Addr != "127.0.0.1:8443" {
		t.Errorf("Addr = %q, want %q", srv.server.Addr, "127.0.0.1:8443")
	}
	if srv.server.TLSConfig == nil {
		t.Fatal("TLSConfig is nil")
	}
	for _, proto := range srv.server.TLSConfig.NextProtos {
		if proto == ACMETLS1Protocol {
			t.Errorf("NextProtos contains %q without an acme config", ACMETLS1Protocol)
		}
	}
}

func TestServe_MissingCertificate_ReturnsError(t *testing.T) {
	dir := t.TempDir()
	srv := testServer(t, &Config{
		Address: tcplisten.NewAddresses("127.0.0.1:0"),
		Cert:    filepath.Join(dir, "missing.pem"),
		Key:     filepath.Join(dir, "missing-key.pem"),
	})

	if err := srv.Serve(nil, nil); err == nil {
		t.Fatal("expected an error from LoadX509KeyPair")
	}
}

func TestServe_AppliesMiddlewareBeforeListening(t *testing.T) {
	var trace []string

	dir := t.TempDir()
	srv := testServer(t, &Config{
		Address: tcplisten.NewAddresses("127.0.0.1:0"),
		Cert:    filepath.Join(dir, "missing.pem"),
		Key:     filepath.Join(dir, "missing-key.pem"),
	})

	mdwr := map[string]api.Middleware{"outer": recordingMiddleware{name: "outer", trace: &trace}}
	if err := srv.Serve(mdwr, []string{"outer"}); err == nil {
		t.Fatal("expected an error from LoadX509KeyPair")
	}

	srv.server.Handler.ServeHTTP(httptest.NewRecorder(), httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/", nil))
	if len(trace) != 1 || trace[0] != "outer" {
		t.Errorf("trace = %v, want [outer]", trace)
	}
}

func TestApplyMiddleware_OrderPreservedAndUnknownSkipped(t *testing.T) {
	var trace []string

	server := &quicHTTP3.Server{Handler: http.NotFoundHandler()}
	mdwr := map[string]api.Middleware{
		"first":  recordingMiddleware{name: "first", trace: &trace},
		"second": recordingMiddleware{name: "second", trace: &trace},
	}

	applyMiddleware(server, mdwr, []string{"first", "second", "missing"}, slog.New(slog.DiscardHandler))
	server.Handler.ServeHTTP(httptest.NewRecorder(), httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/", nil))

	if len(trace) != 2 || trace[0] != "first" || trace[1] != "second" {
		t.Errorf("trace = %v, want [first second]", trace)
	}
}

func TestServer_ExposesUnderlyingHTTP3Server(t *testing.T) {
	srv := testServer(t, &Config{Address: tcplisten.NewAddresses("127.0.0.1:8443")})

	if _, ok := srv.Server().(*quicHTTP3.Server); !ok {
		t.Fatalf("Server() = %T, want *http3.Server", srv.Server())
	}
}

func TestStop_IsIdempotent(t *testing.T) {
	srv := testServer(t, &Config{Address: tcplisten.NewAddresses("127.0.0.1:8443")})

	srv.Stop()
	srv.Stop()
}

func TestServe_MultipleAddresses(t *testing.T) {
	certPath, keyPath, roots := writeTestCert(t)
	addr1 := freeUDPAddr(t, "udp4", "127.0.0.1:0")
	addr2 := freeUDPAddr(t, "udp4", "127.0.0.1:0")

	cfg := &Config{
		Address: tcplisten.NewAddresses(addr1, addr2),
		Cert:    certPath,
		Key:     keyPath,
	}
	if err := cfg.Valid(); err != nil {
		t.Fatal(err)
	}

	srv := testServer(t, cfg)
	srv.server.Handler = http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, "ok")
	})

	errCh := make(chan error, 1)
	var wg sync.WaitGroup
	wg.Go(func() {
		errCh <- srv.Serve(nil, nil)
	})
	t.Cleanup(func() {
		srv.Stop()
		wg.Wait()
	})

	tr := &quicHTTP3.Transport{
		TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS13, RootCAs: roots},
	}
	t.Cleanup(func() { _ = tr.Close() })

	for _, addr := range []string{addr1, addr2} {
		var ok bool
		for range 50 {
			req, reqErr := http.NewRequestWithContext(t.Context(), http.MethodGet, "https://"+addr, nil)
			if reqErr != nil {
				t.Fatal(reqErr)
			}
			resp, doErr := tr.RoundTrip(req)
			if doErr == nil {
				body, readErr := io.ReadAll(resp.Body)
				_ = resp.Body.Close()
				if readErr == nil && resp.StatusCode == http.StatusOK && string(body) == "ok" {
					ok = true
					break
				}
			}
			time.Sleep(20 * time.Millisecond)
		}
		if !ok {
			t.Fatalf("http3 address %s did not respond", addr)
		}
	}

	srv.Stop()
	if err := <-errCh; err != nil {
		t.Fatalf("Serve() = %v", err)
	}
}

func freeUDPAddr(t *testing.T, network, address string) string {
	t.Helper()
	conn, err := new(net.ListenConfig).ListenPacket(t.Context(), network, address)
	if err != nil {
		t.Fatal(err)
	}
	addr := conn.LocalAddr().String()
	_ = conn.Close()
	return addr
}

func writeTestCert(t *testing.T) (string, string, *x509.CertPool) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: "localhost"},
		NotBefore:    time.Now().Add(-time.Minute),
		NotAfter:     time.Now().Add(time.Hour),
		DNSNames:     []string{"localhost"},
		IPAddresses:  []net.IP{net.IPv4(127, 0, 0, 1)},
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	keyDER, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	certPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	dir := t.TempDir()
	certPath := filepath.Join(dir, "server.pem")
	keyPath := filepath.Join(dir, "server.key")
	if err = os.WriteFile(certPath, certPEM, 0o600); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(keyPath, pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: keyDER}), 0o600); err != nil {
		t.Fatal(err)
	}
	roots := x509.NewCertPool()
	roots.AppendCertsFromPEM(certPEM)
	return certPath, keyPath, roots
}
