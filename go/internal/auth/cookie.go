package auth

import (
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"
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
func (c CookieNames) oauthStateCookie() string { return c.stateCookie("oauth_state") }

// SetStateCookie binds a sign-in to the browser that began it, for lifetime; name tells the flows apart.
func (c CookieNames) SetStateCookie(secret, name, state string, lifetime time.Duration) string {
	return cookieLine(c.stateCookie(name), url.QueryEscape(SignValue(secret, state)), int(lifetime.Seconds()), c.Secure)
}

// ClearStateCookie removes the cookie of SetStateCookie.
func (c CookieNames) ClearStateCookie(name string) string {
	return cookieLine(c.stateCookie(name), "", 0, c.Secure)
}

// StateOf is the signed state that the cookie of the request holds, or empty.
func (c CookieNames) StateOf(r *http.Request, secret, name string) string {
	cookie, err := r.Cookie(c.stateCookie(name))
	if err != nil {
		return ""
	}
	state, _ := verifyCookie(secret, cookie.Value)
	return state
}

func (c CookieNames) stateCookie(name string) string {
	if c.Secure {
		return securePrefix + "ctxflow." + name
	}
	return "ctxflow." + name
}
