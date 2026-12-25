package license

import (
	"errors"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/limits"
)

const defaultCacheSeconds = 60

// publicHubURL is the public ctxflow hub, used when CTXFLOW_HUB_URL is empty.
var publicHubURL = url.URL{Scheme: "https", Host: "hub.ctxflow.sh"}

// ignoredHubVariable is a former name of CTXFLOW_HUB_URL; it has no effect.
const ignoredHubVariable = "CTXFLOW_LICENSE_SERVER_URL"

// hub is the ctxflow hub this instance talks to, without a final slash: the configured one, else the public one.
func (c Config) hub() url.URL {
	u := publicHubURL
	if c.HubURL != nil {
		u = *c.HubURL
	}
	u.Path, u.RawPath = strings.TrimRight(u.Path, "/"), strings.TrimRight(u.RawPath, "/")
	return u
}

// HubFromEnv is the ctxflow hub this instance talks to, without a final slash, read through getenv.
func HubFromEnv(getenv func(string) string) (url.URL, error) {
	configured, err := parseHubURL(getenv("CTXFLOW_HUB_URL"))
	if err != nil {
		return url.URL{}, err
	}
	return Config{HubURL: configured}.hub(), nil
}

// withoutUserinfo is u without its user name and password, for the browser and the log.
func withoutUserinfo(u url.URL) string {
	u.User = nil
	return u.String()
}

// parseHubURL reads CTXFLOW_HUB_URL, nil when empty: an absolute http or https URL with a host, and no query or
// fragment (the paths of the hub are appended to it). The error never carries the value, which can hold a password.
func parseHubURL(raw string) (*url.URL, error) {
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
	hubURL, err := parseHubURL(getenv("CTXFLOW_HUB_URL"))
	if err != nil {
		return Config{}, err
	}
	var warning string
	if strings.TrimSpace(getenv(ignoredHubVariable)) != "" {
		warning = ignoredHubVariable + " is ignored: use CTXFLOW_HUB_URL"
	}
	return Config{
		Key:                  strings.TrimSpace(getenv("CTXFLOW_LICENSE_KEY")),
		HubURL:               hubURL,
		Warning:              warning,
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
