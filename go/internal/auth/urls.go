package auth

import (
	"net/url"
	"strings"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/weburl"
)

// fallbackURL is where an address that cannot be trusted lands: the root of the app.
const fallbackURL = "/"

// resolveURL makes a callback URL absolute against the base URL of the app. It fails closed: an address
// that does not parse, or that leaves the origin of the base, becomes the root of the app.
func resolveURL(raw, baseURL string) string {
	base, err := url.Parse(baseURL)
	if err != nil || weburl.HasControl(raw) {
		return fallbackURL
	}
	ref, err := url.Parse(raw)
	if err != nil {
		return fallbackURL
	}
	out := base.ResolveReference(ref)
	if out.Scheme != base.Scheme || out.Host != base.Host {
		return fallbackURL
	}
	return out.String()
}

// withQuery returns raw with the query values set; pairs are key, value, key, value... An address that
// does not parse becomes the root of the app.
func withQuery(raw string, pairs ...string) string {
	if weburl.HasControl(raw) {
		return fallbackURL
	}
	u, err := url.Parse(raw)
	if err != nil {
		return fallbackURL
	}
	q := u.Query()
	for i := 0; i+1 < len(pairs); i += 2 {
		q.Set(pairs[i], pairs[i+1])
	}
	u.RawQuery = q.Encode()
	return u.String()
}

// WithError is raw with `?error=code`: where a callback sends the browser that it refuses.
func WithError(raw, code string) string { return withQuery(raw, "error", code) }

// encodeQuery encodes key, value pairs in the order given.
func encodeQuery(pairs []string) string {
	var b strings.Builder
	for i := 0; i+1 < len(pairs); i += 2 {
		if i > 0 {
			b.WriteByte('&')
		}
		b.WriteString(url.QueryEscape(pairs[i]))
		b.WriteByte('=')
		b.WriteString(url.QueryEscape(pairs[i+1]))
	}
	return b.String()
}
