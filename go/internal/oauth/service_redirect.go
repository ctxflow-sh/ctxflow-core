package oauth

import (
	"errors"
	"net/netip"
	"net/url"
	"regexp"
	"strings"
)

// Redirect address rules, ported from @better-auth/core utils/redirect-uri.mjs (isNativePrivateUseRedirectUri and its
// helpers), @better-auth/cimd (isAbsoluteRedirectUri) and @better-auth/oauth-provider (validateClientRedirectUri,
// native branch). A redirect address is sent to a browser that navigates to it, so a script scheme (javascript:,
// data:, vbscript:) must never pass.

var reverseDomainScheme = regexp.MustCompile(`(?i)^[a-z](?:[a-z0-9-]*[a-z0-9])?(?:\.[a-z0-9](?:[a-z0-9-]*[a-z0-9])?)+$`)

// nonPrivateUseSchemes are the schemes that are never a private-use scheme of a native app (NON_PRIVATE_USE_SCHEMES).
var nonPrivateUseSchemes = map[string]bool{
	"http": true, "https": true, "ws": true, "wss": true, "file": true, "ftp": true, "mailto": true, "javascript": true,
	"data": true, "vbscript": true, "blob": true, "about": true, "view-source": true,
}

// isReverseDomainPrivateUse is the RFC 8252 7.1 form: `com.example.app:/callback`, no authority.
func isReverseDomainPrivateUse(raw string, u *url.URL) bool {
	rest := raw[len(u.Scheme)+1:]
	return u.Scheme != "http" && u.Scheme != "https" && u.Host == "" && strings.HasPrefix(rest, "/") &&
		!strings.HasPrefix(rest, "//") && reverseDomainScheme.MatchString(u.Scheme)
}

// isHostBearingPrivateUse is a custom scheme with an authority and a path, such as `cursor://anysphere.cursor-mcp/cb`.
func isHostBearingPrivateUse(u *url.URL) bool {
	return !nonPrivateUseSchemes[u.Scheme] && u.Host != "" && strings.HasPrefix(u.Path, "/")
}

// parseRedirect parses an absolute address. The scheme is lowercased and the raw text must start with it.
func parseRedirect(raw string) (*url.URL, bool) {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme == "" || len(raw) <= len(u.Scheme) || !strings.EqualFold(raw[:len(u.Scheme)], u.Scheme) || raw[len(u.Scheme)] != ':' {
		return nil, false
	}
	return u, true
}

// IsAbsoluteRedirectURI is isAbsoluteRedirectUri of @better-auth/cimd: http(s) or a private-use scheme of a native app.
func IsAbsoluteRedirectURI(raw string) bool {
	u, ok := parseRedirect(raw)
	if !ok {
		return false
	}
	if u.Scheme == "http" || u.Scheme == "https" {
		return u.Host != ""
	}
	return isReverseDomainPrivateUse(raw, u) || isHostBearingPrivateUse(u)
}

// rawHTTPHostname is getRawHttpHostname: the host of an `http://` address as written, lowercase, with the brackets of
// an IPv6 literal.
func rawHTTPHostname(raw string) string {
	lower := strings.ToLower(raw)
	rest, ok := strings.CutPrefix(lower, "http://")
	if !ok {
		return ""
	}
	authority := rest
	if i := strings.IndexAny(authority, "/?#"); i >= 0 {
		authority = authority[:i]
	}
	authority = authority[strings.LastIndex(authority, "@")+1:]
	if strings.HasPrefix(authority, "[") {
		end := strings.Index(authority, "]")
		if end < 0 {
			return ""
		}
		return authority[:end+1]
	}
	host, _, _ := strings.Cut(authority, ":")
	return host
}

// loopbackAddress is isLoopbackIP: 127.0.0.0/8 or ::1, as an address (not the name localhost).
func loopbackAddress(host string) bool {
	addr, err := netip.ParseAddr(strings.Trim(host, "[]"))
	return err == nil && addr.Unmap().IsLoopback()
}

// ValidateNativeRedirect is validateClientRedirectUri for a native client, with insecure http not allowed: an
// absolute address with no credentials or fragment; https (not on loopback), http only on the exact hosts localhost,
// 127.0.0.1 and [::1], or a private-use scheme of a native app. The error text is the one of the plugin.
func ValidateNativeRedirect(raw string) error {
	u, ok := parseRedirect(raw)
	if !ok {
		return errors.New("redirect URI must be an absolute URI: " + raw)
	}
	if strings.Contains(raw, "#") || u.User != nil {
		return errors.New("redirect URI must not include credentials or a fragment: " + raw)
	}
	host := u.Hostname()
	if regexp.MustCompile(`(?i)^localhost\.+$`).MatchString(host) {
		return errors.New("redirect URI localhost must not include trailing dots: " + raw)
	}
	loopback := loopbackAddress(host) || host == "localhost"
	switch u.Scheme {
	case "https":
		if loopback {
			return errors.New("native clients must not use https loopback redirect URIs: " + raw)
		}
		return nil
	case "http":
		if h := rawHTTPHostname(raw); h == "localhost" || h == "127.0.0.1" || h == "[::1]" {
			return nil
		}
		return errors.New("native clients may use http only on the exact loopback hosts localhost, 127.0.0.1, or [::1]: " + raw)
	}
	if !isReverseDomainPrivateUse(raw, u) && !isHostBearingPrivateUse(u) {
		return errors.New("native private-use redirect URI schemes must not use a reserved scheme; they must be an authority-free reverse-domain URI or a custom-scheme URI with a host and a path: " + raw)
	}
	return nil
}
