package auth

import (
	"fmt"
	"net/url"
	"strings"
)

// cookieLine formats a Set-Cookie value with the attributes of a session cookie (Path=/, HttpOnly, SameSite=Lax, Secure over https). A negative maxAge
// writes none (a cookie of the browser session).
func cookieLine(name, value string, maxAge int, secure bool) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s=%s", name, value)
	if maxAge >= 0 {
		fmt.Fprintf(&b, "; Max-Age=%d", maxAge)
	}
	b.WriteString("; Path=/; HttpOnly; SameSite=Lax")
	if secure {
		b.WriteString("; Secure")
	}
	return b.String()
}

// SessionCookies returns the Set-Cookie values that sign a browser in as the session with token. A
// session that is not remembered gets browser-session cookies and the marker cookie.
func (c CookieNames) SessionCookies(secret, token string, dontRemember bool) []string {
	signed := url.QueryEscape(SignValue(secret, token))
	if !dontRemember {
		return []string{cookieLine(c.Session, signed, int(SessionLifetime.Seconds()), c.Secure)}
	}
	marker := url.QueryEscape(SignValue(secret, "true"))
	return []string{
		cookieLine(c.Session, signed, -1, c.Secure),
		cookieLine(c.DontRemember, marker, -1, c.Secure),
	}
}

// ClearCookies returns the Set-Cookie values that end the session of a browser.
func (c CookieNames) ClearCookies() []string {
	return []string{
		cookieLine(c.Session, "", 0, c.Secure),
		cookieLine(c.DontRemember, "", 0, c.Secure),
	}
}

// oauthStateCookie is the name of the cookie that binds a provider sign-in to the browser that began it.
func (c CookieNames) oauthStateCookie() string {
	if c.Secure {
		return securePrefix + "ctxflow.oauth_state"
	}
	return "ctxflow.oauth_state"
}
