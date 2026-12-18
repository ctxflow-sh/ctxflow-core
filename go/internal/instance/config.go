package instance

import (
	"errors"
	"fmt"
	"math"
	"net/url"
	"strconv"
	"strings"
)

// LegalLinks are the terms and privacy links of the login screen (CTXFLOW_LEGAL_*). PrivacyURL is empty when not
// configured.
type LegalLinks struct {
	TermsURL     string
	PrivacyURL   string
	TermsVersion string
}

// AuthProviders says which sign-in methods the environment enables and whether the instance can send email.
type AuthProviders struct {
	Password  bool
	MagicLink bool
	// Mail is true when a mail transport is configured.
	Mail   bool
	Google bool
	GitHub bool
}

// DemoAgent is the demo agent service as the core knows it.
type DemoAgent struct {
	// URL is the base URL of the service, without a trailing slash.
	URL string
	// Secret is the bearer of the service API.
	Secret string
}

// Config is what the instance module reads from the environment, validated at start.
type Config struct {
	// Legal is nil when no terms acceptance is required.
	Legal *LegalLinks
	// IngestStaleHours is the threshold of the ingest health check; nil when the check is off.
	IngestStaleHours *float64
	Auth             AuthProviders
	// SetupAdminConfigured is true when at least one email is listed in CTXFLOW_INSTANCE_ADMINS.
	SetupAdminConfigured bool
	// DemoAgent is nil when the demo agent is off.
	DemoAgent *DemoAgent
	// DemoAgentWarning says why CTXFLOW_DEMO_AGENT_URL is set but the demo agent is off; empty otherwise.
	DemoAgentWarning string
	// NoticesFile is the third-party notices file the public route serves.
	NoticesFile string
	// AllowPrivilegedRole accepts a database role that skips row-level security (CTXFLOW_ALLOW_PRIVILEGED_DB_ROLE=1).
	AllowPrivilegedRole bool
}

const (
	defaultNoticesFile = "/licenses/THIRD_PARTY_NOTICES.txt"
	minDemoSecret      = 32
)

// LoadConfig reads the instance configuration through getenv. Every problem is reported, in one error.
func LoadConfig(getenv func(string) string) (Config, error) {
	env := func(name string) string { return strings.TrimSpace(getenv(name)) }
	var cfg Config
	var errs []error
	var err error
	if cfg.Legal, err = legalLinks(env); err != nil {
		errs = append(errs, err)
	}
	if cfg.IngestStaleHours, err = ingestStaleHours(env("CTXFLOW_INGEST_STALE_HOURS")); err != nil {
		errs = append(errs, err)
	}
	if cfg.Auth, err = authProviders(env, getenv("CTXFLOW_AUTH_METHODS")); err != nil {
		errs = append(errs, err)
	}
	cfg.SetupAdminConfigured = strings.Trim(strings.ReplaceAll(env("CTXFLOW_INSTANCE_ADMINS"), ",", ""), " ") != ""
	cfg.DemoAgent, cfg.DemoAgentWarning = demoAgent(env)
	cfg.NoticesFile = defaultNoticesFile
	if file := getenv("CTXFLOW_NOTICES_FILE"); file != "" {
		cfg.NoticesFile = file
	}
	cfg.AllowPrivilegedRole = env("CTXFLOW_ALLOW_PRIVILEGED_DB_ROLE") == "1"
	return cfg, errors.Join(errs...)
}

// httpURL checks that value is an http(s) URL.
func httpURL(name, value string) error {
	u, err := url.Parse(value)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return fmt.Errorf("%s must be an http(s) URL", name)
	}
	return nil
}

// legalLinks reads the terms and privacy links; nil when CTXFLOW_LEGAL_TERMS_URL is unset (no acceptance required).
// It fails when a URL is not http(s) or the terms URL is set without CTXFLOW_LEGAL_TERMS_VERSION.
func legalLinks(env func(string) string) (*LegalLinks, error) {
	const termsEnv, privacyEnv, versionEnv = "CTXFLOW_LEGAL_TERMS_URL", "CTXFLOW_LEGAL_PRIVACY_URL", "CTXFLOW_LEGAL_TERMS_VERSION"
	terms, privacy, version := env(termsEnv), env(privacyEnv), env(versionEnv)
	if privacy != "" {
		if err := httpURL(privacyEnv, privacy); err != nil {
			return nil, err
		}
	}
	if terms == "" {
		return nil, nil
	}
	if err := httpURL(termsEnv, terms); err != nil {
		return nil, err
	}
	if version == "" {
		return nil, fmt.Errorf("%s is required when %s is set", versionEnv, termsEnv)
	}
	return &LegalLinks{TermsURL: terms, PrivacyURL: privacy, TermsVersion: version}, nil
}

// ingestStaleHours reads the threshold of CTXFLOW_INGEST_STALE_HOURS; nil when unset (the check is off). A value that
// is not a positive number fails, so a typo stops the boot instead of silently turning the check off.
func ingestStaleHours(raw string) (*float64, error) {
	if raw == "" {
		return nil, nil
	}
	hours, err := strconv.ParseFloat(raw, 64)
	if err != nil || math.IsNaN(hours) || math.IsInf(hours, 0) || hours <= 0 {
		return nil, errors.New("CTXFLOW_INGEST_STALE_HOURS must be a positive number of hours")
	}
	return &hours, nil
}

// authProviders reads which sign-in methods and providers the environment enables. CTXFLOW_AUTH_METHODS is a
// comma-separated list of password and magic-link; unset or empty means password, plus magic-link when mail is
// configured.
func authProviders(env func(string) string, methods string) (AuthProviders, error) {
	mail, err := mailConfigured(env)
	if err != nil {
		return AuthProviders{}, err
	}
	var enabled []string
	for _, name := range strings.Split(methods, ",") {
		if n := strings.ToLower(strings.TrimSpace(name)); n != "" {
			enabled = append(enabled, n)
		}
	}
	p := AuthProviders{Mail: mail}
	if len(enabled) == 0 {
		p.Password, p.MagicLink = true, mail
	}
	for _, name := range enabled {
		switch name {
		case "password":
			p.Password = true
		case "magic-link":
			p.MagicLink = true
		default:
			return AuthProviders{}, fmt.Errorf(`CTXFLOW_AUTH_METHODS must be a comma-separated list of "password", "magic-link", got %q`, methods)
		}
	}
	p.Google = env("CTXFLOW_GOOGLE_CLIENT_ID") != "" && env("CTXFLOW_GOOGLE_CLIENT_SECRET") != ""
	p.GitHub = env("CTXFLOW_GITHUB_CLIENT_ID") != "" && env("CTXFLOW_GITHUB_CLIENT_SECRET") != ""
	if p.MagicLink && !mail {
		return AuthProviders{}, errors.New("no mail configured, and sign-in by email link (CTXFLOW_AUTH_METHODS=magic-link) needs it to send " +
			"the links: set CTXFLOW_SMTP_URL and CTXFLOW_MAIL_FROM, or CTXFLOW_MAIL_TRANSPORT=log for a local trial (links are written to the server log)")
	}
	return p, nil
}

// mailConfigured is true when a mail transport is configured: the log transport, or an SMTP URL.
func mailConfigured(env func(string) string) (bool, error) {
	transport := env("CTXFLOW_MAIL_TRANSPORT")
	switch transport {
	case "log":
		return true, nil
	case "", "cloudflare":
	default:
		return false, fmt.Errorf(`CTXFLOW_MAIL_TRANSPORT must be "log", "cloudflare" or unset, got %q`, transport)
	}
	if transport == "cloudflare" {
		return false, errors.New("CTXFLOW_MAIL_TRANSPORT=cloudflare only works on Workers")
	}
	return env("CTXFLOW_SMTP_URL") != "", nil
}

// demoAgent reads the demo agent setting. The demo is off when the URL is unset; a bad URL or secret turns it off with
// a warning.
func demoAgent(env func(string) string) (*DemoAgent, string) {
	const urlVar, keyVar = "CTXFLOW_DEMO_AGENT_URL", "CTXFLOW_DEMO_AGENT_SECRET"
	raw := env(urlVar)
	if raw == "" {
		return nil, ""
	}
	u, err := url.Parse(raw)
	local := err == nil && (u.Hostname() == "localhost" || u.Hostname() == "127.0.0.1")
	if err != nil || u.Host == "" || (u.Scheme != "https" && (u.Scheme != "http" || !local)) {
		return nil, urlVar + " must be an https URL (or http on localhost): the demo agent is off"
	}
	secret := env(keyVar)
	if len(secret) < minDemoSecret {
		return nil, fmt.Sprintf("%s is required (at least %d characters) when %s is set: the demo agent is off", keyVar, minDemoSecret, urlVar)
	}
	return &DemoAgent{URL: strings.TrimRight(raw, "/"), Secret: secret}, ""
}
