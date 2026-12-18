package auth

import (
	"net/url"
	"strings"
)

// TrustedURL reports whether a callback URL is a path of this app or an address of its origin.
func TrustedURL(raw, baseURL string) bool {
	if strings.HasPrefix(raw, "/") {
		return !strings.HasPrefix(raw, "//") && !strings.HasPrefix(raw, `/\`) && !strings.ContainsAny(raw, "\r\n")
	}
	got, ok := OriginOf(raw)
	want, wantOK := OriginOf(baseURL)
	return ok && wantOK && got == want
}

// resolveURL makes a callback URL absolute against the base URL of the app.
func resolveURL(raw, baseURL string) string {
	base, err := url.Parse(baseURL)
	if err != nil {
		return raw
	}
	ref, err := url.Parse(raw)
	if err != nil {
		return raw
	}
	return base.ResolveReference(ref).String()
}

// withQuery returns raw with the query values set; pairs are key, value, key, value...
func withQuery(raw string, pairs ...string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return raw
	}
	q := u.Query()
	for i := 0; i+1 < len(pairs); i += 2 {
		q.Set(pairs[i], pairs[i+1])
	}
	u.RawQuery = q.Encode()
	return u.String()
}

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
