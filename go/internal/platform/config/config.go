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
	"time"

	"github.com/caarlos0/env/v11"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/mail"
)

// Serve is the configuration of the serve command.
type Serve struct {
	// DatabaseURL is the Postgres URL of the application role.
	DatabaseURL string `env:"CTXFLOW_DATABASE_URL"`
	// AuthSecret signs the session cookie and seals stored secrets.
	AuthSecret string `env:"CTXFLOW_AUTH_SECRET"`
	// BaseURL is the public URL of the app: https, or http for localhost.
	BaseURL string `env:"CTXFLOW_BASE_URL"`
	// Hub is where the ctxflow hub is.
	Hub
	// PriceListRefreshDays is how old the list prices may get before the server asks the hub again
	// (CTXFLOW_PRICE_LIST_REFRESH_DAYS): days from 0, which never calls the hub, to 365; empty means 7.
	PriceListRefreshDays string `env:"CTXFLOW_PRICE_LIST_REFRESH_DAYS"`
	// PriceListFile is the list prices bundled with the program (CTXFLOW_PRICE_LIST_FILE); empty is model-prices.json
	// next to the executable.
	PriceListFile string `env:"CTXFLOW_PRICE_LIST_FILE"`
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
	// JobsHistoryDays is how many days the history of finished background executions is kept (CTXFLOW_JOBS_HISTORY_DAYS).
	JobsHistoryDays int `env:"CTXFLOW_JOBS_HISTORY_DAYS" envDefault:"90"`
	// DBStatementTimeout is the statement_timeout of the transactions of requests (CTXFLOW_DB_STATEMENT_TIMEOUT): a Go
	// duration ("90s", "2m") or a number of seconds; "0" turns it off; empty means the default of 60 seconds. Jobs are exempt.
	DBStatementTimeout string `env:"CTXFLOW_DB_STATEMENT_TIMEOUT"`
	// SPADir is a directory with the built web app; empty serves the copy embedded in the binary.
	SPADir string `env:"CTXFLOW_SPA_DIR"`
	// AllowPrivateModelEndpoints ("1") lets a model endpoint of an OpenAI-compatible server be on a private or
	// loopback address, such as a local model server.
	AllowPrivateModelEndpoints string `env:"CTXFLOW_ALLOW_PRIVATE_MODEL_ENDPOINTS"`
	// SSOPrivateIDP is "on" to let the identity provider of single sign-on be on a private or loopback address
	// (CTXFLOW_SSO_PRIVATE_IDP); empty or "off" allows public addresses only.
	SSOPrivateIDP string `env:"CTXFLOW_SSO_PRIVATE_IDP"`
	// AllowPrivateWebhooks ("1") lets an alert webhook be on a private or loopback address and use http.
	AllowPrivateWebhooks string `env:"CTXFLOW_ALLOW_PRIVATE_WEBHOOKS"`
	// Host is the listen interface; empty means all interfaces.
	Host string `env:"HOST"`
	// Port is the listen port.
	Port string `env:"PORT" envDefault:"3000"`
}

// Hub is the configuration of the calls to the ctxflow hub.
type Hub struct {
	// HubURL is the base URL of the ctxflow hub (CTXFLOW_HUB_URL); see ParseHubURL.
	HubURL string `env:"CTXFLOW_HUB_URL" envDefault:"https://hub.ctxflow.sh"`
}

// LoadHub reads and validates the configuration of the hub, for a command that needs nothing else.
func LoadHub() (Hub, error) {
	var cfg Hub
	err := env.Parse(&cfg)
	cfg.HubURL = strings.TrimRight(strings.TrimSpace(cfg.HubURL), "/")
	return cfg, errors.Join(err, cfg.validateHubURL())
}

// The refresh period of the list prices, in days: the one of an unset value and the longest.
const (
	defaultPriceListRefreshDays = 7
	maxPriceListRefreshDays     = 365
)

// PriceListDays is the refresh period of the list prices in days; 0 never calls the hub. validate has checked the
// setting, so a value that does not parse gives the default.
func (c Serve) PriceListDays() int {
	days, err := parsePriceListDays(c.PriceListRefreshDays)
	if err != nil {
		return defaultPriceListRefreshDays
	}
	return days
}

func parsePriceListDays(v string) (int, error) {
	v = strings.TrimSpace(v)
	if v == "" {
		return defaultPriceListRefreshDays, nil
	}
	days, err := strconv.Atoi(v)
	if err != nil || days < 0 || days > maxPriceListRefreshDays {
		return 0, fmt.Errorf("CTXFLOW_PRICE_LIST_REFRESH_DAYS must be a number of days from 0 to %d, got %q",
			maxPriceListRefreshDays, v)
	}
	return days, nil
}

// Addr returns the host:port the HTTP server listens on.
func (c Serve) Addr() string {
	return net.JoinHostPort(c.Host, c.Port)
}

// maxJobsHistoryDays is the longest history of background executions: ten years.
const maxJobsHistoryDays = 3650

// JobsEnabled reports whether this process runs the background jobs.
func (c Serve) JobsEnabled() bool { return c.Jobs != "off" }

// PrivateWebhooksAllowed reports whether alert webhooks may be on private addresses.
func (c Serve) PrivateWebhooksAllowed() bool { return c.AllowPrivateWebhooks == "1" }

// PrivateModelEndpointsAllowed reports whether model endpoints may be on private addresses.
func (c Serve) PrivateModelEndpointsAllowed() bool { return c.AllowPrivateModelEndpoints == "1" }

// SSOPrivateIDPAllowed reports whether the identity provider of single sign-on may be on a private address.
func (c Serve) SSOPrivateIDPAllowed() bool { return c.SSOPrivateIDP == "on" }

// Sweep is the configuration of the sweep command.
type Sweep struct {
	// DatabaseURL is the Postgres URL of the application role.
	DatabaseURL string `env:"CTXFLOW_DATABASE_URL"`
	// JobsHistoryDays is how many days the history of finished background executions is kept (CTXFLOW_JOBS_HISTORY_DAYS).
	JobsHistoryDays int `env:"CTXFLOW_JOBS_HISTORY_DAYS" envDefault:"90"`
	// AuthSecret and AllowPrivateModelEndpoints are those of the server: with the secret the sweep also works the
	// evaluator runs, which open a model connection.
	AuthSecret                 string `env:"CTXFLOW_AUTH_SECRET"`
	AllowPrivateModelEndpoints string `env:"CTXFLOW_ALLOW_PRIVATE_MODEL_ENDPOINTS"`
	// AllowPrivateWebhooks, BaseURL and Mail are those of the server: the sweep also sends the alert messages.
	AllowPrivateWebhooks string `env:"CTXFLOW_ALLOW_PRIVATE_WEBHOOKS"`
	BaseURL              string `env:"CTXFLOW_BASE_URL"`
	Mail                 mail.Config
}

// LoadSweep reads and validates the sweep configuration.
func LoadSweep() (Sweep, error) {
	var cfg Sweep
	err := env.Parse(&cfg)
	cfg.DatabaseURL = strings.TrimSpace(cfg.DatabaseURL)
	cfg.BaseURL = strings.TrimRight(strings.TrimSpace(cfg.BaseURL), "/")
	if u, perr := url.Parse(cfg.DatabaseURL); cfg.DatabaseURL == "" || perr != nil || (u.Scheme != "postgres" && u.Scheme != "postgresql") {
		err = errors.Join(err, errors.New("CTXFLOW_DATABASE_URL is required: a postgres:// or postgresql:// URL"))
	}
	return cfg, errors.Join(err, validateJobsHistoryDays(cfg.JobsHistoryDays))
}

// validateJobsHistoryDays checks the number of days the history of background executions is kept.
func validateJobsHistoryDays(days int) error {
	if days < 1 || days > maxJobsHistoryDays {
		return fmt.Errorf("CTXFLOW_JOBS_HISTORY_DAYS must be a number of days from 1 to %d, got %d", maxJobsHistoryDays, days)
	}
	return nil
}

// LoadServe reads and validates the serve configuration. It reports every
// problem at once, joined in one error.
func LoadServe() (Serve, error) {
	var cfg Serve
	err := env.Parse(&cfg)
	cfg.DatabaseURL = strings.TrimSpace(cfg.DatabaseURL)
	cfg.BaseURL = strings.TrimRight(strings.TrimSpace(cfg.BaseURL), "/")
	cfg.HubURL = strings.TrimRight(strings.TrimSpace(cfg.HubURL), "/")
	return cfg, errors.Join(err, cfg.validate())
}

// defaultStatementTimeout is the statement_timeout of request transactions when CTXFLOW_DB_STATEMENT_TIMEOUT is unset.
const defaultStatementTimeout = 60 * time.Second

// StatementTimeout is the statement_timeout of the transactions of requests; zero means none. validate has checked the
// setting, so a value that does not parse gives the default.
func (c Serve) StatementTimeout() time.Duration {
	d, err := parseStatementTimeout(c.DBStatementTimeout)
	if err != nil {
		return defaultStatementTimeout
	}
	return d
}

func parseStatementTimeout(v string) (time.Duration, error) {
	v = strings.TrimSpace(v)
	if v == "" {
		return defaultStatementTimeout, nil
	}
	d, err := time.ParseDuration(v)
	if err != nil {
		secs, serr := strconv.Atoi(v)
		if serr != nil {
			return 0, fmt.Errorf("CTXFLOW_DB_STATEMENT_TIMEOUT must be a duration (90s, 2m) or a number of seconds, 0 for none, got %q", v)
		}
		d = time.Duration(secs) * time.Second
	}
	if d < 0 {
		return 0, fmt.Errorf("CTXFLOW_DB_STATEMENT_TIMEOUT must not be negative, got %q", v)
	}
	if d > 0 && d < time.Millisecond {
		return 0, fmt.Errorf("CTXFLOW_DB_STATEMENT_TIMEOUT must be at least 1ms (0 turns it off), got %q", v)
	}
	return d, nil
}

func (c Serve) validate() error {
	var errs []error
	if _, err := parseStatementTimeout(c.DBStatementTimeout); err != nil {
		errs = append(errs, err)
	}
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
	if c.SSOPrivateIDP != "" && c.SSOPrivateIDP != "on" && c.SSOPrivateIDP != "off" {
		errs = append(errs, fmt.Errorf("CTXFLOW_SSO_PRIVATE_IDP must be on or off, got %q", c.SSOPrivateIDP))
	}
	errs = append(errs, validateJobsHistoryDays(c.JobsHistoryDays))
	errs = append(errs, c.validateHubURL())
	if _, err := parsePriceListDays(c.PriceListRefreshDays); err != nil {
		errs = append(errs, err)
	}
	errs = append(errs, c.validateSPADir())
	if c.Port != "" {
		if n, err := strconv.Atoi(c.Port); err != nil || n < 0 || n > 65535 {
			errs = append(errs, fmt.Errorf("PORT must be a port number (0-65535), got %q", c.Port))
		}
	}
	return errors.Join(errs...)
}

// ParseHubURL reads a value of CTXFLOW_HUB_URL, nil when empty: an absolute http or https URL with a host, and no
// query or fragment (the paths of the hub are appended to it). The error never carries the value, which can hold a password.
func ParseHubURL(raw string) (*url.URL, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, nil
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" || strings.ContainsAny(raw, "?#") {
		return nil, errors.New("CTXFLOW_HUB_URL must be an absolute http or https URL with a host and no query or fragment, e.g. https://hub.ctxflow.sh")
	}
	return u, nil
}

func (c Hub) validateHubURL() error {
	_, err := ParseHubURL(c.HubURL)
	return err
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

// minSecretLength is the shortest CTXFLOW_AUTH_SECRET accepted.
const minSecretLength = 32

// validateAuth checks CTXFLOW_AUTH_SECRET and CTXFLOW_BASE_URL.
func (c Serve) validateAuth() []error {
	var errs []error
	if len(c.AuthSecret) < minSecretLength || c.AuthSecret == "change-me" {
		errs = append(errs, fmt.Errorf("CTXFLOW_AUTH_SECRET must be set to at least %d characters (openssl rand -base64 32)", minSecretLength))
	}
	u, err := url.Parse(c.BaseURL)
	switch {
	case err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https"):
		errs = append(errs, errors.New("CTXFLOW_BASE_URL must be set to the public absolute URL of the app, e.g. https://ctxflow.example.com"))
	case u.Scheme == "http" && !isLocalHost(u.Hostname()):
		errs = append(errs, errors.New("CTXFLOW_BASE_URL must use https (http only for localhost)"))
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
