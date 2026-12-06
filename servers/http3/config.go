package http3

import (
	"net"
	"strconv"

	"github.com/roadrunner-server/errors"
	"github.com/roadrunner-server/tcplisten"
)

// Config configures the HTTP/3 QUIC listener.
type Config struct {
	// Address is one or more UDP addresses to listen on.
	Address tcplisten.Addresses `mapstructure:"address"`
	// Key defined private server key.
	Key string `mapstructure:"key"`
	// Cert is https certificate.
	Cert string `mapstructure:"cert"`
}

// Valid validates the HTTP/3 configuration.
func (c *Config) Valid() error {
	const op = errors.Op("http3_valid")
	if c.Address.IsEmpty() {
		return errors.E(op, errors.Str("http3 address must not be empty"))
	}
	if err := tcplisten.ValidateAddresses(c.Address.Slice()); err != nil {
		return errors.E(op, err)
	}
	for _, addr := range c.Address.Slice() {
		_, portStr, err := net.SplitHostPort(addr)
		if err != nil {
			return errors.E(op, err)
		}
		if _, err = strconv.ParseUint(portStr, 10, 16); err != nil {
			return errors.E(op, err)
		}
	}
	return nil
}
