package harness

import (
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// noFollow is a client that returns a redirect as the answer instead of following it.
var noFollow = &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

// GetNoFollow GETs an absolute URL (a link from a mail) without following redirects, as a browser would show the first
// answer. The Location header of the answer says where the server sends the browser.
func GetNoFollow(t testing.TB, rawURL string, headers map[string]string) Resp {
	t.Helper()
	h := http.Header{}
	for k, v := range headers {
		h.Set(k, v)
	}
	return doWith(t, noFollow, http.MethodGet, rawURL, h, nil)
}

// SessionCookie returns the Cookie header value of the session the answer set (every Set-Cookie, name=value only).
func (r Resp) SessionCookie() string {
	var parts []string
	for _, c := range r.Header.Values("Set-Cookie") {
		name, _, _ := strings.Cut(c, ";")
		parts = append(parts, name)
	}
	return strings.Join(parts, "; ")
}

// AuthError is the error body of the session routes under /api/v1/auth: a code and a message. Unlike the envelope of
// the other routes, the code can be any identifier of the auth library, so AssertEnvelope does not apply.
type AuthError struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

// AssertAuthError checks the status of r and decodes its AuthError body.
func AssertAuthError(t testing.TB, r Resp, status int) AuthError {
	t.Helper()
	if r.Status != status {
		t.Fatalf("%s %s: status %d, want %d: %s", r.method, r.target, r.Status, status, r.Body)
	}
	return Decode[AuthError](t, r)
}

var clientCounter atomic.Int64

// FromNewClient returns the headers of a request from a client address nobody used before, for a server started with
// CTXFLOW_TRUSTED_IP_HEADER=x-test-client-ip: the sign-in and invitation routes are rate limited per address. The
// address is in 10.<prefix>.x.y.
func FromNewClient(prefix int) map[string]string {
	n := int(clientCounter.Add(1) - 1)
	return FromClient(prefix, n)
}

// FromClient returns the headers of a request from the client address 10.<prefix>.<n/250>.<n%250+1>.
func FromClient(prefix, n int) map[string]string {
	return map[string]string{"x-test-client-ip": fmt.Sprintf("10.%d.%d.%d", prefix, n/250, n%250+1)}
}

var linkPattern = regexp.MustCompile(`https?://[^\s"\\]+`)

// LoggedLink waits for the line that the log mail transport wrote to the output of s for a mail to email whose subject
// starts with subject, and returns the first URL in it. It fails the test after 4 s.
func (s *Server) LoggedLink(t testing.TB, email, subject string) string {
	t.Helper()
	want := "mail: to " + email + ": " + subject
	for range 40 {
		for _, line := range strings.Split(s.Output(), "\n") {
			if strings.Contains(line, want) {
				if link := linkPattern.FindString(line); link != "" {
					return link
				}
			}
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatalf("no %q mail was logged for %s", subject, email)
	return ""
}

// HoursUntil returns how many hours from now the time at is.
func HoursUntil(at time.Time) float64 { return time.Until(at).Hours() }
