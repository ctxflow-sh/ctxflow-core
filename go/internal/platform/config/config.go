// Package config reads the process configuration from the environment.
package config

import (
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"strconv"
	"strings"

	"github.com/caarlos0/env/v11"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/mail"
)

// Serve is the configuration of the serve command.
type Serve struct {
	// DatabaseURL is the Postgres URL of the application role.
	DatabaseURL string `env:"CTXFLOW_DATABASE_URL"`
	// AuthSecret signs the session cookie, as in the Node server (better-auth).
	AuthSecret string `env:"BETTER_AUTH_SECRET"`
	// BaseURL is the public URL of the app: https, or http for localhost.
	BaseURL string `env:"BETTER_AUTH_URL"`
	// InstanceAdmins lists the emails of the instance administrators, separated by commas.
	InstanceAdmins string `env:"CTXFLOW_INSTANCE_ADMINS"`
	// AuthMethods is the list of sign-in methods, "password" and "magic-link" (CTXFLOW_AUTH_METHODS); empty is the default.
	AuthMethods string `env:"CTXFLOW_AUTH_METHODS"`
	// Signup is "open" or "closed" (CTXFLOW_SIGNUP); empty means closed.
	Signup string `env:"CTXFLOW_SIGNUP"`
	// TrustedIPHeader names the header that the reverse proxy sets with the client address.
	TrustedIPHeader string `env:"CTXFLOW_TRUSTED_IP_HEADER"`
	// Mail is the transport of the sign-in and confirmation emails.
	Mail mail.Config
	// Google and GitHub are the optional social sign-in providers, each on when both values are set.
	GoogleClientID     string `env:"CTXFLOW_GOOGLE_CLIENT_ID"`
	GoogleClientSecret string `env:"CTXFLOW_GOOGLE_CLIENT_SECRET"`
	GitHubClientID     string `env:"CTXFLOW_GITHUB_CLIENT_ID"`
	GitHubClientSecret string `env:"CTXFLOW_GITHUB_CLIENT_SECRET"`
	// ServiceKeyMaxDays is the longest life of a service key, in days; empty means the default of 90.
	ServiceKeyMaxDays string `env:"CTXFLOW_SERVICE_KEY_MAX_DAYS"`
	// Jobs is "off" to stop this process from running the background jobs (an external scheduler runs
	// `ctxflow sweep` instead); empty or "on" runs them.
	Jobs string `env:"CTXFLOW_JOBS"`
	// SPADir is a directory with the built web app; empty serves the copy embedded in the binary.
	SPADir string `env:"CTXFLOW_SPA_DIR"`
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

// JobsEnabled reports whether this process runs the background jobs.
func (c Serve) JobsEnabled() bool { return c.Jobs != "off" }

// Sweep is the configuration of the sweep command.
type Sweep struct {
	// DatabaseURL is the Postgres URL of the application role.
	DatabaseURL string `env:"CTXFLOW_DATABASE_URL"`
}

// LoadSweep reads and validates the sweep configuration.
func LoadSweep() (Sweep, error) {
	var cfg Sweep
	err := env.Parse(&cfg)
	cfg.DatabaseURL = strings.TrimSpace(cfg.DatabaseURL)
	if u, perr := url.Parse(cfg.DatabaseURL); cfg.DatabaseURL == "" || perr != nil || (u.Scheme != "postgres" && u.Scheme != "postgresql") {
		err = errors.Join(err, errors.New("CTXFLOW_DATABASE_URL is required: a postgres:// or postgresql:// URL"))
	}
	return cfg, err
}

// LoadServe reads and validates the serve configuration. It reports every
// problem at once, joined in one error.
func LoadServe() (Serve, error) {
	var cfg Serve
	err := env.Parse(&cfg)
	cfg.DatabaseURL = strings.TrimSpace(cfg.DatabaseURL)
	cfg.BaseURL = strings.TrimRight(strings.TrimSpace(cfg.BaseURL), "/")
	return cfg, errors.Join(err, cfg.validate())
}

func (c Serve) validate() error {
	var errs []error
	dbURL := strings.TrimSpace(c.DatabaseURL)
	if dbURL == "" {
		errs = append(errs, errors.New("CTXFLOW_DATABASE_URL is required (Postgres URL of the application role)"))
	} else if u, err := url.Parse(dbURL); err != nil || (u.Scheme != "postgres" && u.Scheme != "postgresql") {
		errs = append(errs, errors.New("CTXFLOW_DATABASE_URL must be a postgres:// or postgresql:// URL"))
	}
	errs = append(errs, c.validateAuth()...)
	if c.Jobs != "" && c.Jobs != "on" && c.Jobs != "off" {
		errs = append(errs, fmt.Errorf("CTXFLOW_JOBS must be on or off, got %q", c.Jobs))
	}
	errs = append(errs, c.validateSPADir())
	ports := []struct{ name, value string }{{"PORT", c.Port}, {"NITRO_PORT", c.NitroPort}}
	for _, p := range ports {
		if p.value == "" {
			continue
		}
		if n, err := strconv.Atoi(p.value); err != nil || n < 0 || n > 65535 {
			errs = append(errs, fmt.Errorf("%s must be a port number (0-65535), got %q", p.name, p.value))
		}
	}
	return errors.Join(errs...)
}

// validateSPADir checks that CTXFLOW_SPA_DIR, when set, is an existing directory.
func (c Serve) validateSPADir() error {
	if c.SPADir == "" {
		return nil
	}
	if info, err := os.Stat(c.SPADir); err != nil || !info.IsDir() {
		return fmt.Errorf("CTXFLOW_SPA_DIR must be an existing directory, got %q", c.SPADir)
	}
	return nil
}

// minSecretLength is the shortest BETTER_AUTH_SECRET the Node server accepts.
const minSecretLength = 32

// validateAuth checks BETTER_AUTH_SECRET and BETTER_AUTH_URL with the rules of the Node server.
func (c Serve) validateAuth() []error {
	var errs []error
	if len(c.AuthSecret) < minSecretLength || c.AuthSecret == "change-me" {
		errs = append(errs, fmt.Errorf("BETTER_AUTH_SECRET must be set to at least %d characters (openssl rand -base64 32)", minSecretLength))
	}
	u, err := url.Parse(c.BaseURL)
	switch {
	case err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https"):
		errs = append(errs, errors.New("BETTER_AUTH_URL must be set to the public absolute URL of the app, e.g. https://ctxflow.example.com"))
	case u.Scheme == "http" && !isLocalHost(u.Hostname()):
		errs = append(errs, errors.New("BETTER_AUTH_URL must use https (http only for localhost)"))
	}
	return errs
}

func isLocalHost(host string) bool {
	return host == "localhost" || host == "127.0.0.1" || host == "::1"
}

// maxLedgerRetentionDays is the longest ledger retention of an environment.
const maxLedgerRetentionDays = 3650

// LedgerRetentionFromEnv is the ledger retention of a new environment, in days: CTXFLOW_LEDGER_RETENTION_DAYS, nil
// (keep forever) when unset or empty. A value that is not an integer from 1 to 3650 is an error, so that data is not
// kept forever by mistake.
func LedgerRetentionFromEnv(getenv func(string) string) (*int, error) {
	raw := strings.TrimSpace(getenv("CTXFLOW_LEDGER_RETENTION_DAYS"))
	if raw == "" {
		return nil, nil
	}
	days, err := strconv.Atoi(raw)
	if err != nil || days < 1 || days > maxLedgerRetentionDays {
		return nil, fmt.Errorf("CTXFLOW_LEDGER_RETENTION_DAYS must be an integer from 1 to %d", maxLedgerRetentionDays)
	}
	return &days, nil
}
