//go:build integration

package auth

import (
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"

	"github.com/google/uuid"
)

const (
	resetSubject   = "Reset your ctxflow password"
	confirmSubject = "Confirm your email for ctxflow"
	requestReset   = "/api/v1/auth/request-password-reset"
	resetRoute     = "/api/v1/auth/reset-password"
	sendVerify     = "/api/v1/auth/send-verification-email"
	acceptInvite   = "/api/v1/auth/organization/accept-invitation"
	// newPassword is a valid new password (12 to 128 characters).
	newPassword = "a brand new passphrase"
	// resetClientPrefix is the 10.<n> block of the client addresses of the requests of this file; resetFixedClient is
	// the one address the rate limit cases share.
	resetClientPrefix = 12
	resetFixedClient  = "10.13.0.1"
)

// statusOK is the body of the reset and verification requests.
const statusOK = `{"status":true}`

// providersReset is the part of GET /api/v1/auth-providers that tells whether a password reset is available.
type providersReset struct {
	PasswordReset bool `json:"passwordReset"`
}

// passwordResetOf reads auth-providers and checks the body against the contract.
func passwordResetOf(t *testing.T, s *harness.Server) bool {
	t.Helper()
	res := harness.API(t, s, harness.Anonymous, http.MethodGet, "/api/v1/auth-providers", nil)
	if res.Status != http.StatusOK {
		t.Fatalf("auth-providers -> %d: %s", res.Status, res.Body)
	}
	res.ValidateContract(t)
	return harness.Decode[providersReset](t, res).PasswordReset
}

// startInstanceWith starts a server on an empty instance with the given CTXFLOW_AUTH_METHODS, with the log mail
// transport or none, and the extra options. It trusts the x-test-client-ip header, so that the per-address limits do not
// couple the cases.
func startInstanceWith(t *testing.T, methods string, mail bool, extra ...harness.ServerOption) *instance {
	t.Helper()
	empty := harness.NewEmptyInstance(t)
	opts := []harness.ServerOption{
		harness.WithDatabaseURL(empty.AppURL),
		harness.WithEnv("CTXFLOW_AUTH_METHODS", methods),
		harness.WithEnv("CTXFLOW_TRUSTED_IP_HEADER", "x-test-client-ip"),
		harness.WithEnv("CTXFLOW_INSTANCE_ADMINS", adminEmail),
	}
	if !mail {
		opts = append(opts, harness.WithoutEnv("CTXFLOW_MAIL_TRANSPORT", "CTXFLOW_SMTP_URL"))
	}
	return &instance{s: harness.StartServer(t, append(opts, extra...)...), db: empty.Pool(t)}
}

// resetSuite is an instance with its first admin created, and an organization the admin invites to.
type resetSuite struct {
	*instance
	org         string
	adminID     string
	adminCookie string
}

// joined is a user who created a password account through an invitation.
type joined struct {
	email, invitationID, cookie string
}

func newResetSuite(t *testing.T, methods string, mail bool, extra ...harness.ServerOption) *resetSuite {
	t.Helper()
	f := &resetSuite{instance: startInstanceWith(t, methods, mail, extra...)}
	created := f.setup(t, account{Name: "Admin", Email: adminEmail, Password: password})
	if created.Status != http.StatusOK {
		t.Fatalf("setup -> %d: %s", created.Status, created.Body)
	}
	f.adminCookie = created.SessionCookie()
	f.adminID = harness.OneOn[string](t, f.db, `select id from "user" where email = $1`, adminEmail)
	f.org = "org-" + uuid.NewString()
	harness.ExecOn(t, f.db, `insert into organization (id, name, slug, created_at) values ($1, 'reset', $1, now())`, f.org)
	return f
}

// join invites a fresh address, creates its password account through the join route and returns it.
func (f *resetSuite) joinUser(t *testing.T) joined {
	t.Helper()
	email := "user-" + uuid.NewString() + "@example.test"
	id := harness.SeedInvitationOn(t, f.db, f.org, harness.InvitationOpts{Email: email, InviterID: f.adminID})
	res := f.join(t, account{Name: "Invited", Email: email, Password: password, InvitationID: id})
	if res.Status != http.StatusOK {
		t.Fatalf("join -> %d: %s", res.Status, res.Body)
	}
	return joined{email: email, invitationID: id, cookie: res.SessionCookie()}
}

// call sends an anonymous or cookie request from an address nobody used before.
func (f *resetSuite) call(t *testing.T, cookie, path string, body any) harness.Resp {
	t.Helper()
	cred := harness.Anonymous
	if cookie != "" {
		cred = harness.Credential{Cookie: cookie}
	}
	return harness.APIWithHeaders(t, f.s, cred, harness.FromNewClient(resetClientPrefix), http.MethodPost, path, body)
}

func (f *resetSuite) requestFor(t *testing.T, email string) harness.Resp {
	t.Helper()
	return f.call(t, "", requestReset, map[string]any{"email": email})
}

func (f *resetSuite) reset(t *testing.T, token, next string) harness.Resp {
	t.Helper()
	return f.call(t, "", resetRoute, map[string]any{"token": token, "newPassword": next})
}

// verificationIDs lists the identifiers of the verification rows, never nil.
func (f *resetSuite) verificationIDs(t *testing.T) []string {
	t.Helper()
	return append([]string{}, f.verificationIdentifiers(t)...)
}

// verificationIdentifiers lists the identifiers of the verification rows, in a stable order.
func (f *resetSuite) verificationIdentifiers(t *testing.T) []string {
	t.Helper()
	return harness.RowsOn[string](t, f.db, `select identifier from verification order by identifier`)
}

// rowsSince lists the verification rows whose identifier is not in before, oldest first.
func (f *resetSuite) rowsSince(t *testing.T, before []string) []harness.VerificationRow {
	t.Helper()
	return harness.RowsOn[harness.VerificationRow](t, f.db, `select identifier, value, expires_at from verification
		where identifier <> all($1) order by created_at`, before)
}

func (f *resetSuite) verified(t *testing.T, email string) bool {
	t.Helper()
	return harness.OneOn[bool](t, f.db, `select email_verified from "user" where id = (select id from "user" where email = $1)`, email)
}

func (f *resetSuite) sessionCount(t *testing.T, email string) int {
	t.Helper()
	return harness.OneOn[int](t, f.db, `select count(*)::int from session where user_id = (select id from "user" where email = $1)`, email)
}

// expire makes a verification row expired.
func (f *resetSuite) expire(t *testing.T, row harness.VerificationRow) {
	t.Helper()
	harness.ExecOn(t, f.db, `update verification set expires_at = now() - interval '1 minute' where identifier = $1`, row.Identifier)
}

// assertTokenNotStored checks that no verification row holds the token itself (it is stored as a hash).
func (f *resetSuite) assertTokenNotStored(t *testing.T, token string) {
	t.Helper()
	got := harness.RowsOn[string](t, f.db, `select id from verification where position($1 in identifier) > 0 or position($1 in value) > 0`, token)
	if len(got) != 0 {
		t.Errorf("the token itself is stored in %d verification rows", len(got))
	}
}

// tokenOf returns the token query parameter of a link.
func tokenOf(t *testing.T, link string) string {
	t.Helper()
	parsed, err := url.Parse(link)
	if err != nil {
		t.Fatal(err)
	}
	token := parsed.Query().Get("token")
	if token == "" {
		t.Fatalf("no token in the link %s", link)
	}
	return token
}

// assertExpiresIn checks that a verification row expires between lo and hi from now.
func assertExpiresIn(t *testing.T, row harness.VerificationRow, lo, hi time.Duration) {
	t.Helper()
	if left := time.Until(row.ExpiresAt); left < lo || left > hi {
		t.Errorf("the token expires in %s, want between %s and %s", left, lo, hi)
	}
}

// assertStatusOK checks a 200 answer with the body {"status":true}.
func assertStatusOK(t *testing.T, res harness.Resp) {
	t.Helper()
	if res.Status != http.StatusOK || strings.TrimSpace(string(res.Body)) != statusOK {
		t.Errorf("-> %d %s, want 200 %s", res.Status, res.Body, statusOK)
	}
}

// assertRuleCode checks a refusal that carries a rule code of the auth or organizations flows (not a code the API
// declares, so AssertEnvelope does not apply): the HTTP status, the envelope keys defined, code, status and message, the
// status of the body equal to the HTTP status, and the code.
func assertRuleCode(t *testing.T, res harness.Resp, status int, code string) {
	t.Helper()
	if res.Status != status {
		t.Fatalf("status %d, want %d: %s", res.Status, status, res.Body)
	}
	body := harness.Decode[map[string]any](t, res)
	for _, key := range []string{"defined", "code", "status", "message"} {
		if _, ok := body[key]; !ok {
			t.Errorf("error body %s lacks %q", res.Body, key)
		}
	}
	if got, ok := body["status"].(float64); !ok || int(got) != status {
		t.Errorf("body status %v, want %d", body["status"], status)
	}
	if body["code"] != code {
		t.Errorf("code %v, want %s: %s", body["code"], code, res.Body)
	}
}

// assertInvalidToken checks the refusal of a token that is unknown, used or expired.
func assertInvalidToken(t *testing.T, res harness.Resp) {
	t.Helper()
	assertRuleCode(t, res, http.StatusBadRequest, "INVALID_TOKEN")
}

// TestPasswordReset checks the password reset by email (AC1, AC2) on a server with password sign-in and mail.
func TestPasswordReset(t *testing.T) {
	f := newResetSuite(t, "password", true)
	t.Run("AC1 reports passwordReset in auth-providers", func(t *testing.T) {
		if !passwordResetOf(t, f.s) {
			t.Error("passwordReset is false, want true with password sign-in and a mail transport")
		}
	})
	t.Run("AC1 AC2 resets a password by the mailed link: sessions end, the user is signed in, a link works once", f.fullReset)
	t.Run("AC2 keeps the token usable after a refused length, and takes 128 characters", f.passwordLength)
	t.Run("AC2 refuses an unknown, a used and an expired token with INVALID_TOKEN and changes nothing", f.invalidToken)
	t.Run("AC1 answers an unknown email and an account with no password like a known one, and sends no mail", f.noEnumeration)
	t.Run("AC1 limits the requests to 3 per 60 s per client address", f.requestRateLimit)
}

// fullReset is the whole journey: two requests, the first link resets, every other session ends.
func (f *resetSuite) fullReset(t *testing.T) {
	user := f.joinUser(t)
	otherCookie := f.signIn(t, user.email, password).SessionCookie()
	if f.verified(t, user.email) {
		t.Fatal("the joined user is verified before the reset, want unverified (mail is configured)")
	}
	before := f.verificationIDs(t)

	assertStatusOK(t, f.requestFor(t, user.email))
	assertStatusOK(t, f.requestFor(t, user.email))
	links := f.s.LoggedLinks(t, user.email, resetSubject, 2)
	if len(links) != 2 || links[0] == links[1] {
		t.Fatalf("links %v, want two different links", links)
	}
	for _, link := range links {
		if !strings.HasPrefix(link, f.s.BaseURL+"/reset-password?token=") {
			t.Errorf("link %q, want %s/reset-password?token=<token>", link, f.s.BaseURL)
		}
		f.assertTokenNotStored(t, tokenOf(t, link))
	}
	// Two live tokens (the second request did not invalidate the first), each expiring in 30 minutes.
	rows := f.rowsSince(t, before)
	if len(rows) != 2 {
		t.Fatalf("%d new verification rows, want 2", len(rows))
	}
	for _, row := range rows {
		assertExpiresIn(t, row, 28*time.Minute, 31*time.Minute)
	}

	first := f.reset(t, tokenOf(t, links[0]), newPassword)
	if first.Status != http.StatusOK {
		t.Fatalf("reset -> %d: %s", first.Status, first.Body)
	}
	f.assertSignedInAfterReset(t, user, first.SessionCookie(), otherCookie)
	if left := f.rowsSince(t, before); len(left) != 1 {
		t.Errorf("%d verification rows after the first reset, want 1 (the used token is gone)", len(left))
	}

	// Single use: the same link again is refused, and the other link still works once.
	assertInvalidToken(t, f.reset(t, tokenOf(t, links[0]), "yet another passphrase"))
	second := f.reset(t, tokenOf(t, links[1]), "yet another passphrase")
	if second.Status != http.StatusOK {
		t.Fatalf("reset with the second link -> %d: %s", second.Status, second.Body)
	}
	assertInvalidToken(t, f.reset(t, tokenOf(t, links[1]), "and one more passphrase"))
	if got := f.rowsSince(t, before); len(got) != 0 {
		t.Errorf("%d verification rows left, want 0", len(got))
	}
	if res := f.signIn(t, user.email, newPassword); res.Status != http.StatusUnauthorized {
		t.Errorf("the first reset password after the second reset -> %d, want 401", res.Status)
	}
	if res := f.signIn(t, user.email, "yet another passphrase"); res.Status != http.StatusOK {
		t.Errorf("the last reset password -> %d, want 200", res.Status)
	}
}

// assertSignedInAfterReset checks the effects of a successful reset: the new session, the ended ones, the passwords.
func (f *resetSuite) assertSignedInAfterReset(t *testing.T, user joined, newCookie, otherCookie string) {
	t.Helper()
	if newCookie == "" {
		t.Fatal("the reset set no session cookie")
	}
	session := harness.Decode[harness.SessionBody](t, sessionOf(t, f.s, newCookie))
	if session.User.Email != user.email || !session.User.EmailVerified {
		t.Errorf("session user %+v, want %s verified (a reset by email proves the address)", session.User, user.email)
	}
	for name, cookie := range map[string]string{"join": user.cookie, "sign-in": otherCookie} {
		if got := strings.TrimSpace(string(sessionOf(t, f.s, cookie).Body)); got != "null" {
			t.Errorf("the %s session still answers %s, want null", name, got)
		}
	}
	if got := f.sessionCount(t, user.email); got != 1 {
		t.Errorf("%d sessions of the user, want only the new one", got)
	}
	if !f.verified(t, user.email) {
		t.Error("user.email_verified is false after the reset, want true")
	}
	if res := f.signIn(t, user.email, password); res.Status != http.StatusUnauthorized {
		t.Errorf("old password -> %d, want 401", res.Status)
	}
	if res := f.signIn(t, user.email, newPassword); res.Status != http.StatusOK {
		t.Errorf("new password -> %d, want 200", res.Status)
	}
}

func (f *resetSuite) passwordLength(t *testing.T) {
	user := f.joinUser(t)
	before := f.verificationIDs(t)
	assertStatusOK(t, f.requestFor(t, user.email))
	token := tokenOf(t, f.s.LoggedLinks(t, user.email, resetSubject, 1)[0])
	rows := f.rowsSince(t, before)

	for name, next := range map[string]string{"11 characters": strings.Repeat("x", 11), "129 characters": strings.Repeat("x", 129)} {
		if res := f.reset(t, token, next); res.Status != http.StatusBadRequest {
			t.Errorf("%s -> %d, want 400: %s", name, res.Status, res.Body)
		}
	}
	// Nothing changed: the token is still there, the old password still works, no session ended.
	if got := f.rowsSince(t, before); len(got) != len(rows) {
		t.Errorf("%d verification rows after the refusals, want %d", len(got), len(rows))
	}
	if res := f.signIn(t, user.email, password); res.Status != http.StatusOK {
		t.Errorf("old password after the refusals -> %d, want 200", res.Status)
	}
	if got := strings.TrimSpace(string(sessionOf(t, f.s, user.cookie).Body)); got == "null" {
		t.Error("the join session ended after a refused reset")
	}
	// The token is usable, and 128 characters are accepted.
	long := strings.Repeat("y", 128)
	if res := f.reset(t, token, long); res.Status != http.StatusOK {
		t.Fatalf("reset with 128 characters -> %d: %s", res.Status, res.Body)
	}
	if res := f.signIn(t, user.email, long); res.Status != http.StatusOK {
		t.Errorf("128-character password -> %d, want 200", res.Status)
	}
}

func (f *resetSuite) invalidToken(t *testing.T) {
	assertInvalidToken(t, f.reset(t, "not-a-live-token", newPassword))

	user := f.joinUser(t)
	before := f.verificationIDs(t)
	assertStatusOK(t, f.requestFor(t, user.email))
	token := tokenOf(t, f.s.LoggedLinks(t, user.email, resetSubject, 1)[0])
	rows := f.rowsSince(t, before)
	if len(rows) != 1 {
		t.Fatalf("%d new verification rows, want 1", len(rows))
	}
	f.expire(t, rows[0])
	assertInvalidToken(t, f.reset(t, token, newPassword))
	if res := f.signIn(t, user.email, password); res.Status != http.StatusOK {
		t.Errorf("old password after an expired link -> %d, want 200", res.Status)
	}
	if f.verified(t, user.email) {
		t.Error("an expired link verified the email")
	}
}

func (f *resetSuite) noEnumeration(t *testing.T) {
	// An account with no password (SQL: the API makes only users with a password here).
	const passwordless = "no-password-reset@example.test"
	harness.ExecOn(t, f.db, `insert into "user" (id, name, email, email_verified) values ($1, 'it', $2, true)`, "usr-"+uuid.NewString(), passwordless)
	known := f.joinUser(t)
	before := f.verificationIDs(t)

	knownAnswer := f.requestFor(t, known.email)
	assertStatusOK(t, knownAnswer)
	for _, email := range []string{"nobody-" + uuid.NewString() + "@example.test", passwordless} {
		res := f.requestFor(t, email)
		if res.Status != knownAnswer.Status || string(res.Body) != string(knownAnswer.Body) {
			t.Errorf("%s: %d %s, want the answer of a known email: %d %s", email, res.Status, res.Body, knownAnswer.Status, knownAnswer.Body)
		}
		if got := f.s.LoggedMailCount(email, resetSubject); got != 0 {
			t.Errorf("%d reset mails to %s, want none", got, email)
		}
	}
	// The known email got its mail and its row; the other two requests wrote nothing.
	f.s.LoggedLinks(t, known.email, resetSubject, 1)
	if got := f.rowsSince(t, before); len(got) != 1 {
		t.Errorf("%d new verification rows, want 1 (only for the account with a password)", len(got))
	}
	if got := f.s.LoggedMailCount(passwordless, resetSubject); got != 0 {
		t.Errorf("%d reset mails to the account with no password, want none", got)
	}
}

func (f *resetSuite) requestRateLimit(t *testing.T) {
	ip := map[string]string{"x-test-client-ip": resetFixedClient}
	ask := func() harness.Resp {
		return harness.APIWithHeaders(t, f.s, harness.Anonymous, ip, http.MethodPost, requestReset,
			map[string]any{"email": "rate-" + uuid.NewString() + "@example.test"})
	}
	for i := 1; i <= 3; i++ {
		if res := ask(); res.Status != http.StatusOK {
			t.Fatalf("request %d -> %d: %s", i, res.Status, res.Body)
		}
	}
	limited := ask()
	if limited.Status != http.StatusTooManyRequests {
		t.Fatalf("the 4th request -> %d, want 429", limited.Status)
	}
	if retry, err := strconv.Atoi(limited.Header.Get("Retry-After")); err != nil || retry <= 0 || retry > 60 {
		t.Errorf("Retry-After %q, want 1 to 60", limited.Header.Get("Retry-After"))
	}
}

// TestPasswordResetUnavailable checks the servers where a reset is not available (AC1, AC2).
func TestPasswordResetUnavailable(t *testing.T) {
	cases := []struct {
		name    string
		methods string
		mail    bool
		// resetStatus is the answer of reset-password for an unknown token: it works with no mail (tokens come from
		// other channels), and is off when password sign-in is.
		resetStatus int
	}{
		{"password sign-in without a mail transport", "password", false, http.StatusBadRequest},
		{"a mail transport without password sign-in", "magic-link", true, http.StatusNotFound},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) { assertResetUnavailable(t, c.methods, c.mail, c.resetStatus) })
	}
}

// assertResetUnavailable starts a server and checks that it offers no reset request.
func assertResetUnavailable(t *testing.T, methods string, mail bool, resetStatus int) {
	t.Helper()
	opts := []harness.ServerOption{harness.WithEnv("CTXFLOW_AUTH_METHODS", methods)}
	if !mail {
		opts = append(opts, harness.WithoutEnv("CTXFLOW_MAIL_TRANSPORT", "CTXFLOW_SMTP_URL"))
	}
	s := harness.StartServer(t, opts...)
	if passwordResetOf(t, s) {
		t.Error("passwordReset is true, want false")
	}
	const email = "unavailable@example.test"
	if res := harness.API(t, s, harness.Anonymous, http.MethodPost, requestReset, map[string]any{"email": email}); res.Status != http.StatusNotFound {
		t.Errorf("request-password-reset -> %d, want 404", res.Status)
	}
	if got := s.LoggedMailCount(email, resetSubject); got != 0 {
		t.Errorf("%d reset mails, want none", got)
	}
	res := harness.API(t, s, harness.Anonymous, http.MethodPost, resetRoute, map[string]any{"token": "x", "newPassword": newPassword})
	if res.Status != resetStatus {
		t.Errorf("reset-password -> %d, want %d", res.Status, resetStatus)
	}
	if resetStatus == http.StatusBadRequest {
		assertInvalidToken(t, res)
	}
}

// TestEmailVerification checks the verification of password accounts created by invitation (AC3).
func TestEmailVerification(t *testing.T) {
	f := newResetSuite(t, "password", true)
	t.Run("AC3 creates the account unverified, mails a 24 h link, verifies once, and then the invitation can be accepted", f.joinVerifyAccept)
	t.Run("AC3 refuses an expired verification link with INVALID_TOKEN and leaves the user unverified", f.expiredVerification)
	t.Run("AC3 sends no mail to an already verified user, refuses an anonymous request, and limits to 3 per 60 s", f.resendLimits)
	t.Run("keeps the raw /api/auth paths of these features closed (404)", func(t *testing.T) {
		for _, path := range []string{"/request-password-reset", "/reset-password", "/send-verification-email", "/sign-up/email", "/verify-password"} {
			if res := f.post(t, "/api/auth"+path, map[string]any{}); res.Status != http.StatusNotFound {
				t.Errorf("POST /api/auth%s -> %d, want 404", path, res.Status)
			}
		}
		if res := harness.GetNoFollow(t, f.s.BaseURL+"/api/auth/reset-password/some-token?callbackURL=/", nil); res.Status != http.StatusNotFound {
			t.Errorf("GET /api/auth/reset-password/:token -> %d, want 404", res.Status)
		}
	})
}

func (f *resetSuite) acceptStatus(t *testing.T, user joined) harness.Resp {
	t.Helper()
	return f.call(t, user.cookie, acceptInvite, map[string]any{"invitationId": user.invitationID})
}

func (f *resetSuite) joinVerifyAccept(t *testing.T) {
	before := f.verificationIDs(t)
	user := f.joinUser(t)
	if f.verified(t, user.email) {
		t.Error("user.email_verified is true after the join, want false")
	}
	if session := harness.Decode[harness.SessionBody](t, sessionOf(t, f.s, user.cookie)); session.User.EmailVerified {
		t.Errorf("session user %+v, want unverified", session.User)
	}
	joinLink := f.s.LoggedLinks(t, user.email, confirmSubject, 1)[0]
	if !strings.HasPrefix(joinLink, f.s.BaseURL+"/api/auth/verify-email?token=") {
		t.Errorf("link %q, want %s/api/auth/verify-email?token=<token>", joinLink, f.s.BaseURL)
	}
	f.assertTokenNotStored(t, tokenOf(t, joinLink))
	rows := f.rowsSince(t, before)
	if len(rows) != 1 {
		t.Fatalf("%d new verification rows, want 1", len(rows))
	}
	assertExpiresIn(t, rows[0], 23*time.Hour, 25*time.Hour)

	// Unverified: the invitation cannot be accepted.
	refused := f.acceptStatus(t, user)
	assertRuleCode(t, refused, http.StatusForbidden, "EMAIL_VERIFICATION_REQUIRED_BEFORE_ACCEPTING_OR_REJECTING_INVITATION")

	// Resend: a new mail with a new link.
	assertStatusOK(t, f.call(t, user.cookie, sendVerify, nil))
	links := f.s.LoggedLinks(t, user.email, confirmSubject, 2)
	if links[1] == joinLink {
		t.Error("the resent link is the join link, want a new one")
	}

	// The link verifies, redirects to the app with the notice, and works once.
	verified := harness.GetNoFollow(t, links[1], nil)
	wantTarget := "/?emailVerified=1&email=" + url.QueryEscape(user.email)
	if loc := verified.Header.Get("Location"); verified.Status < 300 || verified.Status >= 400 || !strings.HasSuffix(loc, wantTarget) {
		t.Fatalf("verify -> %d, location %q, want a redirect to %s", verified.Status, loc, wantTarget)
	}
	if !f.verified(t, user.email) {
		t.Error("user.email_verified is false after the link, want true")
	}
	if session := harness.Decode[harness.SessionBody](t, sessionOf(t, f.s, user.cookie)); !session.User.EmailVerified {
		t.Errorf("session user %+v, want verified (read back)", session.User)
	}
	replay := harness.GetNoFollow(t, links[1], nil)
	if loc := replay.Header.Get("Location"); !strings.HasSuffix(loc, "/login?error=INVALID_TOKEN") {
		t.Errorf("replay location %q, want .../login?error=INVALID_TOKEN", loc)
	}

	// Verified: the pending invitation can be accepted.
	if res := f.acceptStatus(t, user); res.Status != http.StatusOK {
		t.Fatalf("accept after verifying -> %d: %s", res.Status, res.Body)
	}
	if got := harness.OneOn[string](t, f.db, `select status from invitation where id = $1`, user.invitationID); got != "accepted" {
		t.Errorf("invitation status %s, want accepted", got)
	}
	members := harness.RowsOn[string](t, f.db, `select m.id from member m join "user" u on u.id = m.user_id where u.email = $1 and m.organization_id = $2`, user.email, f.org)
	if len(members) != 1 {
		t.Errorf("%d member rows, want 1", len(members))
	}
}

func (f *resetSuite) expiredVerification(t *testing.T) {
	before := f.verificationIDs(t)
	user := f.joinUser(t)
	link := f.s.LoggedLinks(t, user.email, confirmSubject, 1)[0]
	rows := f.rowsSince(t, before)
	if len(rows) != 1 {
		t.Fatalf("%d new verification rows, want 1", len(rows))
	}
	f.expire(t, rows[0])
	res := harness.GetNoFollow(t, link, nil)
	if loc := res.Header.Get("Location"); !strings.HasSuffix(loc, "/login?error=INVALID_TOKEN") {
		t.Errorf("location %q, want .../login?error=INVALID_TOKEN", loc)
	}
	if f.verified(t, user.email) {
		t.Error("an expired link verified the user")
	}
	if got := harness.GetNoFollow(t, f.s.BaseURL+"/api/auth/verify-email?token=not-a-token", nil).Header.Get("Location"); !strings.HasSuffix(got, "/login?error=INVALID_TOKEN") {
		t.Errorf("unknown token location %q, want .../login?error=INVALID_TOKEN", got)
	}
}

func (f *resetSuite) resendLimits(t *testing.T) {
	// The first admin is verified: a resend answers 200 and sends nothing.
	before := f.verificationIDs(t)
	assertStatusOK(t, f.call(t, f.adminCookie, sendVerify, nil))
	if got := f.rowsSince(t, before); len(got) != 0 {
		t.Errorf("%d new verification rows for a verified user, want 0", len(got))
	}
	if got := f.s.LoggedMailCount(adminEmail, confirmSubject); got != 0 {
		t.Errorf("%d confirmation mails to a verified user, want none", got)
	}
	if res := f.call(t, "", sendVerify, nil); res.Status != http.StatusUnauthorized {
		t.Errorf("anonymous resend -> %d, want 401", res.Status)
	} else {
		assertErrorCode(t, res, http.StatusUnauthorized, "UNAUTHORIZED")
	}
	ip := map[string]string{"x-test-client-ip": resetFixedClient}
	ask := func() harness.Resp {
		return harness.APIWithHeaders(t, f.s, harness.Credential{Cookie: f.adminCookie}, ip, http.MethodPost, sendVerify, nil)
	}
	for i := 1; i <= 3; i++ {
		if res := ask(); res.Status != http.StatusOK {
			t.Fatalf("resend %d -> %d: %s", i, res.Status, res.Body)
		}
	}
	if res := ask(); res.Status != http.StatusTooManyRequests {
		t.Errorf("the 4th resend -> %d, want 429", res.Status)
	}
}

// TestJoinWithoutMail checks that an account created by invitation stays verified when no mail is configured (AC3).
func TestJoinWithoutMail(t *testing.T) {
	f := newResetSuite(t, "password", false)
	t.Run("AC3 creates the account verified, sends no verification mail, and answers 404 to a resend", func(t *testing.T) {
		before := f.verificationIDs(t)
		user := f.joinUser(t)
		if !f.verified(t, user.email) {
			t.Error("user.email_verified is false after the join with no mail, want true")
		}
		if session := harness.Decode[harness.SessionBody](t, sessionOf(t, f.s, user.cookie)); !session.User.EmailVerified {
			t.Errorf("session user %+v, want verified", session.User)
		}
		if got := f.rowsSince(t, before); len(got) != 0 {
			t.Errorf("%d new verification rows, want 0", len(got))
		}
		if res := f.call(t, user.cookie, sendVerify, nil); res.Status != http.StatusNotFound {
			t.Errorf("send-verification-email -> %d, want 404", res.Status)
		}
		// The invitation can be accepted at once.
		if res := f.acceptStatus(t, user); res.Status != http.StatusOK {
			t.Errorf("accept -> %d: %s", res.Status, res.Body)
		}
	})
}
