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
	return fromClient(prefix, n)
}

// fromClient returns the headers of a request from the client address 10.<prefix>.<n/250>.<n%250+1>.
func fromClient(prefix, n int) map[string]string {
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

// SignSession returns the Cookie header value of a session whose token is token, signed as the server does. Use it
// for a session row inserted by hand (SeedMember does it for the sessions it seeds).
func SignSession(token string) string { return sessionCookie(token) }

// SessionBody is the part of GET /api/v1/auth/session that the tests read.
type SessionBody struct {
	User struct {
		Email         string `json:"email"`
		EmailVerified bool   `json:"emailVerified"`
	} `json:"user"`
	Session struct {
		ActiveOrganizationID *string `json:"activeOrganizationId"`
	} `json:"session"`
}

// NoOrganization is how SessionOrganizations shows a session with no active organization.
const NoOrganization = "null"

// SessionOrganizations lists the active organization of every session of a user, oldest session first, and
// NoOrganization for a session with none.
func SessionOrganizations(t testing.TB, userID string) []string {
	t.Helper()
	return Rows[string](t, `select coalesce(active_organization_id, 'null') from session where user_id = $1 order by created_at, id`, userID)
}

// VerificationRow is a row of the verification table.
type VerificationRow struct {
	Identifier string    `db:"identifier"`
	Value      string    `db:"value"`
	ExpiresAt  time.Time `db:"expires_at"`
}

// DeleteAccountRows lists the account delete links of a user (verification rows), oldest first.
func DeleteAccountRows(t testing.TB, userID string) []VerificationRow {
	t.Helper()
	return Rows[VerificationRow](t, `select identifier, value, expires_at from verification
		where identifier like 'delete-account-%' and value = $1 order by created_at`, userID)
}

// DeleteAccountToken is the token of the link in a DeleteAccountRows row.
func (v VerificationRow) DeleteAccountToken() string {
	return strings.TrimPrefix(v.Identifier, "delete-account-")
}

// RequestAccountDeleteLink asks for the account delete mail as cred, requires 200 and returns the newest link row.
func RequestAccountDeleteLink(t testing.TB, s *Server, cred Credential, userID string) VerificationRow {
	t.Helper()
	if res := API(t, s, cred, http.MethodPost, "/api/v1/auth/delete-user", map[string]any{}); res.Status != http.StatusOK {
		t.Fatalf("delete-user -> %d: %s", res.Status, res.Body)
	}
	rows := DeleteAccountRows(t, userID)
	if len(rows) == 0 {
		t.Fatal("no delete-account verification row")
	}
	return rows[len(rows)-1]
}

// AccountLinkRows counts the verification rows of an account delete link token.
func AccountLinkRows(t testing.TB, token string) int {
	t.Helper()
	return len(Rows[int](t, `select 1 from verification where identifier = $1`, "delete-account-"+token))
}

// UserExists reports whether the user row exists.
func UserExists(t testing.TB, userID string) bool {
	t.Helper()
	return len(Rows[int](t, `select 1 from "user" where id = $1`, userID)) > 0
}

// Find returns the first item of items for which match holds, and fails the test when there is none: a lookup that
// must not pass when the item is missing.
func Find[T any](t testing.TB, items []T, what string, match func(T) bool) T {
	t.Helper()
	for _, item := range items {
		if match(item) {
			return item
		}
	}
	t.Fatalf("%s: not found among %d items", what, len(items))
	var zero T
	return zero
}
