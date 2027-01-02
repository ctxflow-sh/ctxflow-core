// Package weburl checks URLs against the site that serves a request: what a redirect or a sender may name.
package weburl

import (
	"net/url"
	"strings"
)

// HasControl reports whether s has a control character (C0, DEL or C1): browsers strip tabs and newlines
// from a Location, so `/<TAB>/evil.test` would become `//evil.test`.
func HasControl(s string) bool {
	for _, r := range s {
		if r <= 0x1f || (r >= 0x7f && r <= 0x9f) {
			return true
		}
	}
	return false
}

// Local reports whether raw is a path of the site at baseURL or an address of its origin.
// A path may not start with `//` or `/\`, hold a control character or an encoded slash or backslash.
func Local(raw, baseURL string) bool {
	if HasControl(raw) {
		return false
	}
	if strings.HasPrefix(raw, "/") {
		lower := strings.ToLower(raw)
		return !strings.HasPrefix(raw, "//") && !strings.HasPrefix(raw, `/\`) &&
			!strings.Contains(lower, "%2f") && !strings.Contains(lower, "%5c") && !strings.Contains(raw, `\`)
	}
	got, ok := Origin(raw)
	want, wantOK := Origin(baseURL)
	return ok && wantOK && got == want
}

// Origin returns the origin of an absolute http(s) URL, or false when it is not one.
func Origin(raw string) (string, bool) {
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" {
		return "", false
	}
	return OriginText(u), true
}

// OriginText is scheme://host[:port] of a parsed address: lowercase host, without the default port.
func OriginText(u *url.URL) string {
	host := strings.ToLower(u.Hostname())
	if strings.Contains(host, ":") {
		host = "[" + host + "]"
	}
	port := u.Port()
	if port == "" || (port == "80" && u.Scheme == "http") || (port == "443" && u.Scheme == "https") {
		return u.Scheme + "://" + host
	}
	return u.Scheme + "://" + host + ":" + port
}
