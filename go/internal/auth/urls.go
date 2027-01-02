package auth

import (
	"net/url"
	"strings"
)

// hasControl reports whether s has a control character (C0, DEL or C1): browsers strip tabs and newlines
// from a Location, so `/<TAB>/evil.test` would become `//evil.test`.
func hasControl(s string) bool {
	for _, r := range s {
		if r <= 0x1f || (r >= 0x7f && r <= 0x9f) {
			return true
		}
	}
	return false
}

// TrustedURL reports whether raw is a path of the app or an address of the same origin as baseURL.
// A path may not start with `//` or `/\`, hold a control character or an encoded slash or backslash.
func TrustedURL(raw, baseURL string) bool {
	if hasControl(raw) {
		return false
	}
	if strings.HasPrefix(raw, "/") {
		lower := strings.ToLower(raw)
		return !strings.HasPrefix(raw, "//") && !strings.HasPrefix(raw, `/\`) &&
			!strings.Contains(lower, "%2f") && !strings.Contains(lower, "%5c") && !strings.Contains(raw, `\`)
	}
	got, ok := OriginOf(raw)
	want, wantOK := OriginOf(baseURL)
	return ok && wantOK && got == want
}

// fallbackURL is where an address that cannot be trusted lands: the root of the app.
const fallbackURL = "/"

// resolveURL makes a callback URL absolute against the base URL of the app. It fails closed: an address
// that does not parse, or that leaves the origin of the base, becomes the root of the app.
func resolveURL(raw, baseURL string) string {
	base, err := url.Parse(baseURL)
	if err != nil || hasControl(raw) {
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
	if hasControl(raw) {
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
