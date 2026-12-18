package demoagent

import (
	"fmt"
	"net/url"
	"strings"
)

const (
	urlVar         = "CTXFLOW_DEMO_AGENT_URL"
	sharedKeyVar   = "CTXFLOW_DEMO_AGENT_SECRET"
	otlpVar        = "CTXFLOW_DEMO_AGENT_OTLP_ENDPOINT"
	minSecretBytes = 32
)

// Config is the demo agent service as the core knows it.
type Config struct {
	// URL is the base URL of the service, without a trailing slash.
	URL string
	// Origin is the origin of the service: the audience of the embed token.
	Origin string
	// Secret is the shared secret: bearer of the service API and key of the embed token.
	Secret string
	// OTLPEndpoint is where the service sends its traces.
	OTLPEndpoint string
}

// Setting is what the environment says: the config, or nil (the demo is off) with the reason when the URL is set but
// unusable.
type Setting struct {
	Config  *Config
	Warning string
}

// ReadSetting reads the demo agent setting through getenv. The demo is off when the URL is unset; a bad URL or secret
// turns it off with a warning. baseURL is the public URL of the app, the default origin of the traces endpoint.
func ReadSetting(getenv func(string) string, baseURL string) Setting {
	env := func(name string) string { return strings.TrimSpace(getenv(name)) }
	raw := env(urlVar)
	if raw == "" {
		return Setting{}
	}
	u := serviceURL(raw)
	if u == nil {
		return Setting{Warning: urlVar + " must be an https URL (or http on localhost): the demo agent is off"}
	}
	secret := env(sharedKeyVar)
	if len(secret) < minSecretBytes {
		return Setting{Warning: fmt.Sprintf("%s is required (at least %d characters) when %s is set: the demo agent is off", sharedKeyVar, minSecretBytes, urlVar)}
	}
	otlp := env(otlpVar)
	if otlp == "" {
		otlp = strings.TrimRight(strings.TrimSpace(baseURL), "/") + "/v1/traces"
	}
	if parsed, err := url.Parse(otlp); err != nil || parsed.Scheme == "" || parsed.Host == "" {
		return Setting{Warning: otlpVar + " (or BETTER_AUTH_URL) must give a valid URL: the demo agent is off"}
	}
	return Setting{Config: &Config{URL: strings.TrimRight(raw, "/"), Origin: u.Scheme + "://" + u.Host, Secret: secret, OTLPEndpoint: otlp}}
}

// serviceURL parses value as an https URL, or http on localhost; nil when it is neither.
func serviceURL(value string) *url.URL {
	u, err := url.Parse(value)
	if err != nil || u.Host == "" {
		return nil
	}
	local := u.Hostname() == "localhost" || u.Hostname() == "127.0.0.1"
	if u.Scheme == "https" || (u.Scheme == "http" && local) {
		return u
	}
	return nil
}
