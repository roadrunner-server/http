package config

import (
	"runtime"
	"testing"

	"github.com/roadrunner-server/http/v6/servers/fcgi"
	"github.com/roadrunner-server/http/v6/servers/proxyprotocol"
	"github.com/roadrunner-server/tcplisten"
	"github.com/stretchr/testify/require"
)

func TestUnixSocketValidation(t *testing.T) {
	for _, field := range []string{"http.unix_socket", "http.fcgi.unix_socket"} {
		op := "validation"
		if field == "http.fcgi.unix_socket" {
			op = field
		}
		for _, tt := range []struct {
			name      string
			addresses []string
			options   *tcplisten.UnixSocketOptions
			wantErr   string
		}{
			{name: "TCP defaults", addresses: []string{"127.0.0.1:0"}},
			{name: "UNIX defaults", addresses: []string{"unix://http.sock"}},
			{name: "disabled defaults"},
			{name: "empty options", addresses: []string{"unix://http.sock"}, options: &tcplisten.UnixSocketOptions{}},
			{name: "mode and zero IDs", addresses: []string{"unix://http.sock"}, options: &tcplisten.UnixSocketOptions{Mode: "0660", UID: new(int), GID: new(int)}},
			{name: "mixed TCP and UNIX options", addresses: []string{"127.0.0.1:0", "unix://http.sock"}, options: &tcplisten.UnixSocketOptions{Mode: "0660"}},
			{name: "TCP options", addresses: []string{"tcp://127.0.0.1:0"}, options: &tcplisten.UnixSocketOptions{}, wantErr: "filesystem unix:// address"},
			{name: "disabled options", options: &tcplisten.UnixSocketOptions{}, wantErr: "filesystem unix:// address"},
			{name: "empty UNIX path", addresses: []string{"unix://"}, options: &tcplisten.UnixSocketOptions{}, wantErr: "filesystem unix:// address"},
			{name: "short mode", addresses: []string{"unix://http.sock"}, options: &tcplisten.UnixSocketOptions{Mode: "660"}, wantErr: "invalid unix socket mode"},
			{name: "invalid octal mode", addresses: []string{"unix://http.sock"}, options: &tcplisten.UnixSocketOptions{Mode: "0999"}, wantErr: "invalid unix socket mode"},
			{name: "negative UID", addresses: []string{"unix://http.sock"}, options: &tcplisten.UnixSocketOptions{UID: new(-1)}, wantErr: "invalid unix socket uid"},
			{name: "negative GID", addresses: []string{"unix://http.sock"}, options: &tcplisten.UnixSocketOptions{GID: new(-1)}, wantErr: "invalid unix socket gid"},
			{name: "abstract address", addresses: []string{"unix://@http"}, options: &tcplisten.UnixSocketOptions{}},
		} {
			t.Run(field+"/"+tt.name, func(t *testing.T) {
				cfg := &Config{Address: tcplisten.NewAddresses("127.0.0.1:0"), FCGIConfig: &fcgi.FCGI{Address: tcplisten.NewAddresses("127.0.0.1:0")}}
				if field == "http.unix_socket" {
					cfg.Address, cfg.UnixSocket = tcplisten.NewAddresses(tt.addresses...), tt.options
				} else {
					cfg.FCGIConfig.Address, cfg.FCGIConfig.UnixSocket = tcplisten.NewAddresses(tt.addresses...), tt.options
				}
				wantErr := tt.wantErr
				if runtime.GOOS == "linux" && len(tt.addresses) == 1 && tt.addresses[0] == "unix://@http" {
					wantErr = "filesystem unix:// address"
				}
				if runtime.GOOS == "windows" && tt.options != nil {
					wantErr = "unix socket attributes are not supported on Windows"
				}
				err := cfg.InitDefaults()
				if wantErr != "" {
					require.ErrorContains(t, err, op)
					require.ErrorContains(t, err, wantErr)
				} else {
					require.NoError(t, err)
				}
			})
		}
	}
}

func TestUnixSocketDefaults(t *testing.T) {
	cfg := &Config{
		Address:    tcplisten.NewAddresses("unix://http.sock"),
		FCGIConfig: &fcgi.FCGI{Address: tcplisten.NewAddresses("unix://fcgi.sock")},
		UID:        123, GID: 456,
	}
	require.NoError(t, cfg.InitDefaults())
	require.Nil(t, cfg.UnixSocket)
	require.Nil(t, cfg.FCGIConfig.UnixSocket)
}

func TestUnixSocketRejectsProxyProtocol(t *testing.T) {
	cfg := &Config{
		Address:       tcplisten.NewAddresses("unix://http.sock"),
		UnixSocket:    &tcplisten.UnixSocketOptions{Mode: "0660"},
		ProxyProtocol: &proxyprotocol.Config{TrustedProxies: []string{"127.0.0.1"}},
	}
	err := cfg.InitDefaults()
	require.ErrorContains(t, err, "http.proxy_protocol")
	require.ErrorContains(t, err, "TCP listen")
}
