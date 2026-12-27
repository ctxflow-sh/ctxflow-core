//go:build integration

package auth

import (
	"net/http"
	"strings"
	"testing"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"

	"github.com/google/uuid"
)

const (
	orgCreateRoute     = "/api/v1/auth/organization/create"
	personalKeysRoute  = "/api/v1/account/personal-tokens"
	connectedApps      = "/api/v1/account/oauth-consents"
	confirmEmailNotice = "Confirm your email first."
	// accessClientPrefix is the 10.<n> block of the client addresses of the social sign-ins of this file.
	accessClientPrefix = 16
)

// accessSuite is an instance with password, magic link and social sign-in, and a mail transport.
type accessSuite struct {
	*resetSuite
	social *harness.FakeSocial
}

func newAccessSuite(t *testing.T) *accessSuite {
	t.Helper()
	social := harness.NewFakeSocial(t)
	return &accessSuite{resetSuite: newResetSuite(t, "password,magic-link", true, social.Options()), social: social}
}

// holder is an account with every kind of access.
type holder struct {
	joined
	userID string
	token  string
	grant  harness.OAuthGrant
}

func (f *accessSuite) userID(t *testing.T, email string) string {
	t.Helper()
	return harness.OneOn[string](t, f.db, `select id from "user" where email = $1`, email)
}

func (f *accessSuite) setVerified(t *testing.T, email string, verified bool) {
	t.Helper()
	harness.ExecOn(t, f.db, `update "user" set email_verified = $2 where email = $1`, email, verified)
}

// newHolder creates a password account in the organization with a session, a linked provider, a personal token and a
// connected OAuth app, and checks that they all work. The account is left verified.
func (f *accessSuite) newHolder(t *testing.T) holder {
	t.Helper()
	h := holder{joined: f.joinUser(t)}
	h.userID = f.userID(t, h.email)
	// SQL: an account that already holds access, built while it counts as verified.
	f.setVerified(t, h.email, true)
	if res := f.acceptStatus(t, h.joined); res.Status != http.StatusOK {
		t.Fatalf("accept -> %d: %s", res.Status, res.Body)
	}
	harness.ExecOn(t, f.db, `insert into account (id, account_id, provider_id, user_id, updated_at)
		values ($1, $1, 'github', $2, now())`, "acc-"+uuid.NewString(), h.userID)
	created := harness.API(t, f.s, harness.Credential{Cookie: h.cookie}, http.MethodPost, personalKeysRoute,
		map[string]any{"name": "held", "expiresInDays": 7})
	h.token = harness.OK[struct{ Secret string }](t, created).Secret
	h.grant = harness.ConnectOAuthClient(t, f.s, h.cookie, "mcp offline_access")
	if h.grant.RefreshToken == "" {
		t.Fatal("the OAuth grant has no refresh token")
	}
	return h
}

func (f *accessSuite) providerCount(t *testing.T, userID, provider string) int {
	t.Helper()
	return harness.OneOn[int](t, f.db, `select count(*)::int from account where user_id = $1 and provider_id = $2`, userID, provider)
}

func (f *accessSuite) consentCount(t *testing.T, cookie string) int {
	t.Helper()
	res := harness.Get(t, f.s, harness.Credential{Cookie: cookie}, connectedApps)
	return len(harness.OK[[]struct{ ID string }](t, res))
}

// assertKeepsAccess checks that every access of the holder works. It uses the refresh token, and keeps the new one.
func (f *accessSuite) assertKeepsAccess(t *testing.T, h *holder) {
	t.Helper()
	if got := strings.TrimSpace(string(sessionOf(t, f.s, h.cookie).Body)); got == "null" {
		t.Error("the session ended")
	}
	if res := f.signIn(t, h.email, password); res.Status != http.StatusOK {
		t.Errorf("password -> %d, want 200", res.Status)
	}
	if res := harness.Get(t, f.s, harness.Credential{Bearer: h.token}, harness.ProjectsPath); res.Status != http.StatusOK {
		t.Errorf("personal token -> %d, want 200: %s", res.Status, res.Body)
	}
	if res := harness.MCP(t, f.s, h.grant.AccessToken, "tools/list", map[string]any{}); res.Status != http.StatusOK {
		t.Errorf("OAuth access token -> %d, want 200: %s", res.Status, res.Body)
	}
	if got := f.consentCount(t, h.cookie); got != 1 {
		t.Errorf("%d OAuth consents, want 1", got)
	}
	refreshed := harness.OAuthRefresh(t, f.s, h.grant)
	if refreshed.Status != http.StatusOK {
		t.Errorf("OAuth refresh token -> %d, want 200: %s", refreshed.Status, refreshed.Body)
	} else {
		h.grant.RefreshToken = harness.Decode[harness.OAuthGrant](t, refreshed).RefreshToken
	}
	if got := f.providerCount(t, h.userID, "github"); got != 1 {
		t.Errorf("%d github links, want 1", got)
	}
}

// assertAccessEnded checks that nothing the account held before works, and that newCookie is its only way in.
func (f *accessSuite) assertAccessEnded(t *testing.T, h holder, newCookie string) {
	t.Helper()
	session := harness.Decode[harness.SessionBody](t, sessionOf(t, f.s, newCookie))
	if session.User.Email != h.email || !session.User.EmailVerified {
		t.Errorf("new session user %+v, want %s verified", session.User, h.email)
	}
	if !f.verified(t, h.email) {
		t.Error("the account is not verified")
	}
	if got := strings.TrimSpace(string(sessionOf(t, f.s, h.cookie).Body)); got != "null" {
		t.Errorf("the old session still answers %s, want null", got)
	}
	if got := f.sessionCount(t, h.email); got != 1 {
		t.Errorf("%d sessions, want only the new one", got)
	}
	if res := f.signIn(t, h.email, password); res.Status != http.StatusUnauthorized {
		t.Errorf("old password -> %d, want 401", res.Status)
	}
	if got := f.providerCount(t, h.userID, "github"); got != 0 {
		t.Errorf("%d links of the provider linked before, want 0", got)
	}
	if res := harness.Get(t, f.s, harness.Credential{Bearer: h.token}, harness.ProjectsPath); res.Status != http.StatusUnauthorized {
		t.Errorf("personal token -> %d, want 401: %s", res.Status, res.Body)
	}
	if res := harness.MCP(t, f.s, h.grant.AccessToken, "tools/list", map[string]any{}); res.Status != http.StatusUnauthorized {
		t.Errorf("OAuth access token -> %d, want 401: %s", res.Status, res.Body)
	}
	if res := harness.OAuthRefresh(t, f.s, h.grant); res.Status != http.StatusBadRequest ||
		!strings.Contains(string(res.Body), "invalid_grant") {
		t.Errorf("OAuth refresh token -> %d %s, want 400 invalid_grant", res.Status, res.Body)
	}
	if got := f.consentCount(t, newCookie); got != 0 {
		t.Errorf("%d OAuth consents, want 0", got)
	}
}

func (f *accessSuite) socialCookie(t *testing.T, email string) string {
	t.Helper()
	res := f.social.SignIn(t, f.s, harness.FromNewClient(accessClientPrefix), harness.SocialProfile{
		Subject: "sub-" + email, Email: email, EmailVerified: true, Name: "Owner",
	})
	if loc := res.Header.Get("Location"); res.Status < 300 || res.Status >= 400 || strings.Contains(loc, "error=") {
		t.Fatalf("social callback -> %d, location %q: %s", res.Status, loc, res.Body)
	}
	return res.SessionCookie()
}

// TestMailboxProofEndsAccess checks that proving the mailbox of an unverified account ends every access it had.
func TestMailboxProofEndsAccess(t *testing.T) {
	f := newAccessSuite(t)
	t.Run("a social sign-in with a verified email ends every access and links the provider", f.proofBySocial)
	t.Run("a magic link ends every access", f.proofByMagicLink)
	t.Run("a password reset by email ends every access and sets the new password", f.proofByReset)
}

func (f *accessSuite) unverifiedHolder(t *testing.T) holder {
	t.Helper()
	h := f.newHolder(t)
	f.assertKeepsAccess(t, &h)
	f.setVerified(t, h.email, false)
	return h
}

func (f *accessSuite) proofBySocial(t *testing.T) {
	h := f.unverifiedHolder(t)
	cookie := f.socialCookie(t, h.email)
	f.assertAccessEnded(t, h, cookie)
	if got := f.providerCount(t, h.userID, "google"); got != 1 {
		t.Errorf("%d google links, want 1", got)
	}
}

func (f *accessSuite) proofByMagicLink(t *testing.T) {
	h := f.unverifiedHolder(t)
	assertStatusOK(t, askMagicLink(t, f.s, map[string]any{"email": h.email}))
	cookie := openLink(t, f.s.LoggedLink(t, h.email, signInSubject), "/")
	f.assertAccessEnded(t, h, cookie)
}

func (f *accessSuite) proofByReset(t *testing.T) {
	h := f.unverifiedHolder(t)
	assertStatusOK(t, f.requestFor(t, h.email))
	res := f.reset(t, tokenOf(t, f.s.LoggedLinks(t, h.email, resetSubject, 1)[0]), newPassword)
	if res.Status != http.StatusOK {
		t.Fatalf("reset -> %d: %s", res.Status, res.Body)
	}
	f.assertAccessEnded(t, h, res.SessionCookie())
	if res := f.signIn(t, h.email, newPassword); res.Status != http.StatusOK {
		t.Errorf("new password -> %d, want 200", res.Status)
	}
}

// TestVerifiedAccountKeepsAccess checks that linking a provider to a verified account removes nothing.
func TestVerifiedAccountKeepsAccess(t *testing.T) {
	f := newAccessSuite(t)
	t.Run("linking a provider and signing in with it again keeps every access", func(t *testing.T) {
		h := f.newHolder(t)
		for _, step := range []string{"first social sign-in", "second social sign-in"} {
			cookie := f.socialCookie(t, h.email)
			t.Log(step)
			if got := harness.Decode[harness.SessionBody](t, sessionOf(t, f.s, cookie)).User.Email; got != h.email {
				t.Errorf("%s: session user %q, want %s", step, got, h.email)
			}
			f.assertKeepsAccess(t, &h)
			if got := f.providerCount(t, h.userID, "google"); got != 1 {
				t.Errorf("%s: %d google links, want 1", step, got)
			}
		}
	})
}

// TestUnverifiedAccountCannotCreateAccess checks that an unverified account creates no access while mail is configured,
// and that it can once it confirms its email.
func TestUnverifiedAccountCannotCreateAccess(t *testing.T) {
	f := newAccessSuite(t)
	t.Run("refuses an organization, a personal token and an OAuth consent until the email is confirmed", f.confirmFirst)
}

// refusedUntilConfirmed checks the refusal of an unverified account.
func refusedUntilConfirmed(t *testing.T, what string, res harness.Resp) {
	t.Helper()
	if res.Status != http.StatusForbidden || !strings.Contains(string(res.Body), confirmEmailNotice) {
		t.Errorf("%s -> %d %s, want 403 %q", what, res.Status, res.Body, confirmEmailNotice)
	}
}

// joinedMember is an unverified account that is a member of the organization.
func (f *accessSuite) joinedMember(t *testing.T) holder {
	t.Helper()
	h := holder{joined: f.joinUser(t)}
	h.userID = f.userID(t, h.email)
	// SQL: an unverified account cannot accept its invitation.
	harness.ExecOn(t, f.db, `insert into member (id, organization_id, user_id, role, created_at)
		values ($1, $2, $3, 'member', now())`, "mem-"+uuid.NewString(), f.org, h.userID)
	harness.ExecOn(t, f.db, `update session set active_organization_id = $1 where user_id = $2`, f.org, h.userID)
	return h
}

func (f *accessSuite) confirmFirst(t *testing.T) {
	// The organization is asked for by an account with none, the token and the consent by a member of one.
	founder, member := f.joinUser(t), f.joinedMember(t)
	slug := "org-" + uuid.NewString()
	createOrg := func() harness.Resp {
		return f.call(t, founder.cookie, orgCreateRoute, map[string]any{"name": "Founded", "slug": slug})
	}
	createToken := func() harness.Resp {
		return harness.API(t, f.s, harness.Credential{Cookie: member.cookie}, http.MethodPost, personalKeysRoute,
			map[string]any{"name": "early", "expiresInDays": 7})
	}
	request := harness.NewOAuthAuthorization(t, f.s, "mcp offline_access")
	page := harness.ConsentPage(t, member.cookie, request.URL)
	consent := func() harness.Resp { return harness.AnswerConsent(t, f.s, member.cookie, page, true) }
	stored := func() [3]int {
		return [3]int{
			harness.OneOn[int](t, f.db, `select count(*)::int from organization where slug = $1`, slug),
			harness.OneOn[int](t, f.db, `select count(*)::int from apikey where reference_id = $1`, member.userID),
			harness.OneOn[int](t, f.db, `select count(*)::int from oauth_consent where user_id = $1`, member.userID),
		}
	}

	refusedUntilConfirmed(t, "create organization", createOrg())
	refusedUntilConfirmed(t, "create personal token", createToken())
	refusedUntilConfirmed(t, "OAuth consent", consent())
	if got := stored(); got != [3]int{} {
		t.Errorf("organizations, personal tokens, consents stored: %v, want none", got)
	}

	for _, user := range []joined{founder, member.joined} {
		res := harness.GetNoFollow(t, f.s.LoggedLinks(t, user.email, confirmSubject, 1)[0], nil)
		if loc := res.Header.Get("Location"); !strings.Contains(loc, "emailVerified=1") {
			t.Fatalf("confirmation link -> %d, location %q, want emailVerified=1", res.Status, loc)
		}
	}
	for what, create := range map[string]func() harness.Resp{
		"create organization": createOrg, "create personal token": createToken, "OAuth consent": consent,
	} {
		if res := create(); res.Status != http.StatusOK {
			t.Errorf("%s after the confirmation -> %d, want 200: %s", what, res.Status, res.Body)
		}
	}
	if got := stored(); got != [3]int{1, 1, 1} {
		t.Errorf("organizations, personal tokens, consents stored: %v, want one of each", got)
	}
}
