//go:build linux || darwin || freebsd

package tests

import (
	"context"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"tests/helpers"
	mocklogger "tests/mock"

	rrconfig "github.com/roadrunner-server/config/v6"
	httpPlugin "github.com/roadrunner-server/http/v6"
	"github.com/roadrunner-server/server/v6"
	"github.com/stretchr/testify/require"
)

func TestMultiAddressYAMLConfig(t *testing.T) {
	cert, key, _ := proxyProtocolTLS(t)

	for _, tt := range []struct {
		name    string
		yaml    string
		wantErr string
	}{
		{
			name: "http and fcgi arrays",
			yaml: `version: "3"
http:
  address:
    - 127.0.0.1:8080
    - "[::1]:8080"
    - unix:///tmp/a,b.sock
  unix_socket:
    mode: "0660"
  fcgi:
    address:
      - tcp://127.0.0.1:9000
      - unix:///tmp/fcgi.sock
    unix_socket:
      mode: "0600"
`,
		},
		{
			name: "ssl empty array uses default",
			yaml: fmt.Sprintf(`version: "3"
http:
  address: []
  ssl:
    address: []
    cert: %q
    key: %q
`, cert, key),
		},
		{
			name: "http3 array",
			yaml: fmt.Sprintf(`version: "3"
http:
  http3:
    address:
      - 127.0.0.1:8443
      - "[::1]:8443"
    cert: %q
    key: %q
`, cert, key),
		},
		{
			name: "http3 empty array rejected",
			yaml: fmt.Sprintf(`version: "3"
http:
  address: 127.0.0.1:8080
  http3:
    address: []
    cert: %q
    key: %q
`, cert, key),
			wantErr: "http3 address must not be empty",
		},
		{
			name: "all empty arrays rejected",
			yaml: `version: "3"
http:
  address: []
`,
			wantErr: "no method has been specified",
		},
		{
			name: "ssl redirect same port accepted",
			yaml: fmt.Sprintf(`version: "3"
http:
  address: 127.0.0.1:8080
  ssl:
    address:
      - 127.0.0.1:8443
      - "[::1]:8443"
    redirect: true
    cert: %q
    key: %q
`, cert, key),
		},
		{
			name: "ssl redirect mismatched ports rejected",
			yaml: fmt.Sprintf(`version: "3"
http:
  address: 127.0.0.1:8080
  ssl:
    address:
      - 127.0.0.1:8443
      - "[::1]:9443"
    redirect: true
    cert: %q
    key: %q
`, cert, key),
			wantErr: "redirect requires all http.ssl.address entries to use the same port",
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), ".rr.yaml")
			require.NoError(t, os.WriteFile(path, []byte(tt.yaml), 0o600))
			provider := &rrconfig.Plugin{Path: path}
			require.NoError(t, provider.Init())

			logger := mocklogger.NewLogger(slog.New(slog.DiscardHandler))
			err := new(httpPlugin.Plugin).Init(provider, logger, new(server.Plugin))
			if tt.wantErr != "" {
				require.ErrorContains(t, err, tt.wantErr)
				return
			}
			require.NoError(t, err)
		})
	}
}

func TestMultiAddressHTTPServe(t *testing.T) {
	dir, err := os.MkdirTemp("/tmp", "rr-http-multi-")
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, os.RemoveAll(dir)) })

	addr4 := freeAddr(t, "tcp4", "127.0.0.1:0")
	sockPath := filepath.Join(dir, "http,comma.sock")
	addrs := []string{addr4, "unix://" + sockPath}

	var addr6 string
	if ln6, err6 := new(net.ListenConfig).Listen(t.Context(), "tcp6", "[::1]:0"); err6 == nil {
		addr6 = ln6.Addr().String()
		_ = ln6.Close()
		addrs = append(addrs, addr6)
	}

	addrYAML := ""
	for _, a := range addrs {
		addrYAML += fmt.Sprintf("    - %q\n", a)
	}

	cfgYAML := fmt.Sprintf(`version: "3"
server:
  command: "php php_test_files/http/client.php echo pipes"
  relay: pipes
http:
  address:
%s  unix_socket:
    mode: "0660"
  pool:
    num_workers: 1
    allocate_timeout: 5s
    destroy_timeout: 1s
`, addrYAML)

	_, stop := helpers.Start(t, "", []any{&server.Plugin{}, &httpPlugin.Plugin{}},
		helpers.WithInlineConfig(cfgYAML),
		helpers.WithTCPProbe(addr4),
	)
	helpers.WaitListener(t, "unix", sockPath)
	if addr6 != "" {
		helpers.WaitListener(t, "tcp", addr6)
	}

	helpers.AssertGet(t, "http://"+addr4+"?hello=v4", http.StatusCreated, "V4")
	if addr6 != "" {
		helpers.AssertGet(t, "http://"+addr6+"?hello=v6", http.StatusCreated, "V6")
	}

	unixClient := &http.Client{
		Timeout: 5 * time.Second,
		Transport: &http.Transport{
			DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
				return new(net.Dialer).DialContext(ctx, "unix", sockPath)
			},
		},
	}
	t.Cleanup(unixClient.CloseIdleConnections)
	res := clientGet(t, unixClient, "http://localhost/?hello=unix")
	require.Equal(t, http.StatusCreated, res.StatusCode)
	require.Equal(t, "UNIX", res.Body)

	info, err := os.Stat(sockPath)
	require.NoError(t, err)
	require.Equal(t, os.FileMode(0o660), info.Mode().Perm())

	stop()
	_, err = os.Stat(sockPath)
	require.ErrorIs(t, err, os.ErrNotExist)
}

func freeAddr(t *testing.T, network, address string) string {
	t.Helper()
	ln, err := new(net.ListenConfig).Listen(t.Context(), network, address)
	require.NoError(t, err)
	addr := ln.Addr().String()
	require.NoError(t, ln.Close())
	return addr
}
