//go:build integration

package auth

import (
	"net/http"
	"strings"
	"testing"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
)

const (
	password   = "correct horse battery staple"
	adminEmail = "first-admin@example.test"
	otherAdmin = "second-admin@example.test"
	// clientPrefix is the 10.<n> block of the client addresses of the sign-ins of this file.
	clientPrefix = 9
)

// account is the body of the setup and join routes.
type account struct {
	Name         string `json:"name"`
	Email        string `json:"email"`
	Password     string `json:"password"`
	InvitationID string `json:"invitationId,omitempty"`
}

// instance is a server on a database with no user in it.
type instance struct {
	s  *harness.Server
	db *pgxpool.Pool
}

// startInstance starts a password-only server on an empty instance. It trusts the x-test-client-ip header, so that
// every sign-in comes from a new address: the server limits sign-ins per address and the limit stays as configured.
func startInstance(t *testing.T, env map[string]string) *instance {
	t.Helper()
	empty := harness.NewEmptyInstance(t)
	opts := []harness.ServerOption{
		harness.WithDatabaseURL(empty.AppURL),
		harness.WithEnv("CTXFLOW_AUTH_METHODS", "password"),
		harness.WithoutEnv("CTXFLOW_MAIL_TRANSPORT", "CTXFLOW_SMTP_URL"),
		harness.WithEnvMap(env),
	}
	return &instance{s: harness.StartServer(t, opts...), db: empty.Pool(t)}
}

func (i *instance) post(t *testing.T, path string, body any) harness.Resp {
	t.Helper()
	return harness.API(t, i.s, harness.Anonymous, http.MethodPost, path, body)
}

func (i *instance) setup(t *testing.T, a account) harness.Resp {
	t.Helper()
	return i.post(t, "/api/v1/auth/setup", a)
}

func (i *instance) join(t *testing.T, a account) harness.Resp {
	t.Helper()
	return i.post(t, "/api/v1/auth/join", a)
}

func (i *instance) signIn(t *testing.T, email, pw string) harness.Resp {
	t.Helper()
	return harness.APIWithHeaders(t, i.s, harness.Anonymous, harness.FromNewClient(clientPrefix), http.MethodPost,
		"/api/v1/auth/sign-in/email", map[string]any{"email": email, "password": pw})
}

// sessionOf reads the session of a cookie: the body is JSON null for no session.
func sessionOf(t *testing.T, s *harness.Server, cookie string) harness.Resp {
	t.Helper()
	return harness.Get(t, s, harness.Credential{Cookie: cookie}, "/api/v1/auth/session")
}

// sessionBody is the part of GET /api/v1/auth/session the cases read.
type sessionBody struct {
	User struct {
		Email         string `json:"email"`
		EmailVerified bool   `json:"emailVerified"`
	} `json:"user"`
	Session struct {
		ActiveOrganizationID *string `json:"activeOrganizationId"`
	} `json:"session"`
}

// assertErrorCode checks the status and the envelope code of a refusal.
func assertErrorCode(t *testing.T, res harness.Resp, status int, code string) harness.Envelope {
	t.Helper()
	e := harness.AssertEnvelope(t, res, status)
	if e.Code != code {
		t.Errorf("code %s, want %s", e.Code, code)
	}
	return e
}

// assertAlwaysClosed checks the account endpoints that stay closed (404) whatever the sign-in methods: no sign-up
// through them, no reset, no verification mail.
func assertAlwaysClosed(t *testing.T, s *harness.Server) {
	t.Helper()
	for _, path := range []string{"/sign-up/email", "/request-password-reset", "/reset-password", "/send-verification-email", "/verify-password"} {
		if res := harness.API(t, s, harness.Anonymous, http.MethodPost, "/api/auth"+path, map[string]any{}); res.Status != http.StatusNotFound {
			t.Errorf("POST /api/auth%s -> %d, want 404", path, res.Status)
		}
	}
	callback := harness.GetNoFollow(t, s.BaseURL+"/api/auth/reset-password/token?callbackURL=/", nil)
	if callback.Status != http.StatusNotFound {
		t.Errorf("GET /api/auth/reset-password/:token -> %d, want 404", callback.Status)
	}
}

// gateSuite is the instance of the cases of TestPasswordSignUpGate; the cases build on each other.
type gateSuite struct {
	*instance
	guest string
}

// TestPasswordSignUpGate checks who may create the first account of an instance and who may join by invitation.
func TestPasswordSignUpGate(t *testing.T) {
	f := &gateSuite{instance: startInstance(t, map[string]string{
		"CTXFLOW_TRUSTED_IP_HEADER": "x-test-client-ip",
		"CTXFLOW_INSTANCE_ADMINS":   adminEmail + ", " + otherAdmin,
	})}
	t.Run("serves the first admin of an empty instance and refuses everyone else", f.firstAdmin)
	t.Run("serves an invitation holder only with the right id", f.invitationHolder)
	t.Run("keeps the reset, verification and sign-up endpoints closed with password enabled", func(t *testing.T) { assertAlwaysClosed(t, f.s) })
	t.Run("answers a failed sign-in the same whatever the reason", f.failedSignIn)
	t.Run("sets the active organization of a new session to the oldest live membership", f.activeOrganization)
	t.Run("answers GET /auth/password 401 without a session and set:false for a user with no password", f.passwordStatus)
	t.Run("changes a password, revokes the other sessions and refuses a repeat", f.changePassword)
}

func (f *gateSuite) providers(t *testing.T) authProviders { return providersOf(t, f.s) }

func (f *gateSuite) firstAdmin(t *testing.T) {
	if got := f.providers(t); !got.SetupOpen || !got.SetupAdminConfigured {
		t.Fatalf("providers %+v, want setup open and an admin configured", got)
	}
	// Not listed: refused, and nothing is written.
	stranger := f.setup(t, account{Name: "Stranger", Email: "stranger@example.test", Password: password})
	if e := assertErrorCode(t, stranger, http.StatusForbidden, "NOT_INSTANCE_ADMIN"); e.Data["code"] != "not_instance_admin" {
		t.Errorf("data %v, want code not_instance_admin", e.Data)
	}
	if got := len(harness.RowsOn[string](t, f.db, `select id from "user"`)); got != 0 {
		t.Errorf("%d users after a refused setup, want 0", got)
	}
	// Too short a password never reaches the rule.
	if short := f.setup(t, account{Name: "Admin", Email: adminEmail, Password: "short"}); short.Status != http.StatusBadRequest {
		t.Errorf("short password -> %d, want 400", short.Status)
	}

	// Listed (any case): created verified, signed in.
	verificationsBefore := harness.RowsOn[string](t, f.db, `select identifier from verification`)
	created := f.setup(t, account{Name: "Admin", Email: strings.ToUpper(adminEmail), Password: password})
	if created.Status != http.StatusOK {
		t.Fatalf("setup -> %d: %s", created.Status, created.Body)
	}
	cookie := created.SessionCookie()
	f.assertAdminCreated(t, created, cookie, verificationsBefore)

	// The instance is no longer waiting, and a second listed admin is refused too.
	if f.providers(t).SetupOpen {
		t.Error("setupOpen is still true after the first admin")
	}
	second := f.setup(t, account{Name: "Second", Email: otherAdmin, Password: password})
	if e := assertErrorCode(t, second, http.StatusConflict, "ALREADY_SET_UP"); e.Data["code"] != "already_set_up" {
		t.Errorf("data %v, want code already_set_up", e.Data)
	}
	// A stranger on a set-up instance gets the same answer: nothing says whether the email is listed.
	assertErrorCode(t, f.setup(t, account{Name: "Late", Email: "late@example.test", Password: password}), http.StatusConflict, "ALREADY_SET_UP")
}

// assertAdminCreated checks the rows and the answers after the first admin was created.
func (f *gateSuite) assertAdminCreated(t *testing.T, created harness.Resp, cookie string, verificationsBefore []string) {
	t.Helper()
	session := harness.Decode[sessionBody](t, sessionOf(t, f.s, cookie))
	if session.User.Email != adminEmail || !session.User.EmailVerified {
		t.Errorf("session user %+v, want %s verified", session.User, adminEmail)
	}
	type credential struct {
		Provider string `db:"provider"`
		Hashed   bool   `db:"hashed"`
	}
	if got := harness.OneOn[credential](t, f.db, `select provider_id as provider, password is not null and password <> $1 as hashed from account`, password); got != (credential{"credential", true}) {
		t.Errorf("account %+v, want a hashed credential", got)
	}
	// A verified user, a session with no active org, and no organization, member, invitation or verification row.
	type user struct {
		ID       string `db:"id"`
		Email    string `db:"email"`
		Verified bool   `db:"email_verified"`
	}
	u := harness.OneOn[user](t, f.db, `select id, email, email_verified from "user"`)
	if u.Email != adminEmail || !u.Verified {
		t.Errorf("user %+v, want %s verified", u, adminEmail)
	}
	if got := harness.OneOn[*string](t, f.db, `select active_organization_id from session`); got != nil {
		t.Errorf("active organization %v, want none", *got)
	}
	for _, q := range []string{`select id from member where user_id = $1`, `select id from invitation where inviter_id = $1`} {
		if got := len(harness.RowsOn[string](t, f.db, q, u.ID)); got != 0 {
			t.Errorf("%q returned %d rows, want 0", q, got)
		}
	}
	if got := harness.RowsOn[string](t, f.db, `select identifier from verification`); len(got) != len(verificationsBefore) {
		t.Errorf("verification rows %v, want %v: the setup left some", got, verificationsBefore)
	}
	if body := harness.Decode[map[string]any](t, created); len(body) != 1 || body["userId"] != u.ID {
		t.Errorf("setup body %s, want only the userId", created.Body)
	}
	status := harness.Get(t, f.s, harness.Credential{Cookie: cookie}, "/api/v1/auth/password")
	if got := harness.Decode[map[string]bool](t, status); len(got) != 2 || !got["enabled"] || !got["set"] {
		t.Errorf("password status %s, want enabled and set", status.Body)
	}
}

// invite inserts an invitation to the throwaway organization and returns its id.
func (f *gateSuite) invite(t *testing.T, org, email, inviter string, o harness.InvitationOpts) string {
	t.Helper()
	o.Email, o.InviterID = email, inviter
	return harness.SeedInvitationOn(t, f.db, org, o)
}

func (f *gateSuite) assertClosed(t *testing.T, res harness.Resp) {
	t.Helper()
	assertErrorCode(t, res, http.StatusForbidden, "SIGNUP_CLOSED")
}

func (f *gateSuite) invitationHolder(t *testing.T) {
	inviter := harness.OneOn[string](t, f.db, `select id from "user" where email = $1`, adminEmail)
	org := "org-" + uuid.NewString()
	harness.ExecOn(t, f.db, `insert into organization (id, name, slug, created_at) values ($1, 'pw', $1, now())`, org)
	const email = "invited@example.test"
	acct := func(email, invitation string) account {
		return account{Name: "Invited", Email: email, Password: password, InvitationID: invitation}
	}
	id := f.invite(t, org, email, inviter, harness.InvitationOpts{})
	other := f.invite(t, org, "someone-else@example.test", inviter, harness.InvitationOpts{})
	expired := f.invite(t, org, "expired@example.test", inviter, harness.InvitationOpts{Expires: "-1 hour"})
	cancelled := f.invite(t, org, "cancelled@example.test", inviter, harness.InvitationOpts{Status: "canceled"})

	f.assertClosed(t, f.join(t, acct(email, "no-such-id")))
	f.assertClosed(t, f.join(t, acct(email, other)))
	f.assertClosed(t, f.join(t, acct("expired@example.test", expired)))
	f.assertClosed(t, f.join(t, acct("cancelled@example.test", cancelled)))
	// The email has a pending invitation, but without its id the sign-up is not served.
	assertErrorCode(t, f.setup(t, acct(email, "")), http.StatusConflict, "ALREADY_SET_UP")
	if res := f.join(t, acct(email, "")); res.Status != http.StatusBadRequest {
		t.Errorf("join without an id -> %d, want 400", res.Status)
	}
	f.assertNoUser(t, email)

	f.joinWithRightID(t, acct(strings.ToUpper(email), id), email, id)
	// The email has an account now: the same refusal, and the password is not replaced.
	f.assertClosed(t, f.join(t, acct(email, id)))
	if res := f.signIn(t, email, password); res.Status != http.StatusOK {
		t.Errorf("sign-in -> %d, want 200", res.Status)
	}
	f.guest = f.inviteByOrdinaryUser(t, org, acct)
}

func (f *gateSuite) assertNoUser(t *testing.T, email string) {
	t.Helper()
	if got := len(harness.RowsOn[string](t, f.db, `select id from "user" where email = $1`, email)); got != 0 {
		t.Errorf("%d users with %s, want 0", got, email)
	}
}

// joinWithRightID checks a join with the right id and the email in another case: created verified and signed in.
func (f *gateSuite) joinWithRightID(t *testing.T, a account, email, id string) {
	t.Helper()
	created := f.join(t, a)
	if created.Status != http.StatusOK {
		t.Fatalf("join -> %d: %s", created.Status, created.Body)
	}
	session := harness.Decode[sessionBody](t, sessionOf(t, f.s, created.SessionCookie()))
	if session.User.Email != email || !session.User.EmailVerified {
		t.Errorf("session user %+v, want %s verified", session.User, email)
	}
	// The invitation stays pending, no member row, no active org, a credential account.
	if got := harness.OneOn[string](t, f.db, `select status from invitation where id = $1`, id); got != "pending" {
		t.Errorf("invitation status %s, want pending", got)
	}
	type joined struct {
		Members  int     `db:"members"`
		Active   *string `db:"active"`
		Provider string  `db:"provider"`
	}
	got := harness.OneOn[joined](t, f.db, `select (select count(*)::int from member m where m.user_id = u.id) as members,
			(select s.active_organization_id from session s where s.user_id = u.id) as active,
			(select a.provider_id from account a where a.user_id = u.id) as provider
		from "user" u where u.email = $1`, email)
	if got.Members != 0 || got.Active != nil || got.Provider != "credential" {
		t.Errorf("joined user %+v, want no member, no active org, a credential account", got)
	}
	// Read back: the preview now says the account exists.
	preview := harness.API(t, f.s, harness.Anonymous, http.MethodGet, "/api/v1/invitation-preview/"+id, nil)
	if body := harness.Decode[map[string]any](t, preview); body["accountExists"] != true {
		t.Errorf("preview %s, want accountExists", preview.Body)
	}
}

// inviteByOrdinaryUser checks that an ordinary user (who may create an organization and invite) cannot take a listed
// admin address by inviting it, while an instance admin can, and an ordinary invitation to an ordinary address is
// served. It returns the email of the ordinary guest.
func (f *gateSuite) inviteByOrdinaryUser(t *testing.T, org string, acct func(email, invitation string) account) string {
	t.Helper()
	member := "usr-" + uuid.NewString()
	harness.ExecOn(t, f.db, `insert into "user" (id, name, email, email_verified) values ($1, 'Member', 'ordinary-member@example.test', true)`, member)
	toAdminByMember := f.invite(t, org, otherAdmin, member, harness.InvitationOpts{})
	f.assertClosed(t, f.join(t, acct(otherAdmin, toAdminByMember)))
	f.assertNoUser(t, otherAdmin)
	const guest = "ordinary-guest@example.test"
	toOrdinary := f.invite(t, org, guest, member, harness.InvitationOpts{})
	if res := f.join(t, acct(guest, toOrdinary)); res.Status != http.StatusOK {
		t.Errorf("ordinary guest join -> %d: %s", res.Status, res.Body)
	}
	inviter := harness.OneOn[string](t, f.db, `select id from "user" where email = $1`, adminEmail)
	toAdminByAdmin := f.invite(t, org, otherAdmin, inviter, harness.InvitationOpts{})
	if res := f.join(t, acct(otherAdmin, toAdminByAdmin)); res.Status != http.StatusOK {
		t.Errorf("admin invited by an admin join -> %d: %s", res.Status, res.Body)
	}
	return guest
}

// seedPasswordless inserts a verified user with no password and a live session on the instance (SQL: the API makes
// only users with a password here) and returns the Cookie header value of the session.
func (f *gateSuite) seedPasswordless(t *testing.T, email string) string {
	t.Helper()
	id, token := uuid.NewString(), uuid.NewString()
	harness.ExecOn(t, f.db, `insert into "user" (id, name, email, email_verified) values ($1, 'it', $2, true)`, "usr-"+id, email)
	harness.ExecOn(t, f.db, `insert into session (id, expires_at, token, updated_at, user_id) values ($1, now() + interval '1 day', $2, now(), $3)`,
		"ses-"+id, token, "usr-"+id)
	return harness.SignSession(token)
}

func (f *gateSuite) failedSignIn(t *testing.T) {
	ok := f.signIn(t, adminEmail, password)
	if ok.Status != http.StatusOK {
		t.Fatalf("sign-in -> %d: %s", ok.Status, ok.Body)
	}
	if body := harness.Decode[sessionBody](t, ok); body.User.Email != adminEmail {
		t.Errorf("sign-in user %q, want %s", body.User.Email, adminEmail)
	}
	// A user who has no password (a magic-link or social account).
	f.seedPasswordless(t, "no-password@example.test")
	first := f.signIn(t, adminEmail, "not the password at all")
	if first.Status != http.StatusUnauthorized {
		t.Fatalf("wrong password -> %d, want 401", first.Status)
	}
	for name, res := range map[string]harness.Resp{
		"unknown email":   f.signIn(t, "nobody@example.test", password),
		"no password set": f.signIn(t, "no-password@example.test", password),
	} {
		if res.Status != first.Status || string(res.Body) != string(first.Body) {
			t.Errorf("%s: %d %s, want the answer of a wrong password: %d %s", name, res.Status, res.Body, first.Status, first.Body)
		}
	}
}

func (f *gateSuite) activeOrganization(t *testing.T) {
	userID := harness.OneOn[string](t, f.db, `select id from "user" where email = $1`, f.guest)
	// SQL: the server stamps member.created_at with the accept time, and an organization is marked deleted only by its
	// owner's delete flow; a past creation date and a marker are states the API cannot build in one test.
	mk := func(label, createdAt string, marked bool) string {
		org := "org-" + label + "-" + uuid.NewString()
		harness.ExecOn(t, f.db, `insert into organization (id, name, slug, created_at) values ($1, $2, $1, now())`, org, label)
		harness.ExecOn(t, f.db, `insert into member (id, organization_id, user_id, role, created_at) values ($1, $2, $3, 'member', $4::timestamptz)`,
			"mem-"+uuid.NewString(), org, userID, createdAt)
		if marked {
			harness.ExecOn(t, f.db, `insert into organization_deletion (tenant_id) values ($1)`, org)
		}
		return org
	}
	live := mk("live", "2025-02-01T00:00:00Z", false)
	mk("marked-older", "2025-01-01T00:00:00Z", true)
	mk("live-newer", "2025-03-01T00:00:00Z", false)
	otherSessions := harness.RowsOn[string](t, f.db, `select id from session where user_id <> $1 order by id`, userID)
	verificationsBefore := harness.RowsOn[string](t, f.db, `select identifier from verification`)

	res := f.signIn(t, f.guest, password)
	if res.Status != http.StatusOK {
		t.Fatalf("sign-in -> %d: %s", res.Status, res.Body)
	}
	session := harness.Decode[sessionBody](t, sessionOf(t, f.s, res.SessionCookie()))
	if got := session.Session.ActiveOrganizationID; got == nil || *got != live {
		t.Errorf("active organization %v, want %s", got, live)
	}
	// No verification, account or user change; other users' sessions stay.
	if got := harness.RowsOn[string](t, f.db, `select identifier from verification`); len(got) != len(verificationsBefore) {
		t.Errorf("verification rows %v, want %v", got, verificationsBefore)
	}
	after := harness.RowsOn[string](t, f.db, `select id from session where user_id <> $1 order by id`, userID)
	if strings.Join(after, ",") != strings.Join(otherSessions, ",") {
		t.Errorf("other sessions %v, want %v", after, otherSessions)
	}
	// A refused sign-in leaves no session.
	sessionsBefore := harness.RowsOn[string](t, f.db, `select id from session order by id`)
	if bad := f.signIn(t, f.guest, "wrong password at all"); bad.Status != http.StatusUnauthorized {
		t.Errorf("wrong password -> %d, want 401", bad.Status)
	}
	if got := harness.RowsOn[string](t, f.db, `select id from session order by id`); strings.Join(got, ",") != strings.Join(sessionsBefore, ",") {
		t.Errorf("sessions %v after a refused sign-in, want %v", got, sessionsBefore)
	}
}

func (f *gateSuite) passwordStatus(t *testing.T) {
	anon := harness.API(t, f.s, harness.Anonymous, http.MethodGet, "/api/v1/auth/password", nil)
	if anon.Status != http.StatusUnauthorized {
		t.Errorf("anonymous -> %d, want 401", anon.Status)
	}
	// A user with no password: a magic-link or social account.
	cookie := f.seedPasswordless(t, "pw-status@example.test")
	res := harness.Get(t, f.s, harness.Credential{Cookie: cookie}, "/api/v1/auth/password")
	if got := harness.Decode[map[string]bool](t, res); res.Status != http.StatusOK || len(got) != 2 || !got["enabled"] || got["set"] {
		t.Errorf("password status %d %s, want enabled and not set", res.Status, res.Body)
	}
}

func (f *gateSuite) changePassword(t *testing.T) {
	cookie := f.signIn(t, adminEmail, password).SessionCookie()
	otherCookie := f.signIn(t, adminEmail, password).SessionCookie()
	status := harness.Get(t, f.s, harness.Credential{Cookie: cookie}, "/api/v1/auth/password")
	if got := harness.Decode[map[string]bool](t, status); !got["enabled"] || !got["set"] {
		t.Errorf("password status %s, want enabled and set", status.Body)
	}
	// The server revokes the other sessions whether or not the client asks.
	change := func(current, next string) harness.Resp {
		return harness.API(t, f.s, harness.Credential{Cookie: cookie}, http.MethodPost, "/api/v1/auth/change-password",
			map[string]any{"currentPassword": current, "newPassword": next})
	}
	if res := change(password, password); res.Status != http.StatusBadRequest {
		t.Errorf("same password -> %d, want 400", res.Status)
	}
	if res := change("wrong password here", strings.Repeat("x", 14)); res.Status != http.StatusBadRequest {
		t.Errorf("wrong current password -> %d, want 400", res.Status)
	}
	if res := change(password, "another long password"); res.Status != http.StatusOK {
		t.Fatalf("change -> %d: %s", res.Status, res.Body)
	}

	if stale := sessionOf(t, f.s, otherCookie); strings.TrimSpace(string(stale.Body)) != "null" {
		t.Errorf("the other session still answers %s, want null", stale.Body)
	}
	if res := f.signIn(t, adminEmail, password); res.Status != http.StatusUnauthorized {
		t.Errorf("old password -> %d, want 401", res.Status)
	}
	if res := f.signIn(t, adminEmail, "another long password"); res.Status != http.StatusOK {
		t.Errorf("new password -> %d, want 200", res.Status)
	}
}

// TestPasswordSignUpOpen checks that CTXFLOW_SIGNUP=open does not open the plain sign-up.
func TestPasswordSignUpOpen(t *testing.T) {
	f := startInstance(t, map[string]string{"CTXFLOW_SIGNUP": "open", "CTXFLOW_INSTANCE_ADMINS": adminEmail})
	t.Run("still refuses a plain sign-up", func(t *testing.T) {
		route := f.post(t, "/api/auth/sign-up/email", map[string]any{"name": "Open", "email": "open@example.test", "password": password})
		if route.Status != http.StatusNotFound {
			t.Errorf("sign-up/email -> %d, want 404", route.Status)
		}
		stranger := f.setup(t, account{Name: "Open", Email: "open@example.test", Password: password})
		assertErrorCode(t, stranger, http.StatusForbidden, "NOT_INSTANCE_ADMIN")
	})
}

// TestPasswordRoutesOff checks a server with password sign-in off.
func TestPasswordRoutesOff(t *testing.T) {
	s := harness.StartServer(t, harness.WithEnv("CTXFLOW_AUTH_METHODS", "magic-link"), harness.WithEnv("CTXFLOW_INSTANCE_ADMINS", adminEmail))
	t.Run("answers 404 on every password endpoint and serves no sign-up", func(t *testing.T) {
		if providersOf(t, s).SetupOpen {
			t.Error("setupOpen is true")
		}
		for _, path := range []string{"/sign-in/email", "/change-password"} {
			if res := harness.API(t, s, harness.Anonymous, http.MethodPost, "/api/auth"+path, map[string]any{}); res.Status != http.StatusNotFound {
				t.Errorf("POST /api/auth%s -> %d, want 404", path, res.Status)
			}
		}
		assertAlwaysClosed(t, s)
		res := harness.API(t, s, harness.Anonymous, http.MethodPost, "/api/v1/auth/setup", account{Name: "Admin", Email: adminEmail, Password: password})
		assertErrorCode(t, res, http.StatusForbidden, "SIGNUP_CLOSED")
	})
}

// TestSetupWithoutInstanceAdmin checks an empty instance with no instance admin configured.
func TestSetupWithoutInstanceAdmin(t *testing.T) {
	f := startInstance(t, map[string]string{"CTXFLOW_INSTANCE_ADMINS": ""})
	t.Run("tells the page without naming anyone, and serves nobody", func(t *testing.T) {
		if got := providersOf(t, f.s); !got.SetupOpen || got.SetupAdminConfigured {
			t.Errorf("providers %+v, want setup open and no admin configured", got)
		}
		res := f.setup(t, account{Name: "Admin", Email: adminEmail, Password: password})
		assertErrorCode(t, res, http.StatusForbidden, "NOT_INSTANCE_ADMIN")
	})
}

// TestDefaultSignInMethods checks the sign-in methods of a server with CTXFLOW_AUTH_METHODS empty.
func TestDefaultSignInMethods(t *testing.T) {
	cases := []struct {
		name      string
		transport string
		want      authProviders
	}{
		{"are password and email links when mail is configured", "log", authProviders{Password: true, MagicLink: true, Mail: true}},
		{"are password alone when no mail is configured", "", authProviders{Password: true}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			s := harness.StartServer(t, harness.WithEnv("CTXFLOW_AUTH_METHODS", ""), harness.WithEnv("CTXFLOW_MAIL_TRANSPORT", c.transport))
			got := providersOf(t, s)
			if got.Password != c.want.Password || got.MagicLink != c.want.MagicLink || got.Mail != c.want.Mail {
				t.Errorf("providers %+v, want password %v, magicLink %v, mail %v", got, c.want.Password, c.want.MagicLink, c.want.Mail)
			}
		})
	}
}
