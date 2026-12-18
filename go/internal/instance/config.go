package instance

import (
	"errors"
	"fmt"
	"math"
	"net/url"
	"strconv"
	"strings"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/demoagent"
)

// LegalLinks are the terms and privacy links of the login screen (CTXFLOW_LEGAL_*). PrivacyURL is empty when not
// configured.
type LegalLinks struct {
	TermsURL     string
	PrivacyURL   string
	TermsVersion string
}

// Config is what the instance module reads from the environment, validated at start.
type Config struct {
	// Legal is nil when no terms acceptance is required.
	Legal *LegalLinks
	// IngestStaleHours is the threshold of the ingest health check; nil when the check is off.
	IngestStaleHours *float64
	// DemoAgent is nil when the demo agent is off.
	DemoAgent *demoagent.Config
	// DemoAgentWarning says why CTXFLOW_DEMO_AGENT_URL is set but the demo agent is off; empty otherwise.
	DemoAgentWarning string
	// NoticesFile is the third-party notices file the public route serves.
	NoticesFile string
	// AllowPrivilegedRole accepts a database role that skips row-level security (CTXFLOW_ALLOW_PRIVILEGED_DB_ROLE=1).
	AllowPrivilegedRole bool
}

const (
	defaultNoticesFile = "/licenses/THIRD_PARTY_NOTICES.txt"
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
	demo := demoagent.ReadSetting(getenv)
	cfg.DemoAgent, cfg.DemoAgentWarning = demo.Config, demo.Warning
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
