//go:build integration

package sso

import (
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

const (
	startPath    = "/api/v1/auth/sign-in/sso"
	callbackPath = "/api/auth/sso/callback"
	sessionPath  = "/api/v1/auth/session"

	// landingURL and failureURL are the callbackURL and errorCallbackURL of the attempts.
	landingURL = "/after-sso"
	failureURL = "/sso-error"
	loginURL   = "/login"

	ssoClientID = "it-client"
	// signClientPrefix is the 10.<n> block of the client addresses of the sign-ins: the sign-in routes are rate
	// limited per address.
	signClientPrefix = 30
)

// signEnv is a licensed server with sign-up closed, where people sign in with single sign-on.
type signEnv struct {
	*env
	social *harness.FakeSocial
}

func startSignIn(t *testing.T) *signEnv {
	t.Helper()
	e := startEnv(t)
	social := harness.NewFakeSocial(t)
	e.s = harness.StartServer(t, append(e.options, social.Options(),
		harness.WithEnvMap(map[string]string{
			"CTXFLOW_SSO_PRIVATE_IDP": "on", "CTXFLOW_SIGNUP": "closed", "CTXFLOW_TRUSTED_IP_HEADER": "x-test-client-ip",
		}))...)
	e.grant(t, "sso")
	return &signEnv{env: e, social: social}
}

// party is an organization with an enabled connection to its own provider and a verified domain.
type party struct {
	o      org
	idp    *harness.FakeOIDC
	domain string
}

func (e *signEnv) newParty(t *testing.T, defaultRole harness.Role) party {
	t.Helper()
	return e.partyOf(t, newOrg(t), defaultRole)
}

func (e *signEnv) partyOf(t *testing.T, o org, defaultRole harness.Role) party {
	t.Helper()
	p := party{o: o, idp: harness.NewFakeOIDC(t)}
	p.idp.Client(ssoClientID, clientSecret)
	e.save(t, p.o, body(p.idp.URL, map[string]any{"defaultRole": string(defaultRole)}))
	p.domain = e.verified(t, p.o, newDomain())
	return p
}

// verified adds name to o and verifies it.
func (e *signEnv) verified(t *testing.T, o org, name string) string {
	t.Helper()
	e.publish(t, e.added(t, o, name))
	e.verify(t, o, name).RequireStatus(t, http.StatusOK)
	return name
}

// email is a new address at the domain of the party.
func (p party) email() string { return "p-" + uuid.NewString() + "@" + p.domain }

// claims are the claims that name a person in the id_token.
func claims(email, sub string) map[string]any { return map[string]any{"email": email, "sub": sub} }

// as makes the provider of the party answer with this person.
func (p party) as(email, sub string) { p.idp.Login(harness.OIDCLogin{Claims: claims(email, sub)}) }

func startBody(email string) map[string]any {
	return map[string]any{"email": email, "callbackURL": landingURL, "errorCallbackURL": failureURL}
}

// attempt is a sign-in that a browser of its own started.
type attempt struct {
	b *harness.Browser
	// started is the answer of the start, and authorize the address of the provider it gave.
	started   harness.Resp
	authorize *url.URL
}

func (e *signEnv) startWith(t *testing.T, b *harness.Browser, email string) harness.Resp {
	t.Helper()
	return b.Post(t, e.s, startPath, startBody(email))
}

func (e *signEnv) browser(t *testing.T) *harness.Browser {
	t.Helper()
	return harness.NewBrowser(t, harness.FromNewClient(signClientPrefix))
}

// start starts the sign-in of email and checks the answer of the contract.
func (e *signEnv) start(t *testing.T, email string) attempt {
	t.Helper()
	a := attempt{b: e.browser(t)}
	a.started = e.startWith(t, a.b, email)
	got := harness.OK[struct{ URL string }](t, a.started)
	var err error
	if a.authorize, err = url.Parse(got.URL); err != nil {
		t.Fatalf("authorization URL %q: %v", got.URL, err)
	}
	if len(a.started.Header.Values("Set-Cookie")) == 0 {
		t.Error("the start sets no state cookie")
	}
	return a
}

// consent takes the browser to the provider and returns the address the provider sends it back to.
func (e *signEnv) consent(t *testing.T, a attempt) *url.URL {
	t.Helper()
	r := a.b.Get(t, a.authorize.String())
	if r.Status != http.StatusFound {
		t.Fatalf("the provider answered %d: %s", r.Status, r.Body)
	}
	back, err := url.Parse(r.Header.Get("Location"))
	if err != nil {
		t.Fatalf("callback address: %v", err)
	}
	harness.Equal(t, "callback", back.Scheme+"://"+back.Host+back.Path, e.s.BaseURL+callbackPath)
	return back
}

// signIn runs the whole flow and returns the attempt and the answer of the callback.
func (e *signEnv) signIn(t *testing.T, email string) (attempt, harness.Resp) {
	t.Helper()
	a := e.start(t, email)
	return a, a.b.Get(t, e.consent(t, a).String())
}

// location is the address the answer redirects to, with the origin of the server removed.
func (e *signEnv) location(t *testing.T, r harness.Resp) *url.URL {
	t.Helper()
	if r.Status < 300 || r.Status > 399 {
		t.Fatalf("status %d, want a redirect: %s", r.Status, r.Body)
	}
	u, err := url.Parse(strings.TrimPrefix(r.Header.Get("Location"), e.s.BaseURL))
	if err != nil || u.IsAbs() || u.Host != "" {
		t.Fatalf("redirect to %q, want a page of the app", r.Header.Get("Location"))
	}
	return u
}

// sessionOf is the session of the browser, nil when it has none.
func (e *signEnv) sessionOf(t *testing.T, b *harness.Browser) *harness.SessionBody {
	t.Helper()
	r := b.Get(t, e.s.BaseURL+sessionPath).RequireStatus(t, http.StatusOK)
	return harness.Decode[*harness.SessionBody](t, r)
}

type accountRow struct {
	UserID    string `db:"user_id"`
	Provider  string `db:"provider_id"`
	AccountID string `db:"account_id"`
}

func ssoAccounts(t *testing.T, userID string) []accountRow {
	t.Helper()
	return harness.Rows[accountRow](t, `select user_id, provider_id, account_id from account
		where user_id = $1 and provider_id like 'sso:%' order by provider_id, account_id`, userID)
}

func usersWith(t *testing.T, email string) []string {
	t.Helper()
	return harness.Rows[string](t, `select id from "user" where lower(email) = lower($1)`, email)
}

// rolesOf are the roles of the memberships of a user in an organization, one per row.
func rolesOf(t *testing.T, o org, userID string) []string {
	t.Helper()
	return harness.Rows[string](t, `select role from member where organization_id = $1 and user_id = $2`, o.id, userID)
}

// assertSignedIn checks the answer of a callback that succeeded, the session of the browser, the rows it persists and
// the read back; it returns the id of the user.
func (e *signEnv) assertSignedIn(t *testing.T, a attempt, r harness.Resp, p party, email, sub string, role harness.Role) string {
	t.Helper()
	harness.Equal(t, "rejections of the token endpoint", p.idp.Rejections(), []string(nil))
	harness.Equal(t, "redirect", e.location(t, r).String(), landingURL)

	session := e.sessionOf(t, a.b)
	if session == nil {
		t.Fatal("no session after the callback")
	}
	harness.Equal(t, "session email", session.User.Email, email)
	harness.Equal(t, "session email verified", session.User.EmailVerified, true)
	if session.Session.ActiveOrganizationID == nil || *session.Session.ActiveOrganizationID != p.o.id {
		t.Errorf("active organization of the session: %v, want %s", session.Session.ActiveOrganizationID, p.o.id)
	}

	users := usersWith(t, email)
	if len(users) != 1 {
		t.Fatalf("users with %s: %v, want one", email, users)
	}
	userID := users[0]
	harness.Equal(t, "email_verified", harness.One[bool](t, `select email_verified from "user" where id = $1`, userID), true)
	harness.Equal(t, "memberships", rolesOf(t, p.o, userID), []string{string(role)})

	var identities []accountRow
	for _, row := range ssoAccounts(t, userID) {
		if row.AccountID == sub && connectionHolds(t, p.o, strings.TrimPrefix(row.Provider, "sso:")) {
			identities = append(identities, row)
		}
	}
	if len(identities) != 1 {
		t.Errorf("accounts of %s: %+v, want one sso:<connection id> of this organization with account id %s", email, ssoAccounts(t, userID), sub)
	}

	listed := a.b.Get(t, e.s.BaseURL+"/api/v1/auth/organization/list-members").RequireStatus(t, http.StatusOK)
	var seen []string
	for _, m := range harness.Decode[struct {
		Members []struct{ UserID, Role string } `json:"members"`
	}](t, listed).Members {
		if m.UserID == userID {
			seen = append(seen, m.Role)
		}
	}
	harness.Equal(t, "read back of the membership", seen, []string{string(role)})
	return userID
}

// connectionHolds reports whether id is an identifier stored in the connection row of o. The spec names the provider
// of an identity sso:<connection id> and leaves the column of the id to the implementation.
func connectionHolds(t *testing.T, o org, id string) bool {
	t.Helper()
	return id != "" && harness.One[bool](t, `select exists(select 1 from sso_connection c, jsonb_each_text(to_jsonb(c)) f
		where c.tenant_id = $1 and f.value = $2)`, o.id, id)
}

// footprint is what a sign-in can create anywhere in the database.
type footprint struct {
	Users    int `db:"users"`
	Accounts int `db:"accounts"`
	Sessions int `db:"sessions"`
	Members  int `db:"members"`
}

// frozen takes the state that a refused sign-in must leave, and returns the check.
func frozen(t *testing.T, orgs ...org) (unchanged func()) {
	t.Helper()
	read := func() footprint {
		return harness.One[footprint](t, `select (select count(*)::int from "user") as users,
			(select count(*)::int from account) as accounts, (select count(*)::int from session) as sessions,
			(select count(*)::int from member) as members`)
	}
	before := read()
	snapshots := make([]harness.TenantSnapshot, len(orgs))
	for i, o := range orgs {
		snapshots[i] = harness.SnapshotTenant(t, o.id)
	}
	return func() {
		t.Helper()
		harness.Equal(t, "rows of users, accounts, sessions and members", read(), before)
		for i, o := range orgs {
			harness.AssertUnchanged(t, o.id, snapshots[i])
		}
	}
}

// Errors of the callback.
const (
	ssoFailed      = "sso_failed"
	ssoNotCovered  = "sso_email_not_covered"
	ssoUnavailable = "sso_not_available"
)

// assertRefused checks a refused callback: where it redirects, the error, and that the browser has no session. pages
// are the paths it may go to; none means errorCallbackURL.
func (e *signEnv) assertRefused(t *testing.T, b *harness.Browser, r harness.Resp, code string, pages ...string) {
	t.Helper()
	if len(pages) == 0 {
		pages = []string{failureURL}
	}
	got := e.location(t, r)
	if !slices.Contains(pages, got.Path) {
		t.Errorf("redirect to %s, want one of %v", got, pages)
	}
	harness.Equal(t, "error", got.Query().Get("error"), code)
	if s := e.sessionOf(t, b); s != nil {
		t.Errorf("a refused sign-in left a session of %s", s.User.Email)
	}
}
