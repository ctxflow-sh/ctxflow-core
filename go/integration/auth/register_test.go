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
	magicLinkRoute  = "/api/v1/auth/sign-in/magic-link"
	signUpRoute     = "/api/v1/auth/sign-up"
	signInSubject   = "Your ctxflow sign-in link"
	noAccountMail   = "No ctxflow account for this email"
	existingAccount = "You already have a ctxflow account"
	// registerClientPrefix is the 10.<n> block of the client addresses of the requests of this file; registerFixedClient
	// is the one address the rate limit case shares.
	registerClientPrefix = 14
	registerFixedClient  = "10.15.0.1"
)

// registerProviders is the part of GET /api/v1/auth-providers that tells whether people can create an account.
type registerProviders struct {
	SignupOpen     bool `json:"signupOpen"`
	PasswordSignup bool `json:"passwordSignup"`
}

// registerProvidersOf reads auth-providers and checks the body against the contract.
func registerProvidersOf(t *testing.T, s *harness.Server) registerProviders {
	t.Helper()
	res := harness.API(t, s, harness.Anonymous, http.MethodGet, "/api/v1/auth-providers", nil)
	if res.Status != http.StatusOK {
		t.Fatalf("auth-providers -> %d: %s", res.Status, res.Body)
	}
	res.ValidateContract(t)
	return harness.Decode[registerProviders](t, res)
}

// startRegisterServer starts a server on the shared database with the given sign-in methods and CTXFLOW_SIGNUP value
// ("" leaves the default, closed), with the log mail transport or none. It trusts the x-test-client-ip header, so that
// the per-address limits do not couple the cases.
func startRegisterServer(t *testing.T, methods, signup string, mail bool) *harness.Server {
	t.Helper()
	opts := []harness.ServerOption{
		harness.WithEnv("CTXFLOW_AUTH_METHODS", methods),
		harness.WithEnv("CTXFLOW_TRUSTED_IP_HEADER", "x-test-client-ip"),
	}
	if signup != "" {
		opts = append(opts, harness.WithEnv("CTXFLOW_SIGNUP", signup))
	}
	if !mail {
		opts = append(opts, harness.WithoutEnv("CTXFLOW_MAIL_TRANSPORT", "CTXFLOW_SMTP_URL"))
	}
	return harness.StartServer(t, opts...)
}

// userCount counts the users with an email on the shared database.
func userCount(t *testing.T, email string) int {
	t.Helper()
	return len(harness.Rows[string](t, `select id from "user" where email = $1`, email))
}

// TestRegisterProviders checks signupOpen and passwordSignup of auth-providers (AC1).
func TestRegisterProviders(t *testing.T) {
	cases := []struct {
		name    string
		methods string
		signup  string
		mail    bool
		want    registerProviders
	}{
		{"closed sign-up with password and mail", "password", "", true, registerProviders{SignupOpen: false, PasswordSignup: false}},
		{"open sign-up with password and mail", "password", "open", true, registerProviders{SignupOpen: true, PasswordSignup: true}},
		{"open sign-up with password and no mail", "password", "open", false, registerProviders{SignupOpen: true, PasswordSignup: false}},
		{"open sign-up with mail and no password", "magic-link", "open", true, registerProviders{SignupOpen: true, PasswordSignup: false}},
	}
	for _, c := range cases {
		t.Run("AC1 "+c.name, func(t *testing.T) {
			s := startRegisterServer(t, c.methods, c.signup, c.mail)
			if got := registerProvidersOf(t, s); got != c.want {
				t.Errorf("auth-providers %+v, want %+v", got, c.want)
			}
		})
	}
}

// intentSuite is a server with sign-up closed and one with it open, on the shared database.
type intentSuite struct {
	closed, open *harness.Server
}

// TestMagicLinkIntent checks the intent of the magic link request on a server with sign-up closed and on one with it
// open (AC2).
func TestMagicLinkIntent(t *testing.T) {
	f := &intentSuite{
		closed: startRegisterServer(t, "password,magic-link", "", true),
		open:   startRegisterServer(t, "password,magic-link", "open", true),
	}
	// A user in the database, so that "the first user" never opens the sign-up of the closed server.
	harness.SeedMember(t, harness.SeedTenant(t, "register-intent"), harness.MemberOpts{})
	t.Run("AC2 signin with an unknown email creates nothing, mails the no-account link and answers like a known email", f.signinUnknown)
	t.Run("AC2 signin with an email that has an account mails the sign-in link and the link signs in", f.signinKnown)
	t.Run("AC2 signup with an unknown email on a closed instance mails the link and the link redirects with signup_closed", f.signupClosed)
	t.Run("AC2 signup with an unknown email on an open instance creates the account with the given name when the link is opened", f.signupOpen)
	t.Run("AC2 signup with an email that has an account mails the normal sign-in link and the link signs in", f.signupKnown)
	t.Run("AC2 a signin link whose account was deleted redirects with no_account and creates nothing", f.deletedAccount)
}

func (f *intentSuite) signinUnknown(t *testing.T) {
	// The answer for an email with an account is the reference: an unknown email must not differ.
	knownEmail := "ref-" + uuid.NewString() + "@example.test"
	harness.SeedMember(t, harness.SeedTenant(t, "register-ref"), harness.MemberOpts{Email: knownEmail})
	known := askMagicLink(t, f.closed, map[string]any{"email": knownEmail, "intent": "signin"})
	assertStatusOK(t, known)
	for name, body := range map[string]func(email string) map[string]any{
		"intent signin":  func(email string) map[string]any { return map[string]any{"email": email, "intent": "signin"} },
		"default intent": func(email string) map[string]any { return map[string]any{"email": email} },
	} {
		email := "nobody-" + uuid.NewString() + "@example.test"
		res := askMagicLink(t, f.closed, body(email))
		if res.Status != known.Status || string(res.Body) != string(known.Body) {
			t.Errorf("%s: %d %s, want the answer of a known email: %d %s", name, res.Status, res.Body, known.Status, known.Body)
		}
		// The mail comes after the answer: wait for it before checking what was not sent or stored.
		link := f.closed.LoggedLink(t, email, noAccountMail)
		assertRegisterLink(t, f.closed, link, email)
		if got := f.closed.LoggedMailCount(email, signInSubject); got != 0 {
			t.Errorf("%s: %d sign-in mails to an unknown email, want none", name, got)
		}
		if got := userCount(t, email); got != 0 {
			t.Errorf("%s: %d users created, want 0", name, got)
		}
		if got := magicLinkRows(t, email); got != 0 {
			t.Errorf("%s: %d sign-in tokens stored for an unknown email, want 0", name, got)
		}
	}
}

func (f *intentSuite) signinKnown(t *testing.T) {
	email := "known-" + uuid.NewString() + "@example.test"
	member := harness.SeedMember(t, harness.SeedTenant(t, "register-known"), harness.MemberOpts{Email: email})
	assertStatusOK(t, askMagicLink(t, f.closed, map[string]any{"email": email, "intent": "signin"}))
	link := f.closed.LoggedLink(t, email, signInSubject)
	if got := f.closed.LoggedMailCount(email, noAccountMail); got != 0 {
		t.Errorf("%d no-account mails to an existing account, want none", got)
	}
	cookie := openLink(t, link, "")
	if got := harness.Decode[harness.SessionBody](t, sessionOf(t, f.closed, cookie)).User.Email; got != member.Email {
		t.Errorf("the link signed in %q, want %s", got, member.Email)
	}
}

func (f *intentSuite) signupClosed(t *testing.T) {
	email := "stranger-" + uuid.NewString() + "@example.test"
	assertStatusOK(t, askMagicLink(t, f.closed, map[string]any{"email": email, "intent": "signup", "name": "Stranger"}))
	link := f.closed.LoggedLink(t, email, signInSubject)
	if got := f.closed.LoggedMailCount(email, noAccountMail); got != 0 {
		t.Errorf("%d no-account mails for a signup request, want none", got)
	}
	res := harness.GetNoFollow(t, link, nil)
	if loc := res.Header.Get("Location"); !strings.Contains(loc, "error=signup_closed") {
		t.Errorf("location %q, want error=signup_closed", loc)
	}
	if got := userCount(t, email); got != 0 {
		t.Errorf("%d users created on a closed instance, want 0", got)
	}
}

func (f *intentSuite) signupOpen(t *testing.T) {
	email := "newcomer-" + uuid.NewString() + "@example.test"
	assertStatusOK(t, askMagicLink(t, f.open, map[string]any{"email": email, "intent": "signup", "name": "New Comer"}))
	link := f.open.LoggedLink(t, email, signInSubject)
	if got := userCount(t, email); got != 0 {
		t.Errorf("%d users before the link is opened, want 0", got)
	}
	cookie := openLink(t, link, "")
	if got := userCount(t, email); got != 1 {
		t.Fatalf("%d users after the link, want 1", got)
	}
	if got := harness.One[string](t, `select name from "user" where email = $1`, email); got != "New Comer" {
		t.Errorf("user name %q, want New Comer", got)
	}
	if got := harness.Decode[harness.SessionBody](t, sessionOf(t, f.open, cookie)).User.Email; got != email {
		t.Errorf("session user %q, want %s", got, email)
	}
}

func (f *intentSuite) signupKnown(t *testing.T) {
	email := "again-" + uuid.NewString() + "@example.test"
	harness.SeedMember(t, harness.SeedTenant(t, "register-again"), harness.MemberOpts{Email: email})
	assertStatusOK(t, askMagicLink(t, f.closed, map[string]any{"email": email, "intent": "signup"}))
	cookie := openLink(t, f.closed.LoggedLink(t, email, signInSubject), "")
	if got := harness.Decode[harness.SessionBody](t, sessionOf(t, f.closed, cookie)).User.Email; got != email {
		t.Errorf("session user %q, want %s", got, email)
	}
	if got := userCount(t, email); got != 1 {
		t.Errorf("%d users, want 1 (no second account)", got)
	}
}

func (f *intentSuite) deletedAccount(t *testing.T) {
	email := "gone-" + uuid.NewString() + "@example.test"
	// SQL: a bare user row, so that deleting it leaves nothing else behind (the API deletes accounts by mail link).
	harness.Exec(t, `insert into "user" (id, name, email, email_verified) values ($1, 'gone', $2, true)`, "usr-"+uuid.NewString(), email)
	assertStatusOK(t, askMagicLink(t, f.open, map[string]any{"email": email, "intent": "signin"}))
	link := f.open.LoggedLink(t, email, signInSubject)
	harness.Exec(t, `delete from "user" where email = $1`, email)
	res := harness.GetNoFollow(t, link, nil)
	if loc := res.Header.Get("Location"); !strings.Contains(loc, "error=no_account") {
		t.Errorf("location %q, want error=no_account", loc)
	}
	if got := userCount(t, email); got != 0 {
		t.Errorf("%d users after opening the link of a deleted account, want 0 even with sign-up open", got)
	}
}

// askMagicLink requests a magic link from an address nobody used before.
func askMagicLink(t *testing.T, s *harness.Server, body map[string]any) harness.Resp {
	t.Helper()
	return harness.APIWithHeaders(t, s, harness.Anonymous, harness.FromNewClient(registerClientPrefix), http.MethodPost, magicLinkRoute, body)
}

// magicLinkRows counts the sign-in tokens stored for an email (their JSON value names the email).
func magicLinkRows(t *testing.T, email string) int {
	t.Helper()
	return len(harness.Rows[string](t, `select identifier from verification where identifier like 'magic-link:%' and value like $1`, "%"+email+"%"))
}

// openLink opens a mailed link as a browser would, requires a redirect with no error, and returns the session cookie it
// set. wantLocationSuffix, when not empty, is the end the Location must have.
func openLink(t *testing.T, link, wantLocationSuffix string) string {
	t.Helper()
	res := harness.GetNoFollow(t, link, nil)
	loc := res.Header.Get("Location")
	if res.Status < 300 || res.Status >= 400 || strings.Contains(loc, "error=") {
		t.Fatalf("link -> %d, location %q, want a redirect with no error", res.Status, loc)
	}
	if wantLocationSuffix != "" && !strings.HasSuffix(loc, wantLocationSuffix) {
		t.Errorf("location %q, want it to end with %s", loc, wantLocationSuffix)
	}
	cookie := res.SessionCookie()
	if cookie == "" {
		t.Fatal("the link set no session cookie")
	}
	return cookie
}

// assertRegisterLink checks that link points to <base>/register with the email as its email query parameter.
func assertRegisterLink(t *testing.T, s *harness.Server, link, email string) {
	t.Helper()
	parsed, err := url.Parse(link)
	if err != nil {
		t.Fatal(err)
	}
	if got := parsed.Scheme + "://" + parsed.Host + parsed.Path; got != s.BaseURL+"/register" {
		t.Errorf("link %q, want %s/register?email=<email>", link, s.BaseURL)
	}
	if got := parsed.Query().Get("email"); got != email {
		t.Errorf("link email %q, want %q", got, email)
	}
	if !strings.Contains(link, "email="+url.QueryEscape(email)) {
		t.Errorf("link %q does not carry the url-encoded email %s", link, url.QueryEscape(email))
	}
}

// registerSuite is an empty instance with password sign-in, sign-up open and a mail transport, its first admin created
// and an organization the admin invites to.
type registerSuite struct {
	*resetSuite
}

func newRegisterSuite(t *testing.T) *registerSuite {
	t.Helper()
	empty := harness.NewEmptyInstance(t)
	inst := &instance{
		s: harness.StartServer(t,
			harness.WithDatabaseURL(empty.AppURL),
			harness.WithEnv("CTXFLOW_AUTH_METHODS", "password"),
			harness.WithEnv("CTXFLOW_SIGNUP", "open"),
			harness.WithEnv("CTXFLOW_TRUSTED_IP_HEADER", "x-test-client-ip"),
			harness.WithEnv("CTXFLOW_INSTANCE_ADMINS", adminEmail)),
		db: empty.Pool(t),
	}
	f := &resetSuite{instance: inst}
	created := f.setup(t, account{Name: "Admin", Email: adminEmail, Password: password})
	if created.Status != http.StatusOK {
		t.Fatalf("setup -> %d: %s", created.Status, created.Body)
	}
	f.adminCookie = created.SessionCookie()
	f.adminID = harness.OneOn[string](t, f.db, `select id from "user" where email = $1`, adminEmail)
	f.org = "org-" + uuid.NewString()
	harness.ExecOn(t, f.db, `insert into organization (id, name, slug, created_at) values ($1, 'register', $1, now())`, f.org)
	return &registerSuite{resetSuite: f}
}

func (f *registerSuite) signUp(t *testing.T, headers map[string]string, body map[string]any) harness.Resp {
	t.Helper()
	if headers == nil {
		headers = harness.FromNewClient(registerClientPrefix)
	}
	return harness.APIWithHeaders(t, f.s, harness.Anonymous, headers, http.MethodPost, signUpRoute, body)
}

func (f *registerSuite) userRows(t *testing.T, email string) int {
	t.Helper()
	return len(harness.RowsOn[string](t, f.db, `select id from "user" where email = $1`, email))
}

// TestPasswordSignUp checks the password sign-up operation on a server with password sign-in, sign-up open and mail
// (AC4).
func TestPasswordSignUp(t *testing.T) {
	f := newRegisterSuite(t)
	t.Run("AC4 creates an unverified account with a verification mail, no session, and after verifying the user accepts an invitation", f.newAccount)
	t.Run("AC4 answers an existing email like a new one, changes nothing and mails the already-have-an-account link", f.existingAccount)
	t.Run("AC4 refuses an invalid body with 400 and changes nothing", f.invalidBody)
	t.Run("AC4 limits the sign-ups to 3 per 10 s per client address", f.rateLimit)
	t.Run("AC4 AC5 keeps /api/auth/sign-up/email closed", func(t *testing.T) {
		res := f.post(t, "/api/auth/sign-up/email", map[string]any{"name": "Raw", "email": "raw@example.test", "password": password})
		if res.Status != http.StatusNotFound {
			t.Errorf("sign-up/email -> %d, want 404", res.Status)
		}
	})
}

func (f *registerSuite) newAccount(t *testing.T) {
	email := "signup-" + uuid.NewString() + "@example.test"
	invitationID := harness.SeedInvitationOn(t, f.db, f.org, harness.InvitationOpts{Email: email, InviterID: f.adminID})
	before := f.verificationIDs(t)

	res := f.signUp(t, nil, map[string]any{"name": "Sign Up", "email": email, "password": password})
	assertStatusOK(t, res)
	if cookie := res.SessionCookie(); cookie != "" {
		t.Errorf("the sign-up set a session cookie %q, want none", cookie)
	}
	// Side effects: the user is unverified, has the name, one 24 h token that is stored hashed.
	type userRow struct {
		Name     string `db:"name"`
		Verified bool   `db:"email_verified"`
	}
	user := harness.OneOn[userRow](t, f.db, `select name, email_verified from "user" where email = $1`, email)
	if user.Name != "Sign Up" || user.Verified {
		t.Errorf("user %+v, want name %q and unverified", user, "Sign Up")
	}
	link := f.s.LoggedLinks(t, email, confirmSubject, 1)[0]
	if !strings.HasPrefix(link, f.s.BaseURL+"/api/auth/verify-email?token=") {
		t.Errorf("link %q, want %s/api/auth/verify-email?token=<token>", link, f.s.BaseURL)
	}
	f.assertTokenNotStored(t, tokenOf(t, link))
	rows := f.rowsSince(t, before)
	if len(rows) != 1 {
		t.Fatalf("%d new verification rows, want 1", len(rows))
	}
	assertExpiresIn(t, rows[0], 23*time.Hour, 25*time.Hour)

	// The user signs in with the password, unverified, and cannot accept the invitation yet.
	signedIn := f.signIn(t, email, password)
	if signedIn.Status != http.StatusOK {
		t.Fatalf("sign-in with the new password -> %d: %s", signedIn.Status, signedIn.Body)
	}
	cookie := signedIn.SessionCookie()
	if session := harness.Decode[harness.SessionBody](t, sessionOf(t, f.s, cookie)); session.User.EmailVerified {
		t.Errorf("session user %+v, want unverified", session.User)
	}
	member := joined{email: email, invitationID: invitationID, cookie: cookie}
	assertRuleCode(t, f.acceptStatus(t, member), http.StatusForbidden, "EMAIL_VERIFICATION_REQUIRED_BEFORE_ACCEPTING_OR_REJECTING_INVITATION")

	// The link verifies once; then the invitation can be accepted.
	verified := harness.GetNoFollow(t, link, nil)
	if loc := verified.Header.Get("Location"); verified.Status < 300 || verified.Status >= 400 || !strings.HasSuffix(loc, "/?emailVerified=1") {
		t.Fatalf("verify -> %d, location %q, want a redirect to /?emailVerified=1", verified.Status, loc)
	}
	if !f.verified(t, email) {
		t.Error("user.email_verified is false after the link, want true")
	}
	replay := harness.GetNoFollow(t, link, nil)
	if loc := replay.Header.Get("Location"); !strings.HasSuffix(loc, "/login?error=INVALID_TOKEN") {
		t.Errorf("replay location %q, want .../login?error=INVALID_TOKEN", loc)
	}
	if res := f.acceptStatus(t, member); res.Status != http.StatusOK {
		t.Fatalf("accept after verifying -> %d: %s", res.Status, res.Body)
	}
	if got := harness.OneOn[string](t, f.db, `select status from invitation where id = $1`, invitationID); got != "accepted" {
		t.Errorf("invitation status %s, want accepted", got)
	}
}

func (f *registerSuite) existingAccount(t *testing.T) {
	// The first admin has an account and a password; a new email is the reference answer.
	freshEmail := "fresh-" + uuid.NewString() + "@example.test"
	fresh := f.signUp(t, nil, map[string]any{"name": "Fresh", "email": freshEmail, "password": password})
	assertStatusOK(t, fresh)
	// The mail and its token may come after the answer: wait for the mail, then snapshot.
	f.s.LoggedLinks(t, freshEmail, confirmSubject, 1)
	before := f.verificationIDs(t)
	nameBefore := harness.OneOn[string](t, f.db, `select name from "user" where email = $1`, adminEmail)
	const other = "a different long passphrase"

	res := f.signUp(t, nil, map[string]any{"name": "Impostor", "email": adminEmail, "password": other})
	if res.Status != fresh.Status || string(res.Body) != string(fresh.Body) {
		t.Errorf("existing email: %d %s, want the answer of a new email: %d %s", res.Status, res.Body, fresh.Status, fresh.Body)
	}
	if cookie := res.SessionCookie(); cookie != "" {
		t.Errorf("the sign-up of an existing email set a session cookie %q, want none", cookie)
	}
	link := f.s.LoggedLinks(t, adminEmail, existingAccount, 1)[0]
	if link != f.s.BaseURL+"/login" {
		t.Errorf("link %q, want %s/login", link, f.s.BaseURL)
	}
	// Nothing changed: no token, no mail to confirm, the name and the password are the old ones.
	if got := f.rowsSince(t, before); len(got) != 0 {
		t.Errorf("%d new verification rows, want 0", len(got))
	}
	if got := f.s.LoggedMailCount(adminEmail, confirmSubject); got != 0 {
		t.Errorf("%d confirmation mails to the existing account, want none", got)
	}
	if got := harness.OneOn[string](t, f.db, `select name from "user" where email = $1`, adminEmail); got != nameBefore {
		t.Errorf("name %q after the sign-up, want %q", got, nameBefore)
	}
	if got := f.userRows(t, adminEmail); got != 1 {
		t.Errorf("%d users with the admin email, want 1", got)
	}
	if res := f.signIn(t, adminEmail, password); res.Status != http.StatusOK {
		t.Errorf("old password -> %d, want 200", res.Status)
	}
	if res := f.signIn(t, adminEmail, other); res.Status != http.StatusUnauthorized {
		t.Errorf("password of the refused sign-up -> %d, want 401", res.Status)
	}
}

func (f *registerSuite) invalidBody(t *testing.T) {
	email := "invalid-" + uuid.NewString() + "@example.test"
	cases := []struct {
		name string
		body map[string]any
		code string
	}{
		{"invalid email", map[string]any{"name": "N", "email": "not-an-email", "password": password}, "VALIDATION_ERROR"},
		{"password of 11 characters", map[string]any{"name": "N", "email": email, "password": strings.Repeat("x", 11)}, "PASSWORD_TOO_SHORT"},
		{"password of 129 characters", map[string]any{"name": "N", "email": email, "password": strings.Repeat("x", 129)}, "PASSWORD_TOO_LONG"},
		{"missing name", map[string]any{"email": email, "password": password}, "VALIDATION_ERROR"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			users := harness.RowsOn[string](t, f.db, `select id from "user" order by id`)
			tokens := f.verificationIDs(t)
			assertRuleCode(t, f.signUp(t, nil, c.body), http.StatusBadRequest, c.code)
			if got := harness.RowsOn[string](t, f.db, `select id from "user" order by id`); len(got) != len(users) {
				t.Errorf("%d users after the refusal, want %d", len(got), len(users))
			}
			if got := f.rowsSince(t, tokens); len(got) != 0 {
				t.Errorf("%d new verification rows after the refusal, want 0", len(got))
			}
		})
	}
	if got := f.s.LoggedMailCount(email, confirmSubject); got != 0 {
		t.Errorf("%d confirmation mails after the refusals, want none", got)
	}
	// 128 characters are accepted.
	long := f.signUp(t, nil, map[string]any{"name": "Long", "email": email, "password": strings.Repeat("y", 128)})
	assertStatusOK(t, long)
}

func (f *registerSuite) rateLimit(t *testing.T) {
	ip := map[string]string{"x-test-client-ip": registerFixedClient}
	ask := func() harness.Resp {
		return f.signUp(t, ip, map[string]any{"name": "Rate", "email": "rate-" + uuid.NewString() + "@example.test", "password": password})
	}
	for i := 1; i <= 3; i++ {
		if res := ask(); res.Status != http.StatusOK {
			t.Fatalf("sign-up %d -> %d: %s", i, res.Status, res.Body)
		}
	}
	limited := ask()
	if limited.Status != http.StatusTooManyRequests {
		t.Fatalf("the 4th sign-up -> %d, want 429", limited.Status)
	}
	if retry, err := strconv.Atoi(limited.Header.Get("Retry-After")); err != nil || retry <= 0 || retry > 10 {
		t.Errorf("Retry-After %q, want 1 to 10", limited.Header.Get("Retry-After"))
	}
}

// TestPasswordSignUpUnavailable checks the servers where the password sign-up is not offered: it answers 404 and
// creates no account and sends no mail (AC4).
func TestPasswordSignUpUnavailable(t *testing.T) {
	cases := []struct {
		name    string
		methods string
		signup  string
		mail    bool
	}{
		{"sign-up closed", "password", "", true},
		{"no mail transport", "password", "open", false},
		{"password sign-in off", "magic-link", "open", true},
	}
	for _, c := range cases {
		t.Run("AC4 "+c.name, func(t *testing.T) {
			s := startRegisterServer(t, c.methods, c.signup, c.mail)
			email := "unavailable-" + uuid.NewString() + "@example.test"
			res := harness.APIWithHeaders(t, s, harness.Anonymous, harness.FromNewClient(registerClientPrefix), http.MethodPost, signUpRoute,
				map[string]any{"name": "Nope", "email": email, "password": password})
			if res.Status != http.StatusNotFound {
				t.Errorf("sign-up -> %d, want 404: %s", res.Status, res.Body)
			}
			if got := userCount(t, email); got != 0 {
				t.Errorf("%d users created, want 0", got)
			}
			if got := s.LoggedMailCount(email, confirmSubject); got != 0 {
				t.Errorf("%d confirmation mails, want none", got)
			}
		})
	}
}
