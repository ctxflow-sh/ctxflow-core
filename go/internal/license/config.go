package license

import (
	"strconv"
	"strings"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/limits"
)

const defaultCacheSeconds = 60

// defaultHubURL is the public ctxflow hub, used when CTXFLOW_HUB_URL is empty.
const defaultHubURL = "https://hub.ctxflow.sh"

// hubURL is the ctxflow hub this instance talks to: the configured one, else the public one.
func (c Config) hubURL() string {
	if configured := strings.TrimSpace(c.HubURL); configured != "" {
		return configured
	}
	return defaultHubURL
}

// ConfigFromEnv reads the license configuration of the environment through getenv: the key, the hub, the
// cert, the cache windows, the keyring and the configured limits. The caller adds what comes from the rest of the
// process configuration (the app secret, the public URL, the version, the instance admins).
func ConfigFromEnv(getenv func(string) string) (Config, error) {
	keyring, err := ActiveKeyring(getenv)
	if err != nil {
		return Config{}, err
	}
	configured, err := limits.Parse(getenv)
	if err != nil {
		return Config{}, err
	}
	return Config{
		Key:                  strings.TrimSpace(getenv("CTXFLOW_LICENSE_KEY")),
		HubURL:               strings.TrimSpace(getenv("CTXFLOW_HUB_URL")),
		Cert:                 strings.TrimSpace(getenv("CTXFLOW_LICENSE_CERT")),
		CacheTTL:             envSeconds(getenv("CTXFLOW_LICENSE_CACHE_SECONDS"), defaultCacheSeconds),
		EntitlementsCacheTTL: envSeconds(getenv("CTXFLOW_ENTITLEMENTS_CACHE_SECONDS"), defaultCacheSeconds),
		Limits:               configured,
		Keyring:              keyring,
	}, nil
}

// envSeconds is a non-negative number of seconds; fallback when raw is empty or not such a number.
func envSeconds(raw string, fallback int) time.Duration {
	raw = strings.TrimSpace(raw)
	seconds := float64(fallback)
	if raw != "" {
		if v, err := strconv.ParseFloat(raw, 64); err == nil && v >= 0 && v < 1e9 {
			seconds = v
		}
	}
	return time.Duration(seconds * float64(time.Second))
}
