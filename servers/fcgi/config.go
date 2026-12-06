package fcgi

import (
	"strings"

	"github.com/roadrunner-server/errors"
	"github.com/roadrunner-server/tcplisten"
)

// FCGI for FastCGI server.
type FCGI struct {
	// Address and port to handle as http server.
	Address tcplisten.Addresses `mapstructure:"address"`
	// UnixSocket sets attributes on the FastCGI UNIX socket only.
	UnixSocket *tcplisten.UnixSocketOptions `mapstructure:"unix_socket"`
}

// Valid validates the FastCGI listen addresses and socket options.
func (c *FCGI) Valid() error {
	if err := c.UnixSocket.ValidateAddresses(c.Address.Slice()); err != nil {
		return errors.E(errors.Op("http.fcgi.unix_socket"), err)
	}
	if c.Address.IsEmpty() {
		return nil
	}
	if err := tcplisten.ValidateAddresses(c.Address.Slice()); err != nil {
		return errors.E(errors.Op("http.fcgi"), err)
	}
	for _, addr := range c.Address.Slice() {
		if !strings.Contains(addr, ":") {
			return errors.E(errors.Op("http.fcgi"), errors.Str("malformed fcgi server address"))
		}
	}
	return nil
}
