package config

import (
	"testing"

	"github.com/roadrunner-server/http/v6/servers/fcgi"
	"github.com/roadrunner-server/http/v6/servers/http3"
	"github.com/roadrunner-server/http/v6/servers/https"
	"github.com/roadrunner-server/http/v6/servers/proxyprotocol"
	"github.com/roadrunner-server/tcplisten"
	"github.com/stretchr/testify/require"
)

func TestMultiAddressConfigValidation(t *testing.T) {
	tests := []struct {
		name    string
		cfg     *Config
		wantErr string
	}{
		{
			name: "http multiple addresses",
			cfg: &Config{
				Address: tcplisten.NewAddresses("127.0.0.1:8080", "[::1]:8080"),
			},
		},
		{
			name: "http duplicate address rejected",
			cfg: &Config{
				Address: tcplisten.NewAddresses("127.0.0.1:8080", "tcp://127.0.0.1:8080"),
			},
			wantErr: "duplicate listen address",
		},
		{
			name: "http malformed entry in slice rejected",
			cfg: &Config{
				Address: tcplisten.NewAddresses("127.0.0.1:8080", "bad"),
			},
			wantErr: "malformed http server address",
		},
		{
			name: "http3 only enabled",
			cfg: &Config{
				HTTP3Config: &http3.Config{Address: tcplisten.NewAddresses("127.0.0.1:8443", "[::1]:8443")},
			},
		},
		{
			name: "http3 empty address rejected",
			cfg: &Config{
				Address:     tcplisten.NewAddresses("127.0.0.1:8080"),
				HTTP3Config: &http3.Config{},
			},
			wantErr: "http3 address must not be empty",
		},
		{
			name: "http3 invalid port rejected",
			cfg: &Config{
				Address:     tcplisten.NewAddresses("127.0.0.1:8080"),
				HTTP3Config: &http3.Config{Address: tcplisten.NewAddresses("127.0.0.1:70000")},
			},
			wantErr: "value out of range",
		},
		{
			name: "fcgi duplicate address rejected",
			cfg: &Config{
				FCGIConfig: &fcgi.FCGI{Address: tcplisten.NewAddresses("tcp://127.0.0.1:9000", "127.0.0.1:9000")},
			},
			wantErr: "duplicate listen address",
		},
		{
			name: "proxy_protocol accepts multiple tcp addresses",
			cfg: &Config{
				Address:       tcplisten.NewAddresses("127.0.0.1:8080", "[::1]:8080"),
				ProxyProtocol: &proxyprotocol.Config{TrustedProxies: []string{"127.0.0.1"}},
			},
		},
		{
			name: "proxy_protocol rejects mixed tcp and unix",
			cfg: &Config{
				Address:       tcplisten.NewAddresses("127.0.0.1:8080", "unix:///tmp/http.sock"),
				ProxyProtocol: &proxyprotocol.Config{TrustedProxies: []string{"127.0.0.1"}},
			},
			wantErr: "requires a TCP listen address",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := tt.cfg.InitDefaults()
			if tt.wantErr != "" {
				require.ErrorContains(t, err, tt.wantErr)
				return
			}
			require.NoError(t, err)
		})
	}
}

func TestConfigEnableHelpers(t *testing.T) {
	cfg := &Config{}
	require.False(t, cfg.EnableHTTP())
	require.False(t, cfg.EnableTLS())
	require.False(t, cfg.EnableFCGI())
	require.False(t, cfg.EnableHTTP3())

	cfg.Address = tcplisten.NewAddresses("127.0.0.1:8080")
	cfg.SSLConfig = &https.SSL{Key: "k", Cert: "c"}
	cfg.FCGIConfig = &fcgi.FCGI{Address: tcplisten.NewAddresses("tcp://127.0.0.1:9000")}
	cfg.HTTP3Config = &http3.Config{Address: tcplisten.NewAddresses("127.0.0.1:8443")}
	require.True(t, cfg.EnableHTTP())
	require.True(t, cfg.EnableTLS())
	require.True(t, cfg.EnableFCGI())
	require.True(t, cfg.EnableHTTP3())
}
