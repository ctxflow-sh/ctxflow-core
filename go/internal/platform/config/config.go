// Package config reads the process configuration from the environment.
package config

import (
	"errors"
	"fmt"
	"net"
	"net/url"
	"strconv"

	"github.com/caarlos0/env/v11"
)

// Serve is the configuration of the serve command.
type Serve struct {
	// DatabaseURL is the Postgres URL of the application role.
	DatabaseURL string `env:"CTXFLOW_DATABASE_URL,required,notEmpty"`
	// Host is the listen interface; empty means all interfaces. NITRO_HOST wins over HOST, as in the Node server.
	Host string `env:"HOST"`
	// Port is the listen port. NITRO_PORT wins over PORT, as in the Node server.
	Port string `env:"PORT" envDefault:"3000"`

	NitroHost string `env:"NITRO_HOST"`
	NitroPort string `env:"NITRO_PORT"`
}

// Addr returns the host:port the HTTP server listens on.
func (c Serve) Addr() string {
	host, port := c.Host, c.Port
	if c.NitroHost != "" {
		host = c.NitroHost
	}
	if c.NitroPort != "" {
		port = c.NitroPort
	}
	return net.JoinHostPort(host, port)
}

// LoadServe reads and validates the serve configuration. It reports every
// problem at once, joined in one error.
func LoadServe() (Serve, error) {
	var cfg Serve
	err := env.Parse(&cfg)
	return cfg, errors.Join(err, cfg.validate())
}

func (c Serve) validate() error {
	var errs []error
	if c.DatabaseURL != "" {
		if u, err := url.Parse(c.DatabaseURL); err != nil || (u.Scheme != "postgres" && u.Scheme != "postgresql") {
			errs = append(errs, errors.New("CTXFLOW_DATABASE_URL must be a postgres:// or postgresql:// URL"))
		}
	}
	for name, value := range map[string]string{"PORT": c.Port, "NITRO_PORT": c.NitroPort} {
		if value == "" {
			continue
		}
		if n, err := strconv.Atoi(value); err != nil || n < 0 || n > 65535 {
			errs = append(errs, fmt.Errorf("%s must be a port number (0-65535), got %q", name, value))
		}
	}
	return errors.Join(errs...)
}
