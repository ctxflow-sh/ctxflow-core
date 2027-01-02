//go:build integration

package sso

import (
	"crypto/sha256"
	"encoding/base64"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

type signSuite struct{ e *signEnv }

// AC1-AC4, AC7, AC8: signing in through the provider of an organization.
func TestSignIn(t *testing.T) {
	s := &signSuite{e: startSignIn(t)}
	t.Run("AC1 the start sends the browser to the provider with PKCE, state and nonce", s.authorizationRequest)
	t.Run("AC1 AC2 a new person gets a verified user, a membership and a session in the organization, with sign-up closed", s.justInTime)
	t.Run("AC2 the membership has the default role of the connection", s.defaultRole)
	t.Run("AC2 the token email needs no email_verified", s.unverifiedClaim)
	t.Run("AC3 an existing user is linked and made a member", s.existingUser)
	t.Run("AC3 an existing member keeps its role", s.existingMember)
	t.Run("AC3 a user of another organization joins this one too", s.otherOrgUser)
	t.Run("AC3 an unverified local account loses its other access when it is linked", s.unverifiedAccount)
	t.Run("AC1 the token email may be at another verified domain of the same organization", s.secondDomain)
	t.Run("AC4 an email of a subdomain signs in through the organization of the parent domain", s.subdomain)
	t.Run("AC1 an organization with its own license cert signs in", s.orgCert)
	t.Run("AC7 exp 30 s ago and iat 30 s ahead are accepted", s.skew)
	t.Run("AC1 several audiences with azp of the client are accepted", s.severalAudiences)
}

func (s *signSuite) authorizationRequest(t *testing.T) {
	p := s.e.newParty(t, harness.RoleMember)
	first, second := p.email(), p.email()
	a, b := s.e.start(t, first), s.e.start(t, second)
	for _, tc := range []struct {
		a     attempt
		email string
	}{{a, first}, {b, second}} {
		q := tc.a.authorize.Query()
		harness.Equal(t, "endpoint", tc.a.authorize.Scheme+"://"+tc.a.authorize.Host+tc.a.authorize.Path, p.idp.URL+"/authorize")
		harness.Equal(t, "parameters", []string{
			q.Get("response_type"), q.Get("client_id"), q.Get("redirect_uri"),
			q.Get("code_challenge_method"), q.Get("login_hint"),
		},
			[]string{"code", ssoClientID, s.e.s.BaseURL + callbackPath, "S256", tc.email})
		assertRandomParameters(t, tc.a.authorize)
	}
	for _, name := range []string{"state", "nonce", "code_challenge"} {
		if a.authorize.Query().Get(name) == b.authorize.Query().Get(name) {
			t.Errorf("two sign-ins share the %s", name)
		}
	}
}

// assertRandomParameters checks the scope, the PKCE challenge, the state and the nonce of an authorization URL.
func assertRandomParameters(t *testing.T, authorize *url.URL) {
	t.Helper()
	q := authorize.Query()
	scopes := strings.Fields(q.Get("scope"))
	for _, want := range []string{"openid", "email"} {
		if !slices.Contains(scopes, want) {
			t.Errorf("scope %q lacks %s", q.Get("scope"), want)
		}
	}
	if raw, err := base64.RawURLEncoding.DecodeString(q.Get("code_challenge")); err != nil || len(raw) != sha256.Size {
		t.Errorf("code_challenge %q is no base64url SHA-256", q.Get("code_challenge"))
	}
	if len(q.Get("state")) < 16 || len(q.Get("nonce")) < 16 {
		t.Errorf("state %q and nonce %q, want random values", q.Get("state"), q.Get("nonce"))
	}
	if strings.Contains(authorize.String(), clientSecret) {
		t.Error("the authorization URL holds the client secret")
	}
}

func (s *signSuite) justInTime(t *testing.T) {
	p, sub := s.e.newParty(t, harness.RoleMember), uuid.NewString()
	email := p.email()
	p.as(email, sub)
	harness.Equal(t, "users before", usersWith(t, email), []string{})

	a, r := s.e.signIn(t, email)
	userID := s.e.assertSignedIn(t, a, r, p, email, sub, harness.RoleMember)
	harness.Equal(t, "accounts", len(ssoAccounts(t, userID)), 1)

	// The second sign-in, with another browser, reuses the user, the identity and the membership.
	again, r := s.e.signIn(t, email)
	harness.Equal(t, "same user", s.e.assertSignedIn(t, again, r, p, email, sub, harness.RoleMember), userID)
	harness.Equal(t, "accounts after the second sign-in", len(ssoAccounts(t, userID)), 1)
	harness.Equal(t, "sessions", harness.SessionOrganizations(t, userID), []string{p.o.id, p.o.id})
}

func (s *signSuite) defaultRole(t *testing.T) {
	p, sub := s.e.newParty(t, harness.RoleViewer), uuid.NewString()
	email := p.email()
	p.as(email, sub)
	a, r := s.e.signIn(t, email)
	s.e.assertSignedIn(t, a, r, p, email, sub, harness.RoleViewer)
}

func (s *signSuite) unverifiedClaim(t *testing.T) {
	p := s.e.newParty(t, harness.RoleMember)
	for name, value := range map[string]any{"false": false, "absent": nil} {
		t.Run(name, func(t *testing.T) {
			email, sub := p.email(), uuid.NewString()
			c := claims(email, sub)
			c["email_verified"] = value
			p.idp.Login(harness.OIDCLogin{Claims: c})
			a, r := s.e.signIn(t, email)
			s.e.assertSignedIn(t, a, r, p, email, sub, harness.RoleMember)
		})
	}
}

// seedUser inserts a verified user with no organization and returns its id.
func seedUser(t *testing.T, email string) string {
	t.Helper()
	id := "usr-" + uuid.NewString()
	harness.Exec(t, `insert into "user" (id, name, email, email_verified) values ($1, 'it', $2, true)`, id, email)
	return id
}

func (s *signSuite) existingUser(t *testing.T) {
	p, sub := s.e.newParty(t, harness.RoleMember), uuid.NewString()
	email := p.email()
	userID := seedUser(t, email)
	p.as(email, sub)
	a, r := s.e.signIn(t, email)
	harness.Equal(t, "user", s.e.assertSignedIn(t, a, r, p, email, sub, harness.RoleMember), userID)
}

func (s *signSuite) existingMember(t *testing.T) {
	p := s.e.newParty(t, harness.RoleViewer)
	for _, role := range []harness.Role{harness.RoleOwner, harness.RoleAdmin, harness.RoleMember} {
		t.Run(string(role), func(t *testing.T) {
			email, sub := p.email(), uuid.NewString()
			member := harness.SeedMember(t, harness.Tenant{TenantID: p.o.id}, harness.MemberOpts{Role: role, Email: email})
			p.as(email, sub)
			a, r := s.e.signIn(t, email)
			harness.Equal(t, "user", s.e.assertSignedIn(t, a, r, p, email, sub, role), member.UserID)
		})
	}
}

func (s *signSuite) otherOrgUser(t *testing.T) {
	p, other, sub := s.e.newParty(t, harness.RoleMember), newOrg(t), uuid.NewString()
	email := p.email()
	member := harness.SeedMember(t, harness.Tenant{TenantID: other.id}, harness.MemberOpts{Role: harness.RoleAdmin, Email: email})
	p.as(email, sub)
	a, r := s.e.signIn(t, email)
	harness.Equal(t, "user", s.e.assertSignedIn(t, a, r, p, email, sub, harness.RoleMember), member.UserID)
	harness.Equal(t, "role in the other organization", rolesOf(t, other, member.UserID), []string{"admin"})
}

func (s *signSuite) unverifiedAccount(t *testing.T) {
	p, sub := s.e.newParty(t, harness.RoleMember), uuid.NewString()
	email := p.email()
	userID := seedUser(t, email)
	// SQL: an account somebody registered with this address and never confirmed, with a password and a session.
	harness.Exec(t, `update "user" set email_verified = false where id = $1`, userID)
	harness.Exec(t, `insert into account (id, account_id, provider_id, user_id, password, updated_at)
		values ($1, $2, 'credential', $2, 'unused', now())`, "acc-"+uuid.NewString(), userID)
	token := harness.RandomToken(24)
	harness.Exec(t, `insert into session (id, expires_at, token, updated_at, user_id) values ($1, now() + interval '1 day', $2, now(), $3)`,
		"ses-"+uuid.NewString(), token, userID)
	p.as(email, sub)
	a, r := s.e.signIn(t, email)
	harness.Equal(t, "user", s.e.assertSignedIn(t, a, r, p, email, sub, harness.RoleMember), userID)
	harness.Equal(t, "other accounts", harness.Rows[string](t,
		`select provider_id from account where user_id = $1 and provider_id not like 'sso:%'`, userID), []string{})
	old := harness.Get(t, s.e.s, harness.Credential{Cookie: harness.SignSession(token)}, sessionPath)
	harness.Equal(t, "old session", strings.TrimSpace(string(old.Body)), "null")
}

func (s *signSuite) secondDomain(t *testing.T) {
	p, sub := s.e.newParty(t, harness.RoleMember), uuid.NewString()
	second := s.e.verified(t, p.o, newDomain())
	email := "p-" + uuid.NewString() + "@" + second
	p.as(email, sub)
	a, r := s.e.signIn(t, p.email())
	s.e.assertSignedIn(t, a, r, p, email, sub, harness.RoleMember)
}

func (s *signSuite) subdomain(t *testing.T) {
	p := s.e.newParty(t, harness.RoleMember)
	for _, prefix := range []string{"eu.", "a.b."} {
		t.Run(prefix, func(t *testing.T) {
			email, sub := "p-"+uuid.NewString()+"@"+prefix+p.domain, uuid.NewString()
			p.as(email, sub)
			a, r := s.e.signIn(t, email)
			s.e.assertSignedIn(t, a, r, p, email, sub, harness.RoleMember)
		})
	}
}

func (s *signSuite) orgCert(t *testing.T) {
	p, sub := s.e.newParty(t, harness.RoleMember), uuid.NewString()
	other := s.e.newParty(t, harness.RoleMember)
	resetLicense(t)
	t.Cleanup(func() { resetLicense(t); s.e.grant(t, "sso") })
	harness.API(t, s.e.s, harness.Anonymous, http.MethodPost, "/api/license/org-cert", map[string]any{"cert": s.e.cert(p.o.id, "sso")}).
		RequireStatus(t, http.StatusOK)
	email := p.email()
	p.as(email, sub)
	a, r := s.e.signIn(t, email)
	s.e.assertSignedIn(t, a, r, p, email, sub, harness.RoleMember)

	unchanged := frozen(t, other.o)
	s.e.assertStartRefused(t, other.email(), http.StatusForbidden, "LICENSE_REQUIRED", "feature_not_licensed")
	unchanged()
}

func (s *signSuite) skew(t *testing.T) {
	p := s.e.newParty(t, harness.RoleMember)
	for _, tc := range []struct {
		name, claim string
		offset      time.Duration
	}{{"exp 30 s ago", "exp", -30 * time.Second}, {"iat 30 s ahead", "iat", 30 * time.Second}} {
		t.Run(tc.name, func(t *testing.T) {
			email, sub := p.email(), uuid.NewString()
			c := claims(email, sub)
			c[tc.claim] = time.Now().Add(tc.offset).Unix()
			p.idp.Login(harness.OIDCLogin{Claims: c})
			a, r := s.e.signIn(t, email)
			s.e.assertSignedIn(t, a, r, p, email, sub, harness.RoleMember)
		})
	}
}

func (s *signSuite) severalAudiences(t *testing.T) {
	p, sub := s.e.newParty(t, harness.RoleMember), uuid.NewString()
	email := p.email()
	c := claims(email, sub)
	c["aud"], c["azp"] = []string{ssoClientID, "another-client"}, ssoClientID
	p.idp.Login(harness.OIDCLogin{Claims: c})
	a, r := s.e.signIn(t, email)
	s.e.assertSignedIn(t, a, r, p, email, sub, harness.RoleMember)
}

// The identity is sso:<organization id> with <issuer>#<sub>; the token email is checked at every sign-in.
func TestSignInIdentity(t *testing.T) {
	e := startSignIn(t)
	// linked signs in a new person and returns the party, their email, sub and user id.
	linked := func(t *testing.T) (party, string, string, string) {
		t.Helper()
		p, sub := e.newParty(t, harness.RoleMember), uuid.NewString()
		email := p.email()
		p.as(email, sub)
		a, r := e.signIn(t, email)
		return p, email, sub, e.assertSignedIn(t, a, r, p, email, sub, harness.RoleMember)
	}
	// reconnect saves a connection to the issuer of the party again, after removing the one of the organization.
	reconnect := func(t *testing.T, p party) {
		t.Helper()
		e.deleteConnection(t, p.o).RequireStatus(t, http.StatusNoContent)
		e.save(t, p.o, body(p.idp.URL, nil))
	}

	t.Run("AC2 the same issuer saved again keeps the identity", func(t *testing.T) {
		p, email, sub, userID := linked(t)
		reconnect(t, p)
		a, r := e.signIn(t, email)
		harness.Equal(t, "user", e.assertSignedIn(t, a, r, p, email, sub, harness.RoleMember), userID)
		harness.Equal(t, "identities", len(ssoAccounts(t, userID)), 1)
	})

	t.Run("AC3 a new issuer with the same sub is a new identity, linked again by email", func(t *testing.T) {
		p, email, sub, userID := linked(t)
		p.idp = harness.NewFakeOIDC(t)
		p.idp.Client(ssoClientID, clientSecret)
		reconnect(t, p)
		p.as(email, sub)
		a, r := e.signIn(t, email)
		harness.Equal(t, "user", e.assertSignedIn(t, a, r, p, email, sub, harness.RoleMember), userID)
		harness.Equal(t, "identities", len(ssoAccounts(t, userID)), 2)
	})

	t.Run("AC8 a new issuer with the same sub and another email is another person", func(t *testing.T) {
		p, _, sub, userID := linked(t)
		p.idp = harness.NewFakeOIDC(t)
		p.idp.Client(ssoClientID, clientSecret)
		reconnect(t, p)
		email := p.email()
		p.as(email, sub)
		a, r := e.signIn(t, email)
		if got := e.assertSignedIn(t, a, r, p, email, sub, harness.RoleMember); got == userID {
			t.Error("the sub of the former issuer signed into its account")
		}
	})

	t.Run("AC2 a known identity signs in its user and the token does not change the stored email", func(t *testing.T) {
		p, email, sub, userID := linked(t)
		changed := p.email()
		p.as(changed, sub)
		a, r := e.signIn(t, email)
		harness.Equal(t, "user", e.assertSignedIn(t, a, r, p, email, sub, harness.RoleMember), userID)
		harness.Equal(t, "users with the token email", usersWith(t, changed), []string{})
	})

	t.Run("AC6 a known identity with an email no longer covered is refused", func(t *testing.T) {
		p, email, sub, _ := linked(t)
		p.as("p@"+newDomain(), sub)
		unchanged := frozen(t, p.o)
		a, r := e.signIn(t, email)
		e.assertRefused(t, a.b, r, ssoNotCovered)
		unchanged()
	})

	t.Run("AC2 the token email is stored lowercased", func(t *testing.T) {
		p, sub := e.newParty(t, harness.RoleMember), uuid.NewString()
		email := p.email()
		p.as(strings.ToUpper(email), sub)
		a, r := e.signIn(t, email)
		userID := e.assertSignedIn(t, a, r, p, email, sub, harness.RoleMember)
		harness.Equal(t, "stored email", harness.One[string](t, `select email from "user" where id = $1`, userID), email)
	})

	t.Run("AC3 the token email matches an existing user whatever its case", func(t *testing.T) {
		p, sub := e.newParty(t, harness.RoleMember), uuid.NewString()
		email := p.email()
		userID := seedUser(t, email)
		p.as(strings.ToUpper(email), sub)
		a, r := e.signIn(t, email)
		harness.Equal(t, "user", e.assertSignedIn(t, a, r, p, email, sub, harness.RoleMember), userID)
	})
}

// AC8: the identity of a provider stays in its organization.
func TestSignInIsolation(t *testing.T) {
	e := startSignIn(t)

	t.Run("AC8 the provider of one organization signs nobody into another", func(t *testing.T) {
		a, b := e.newParty(t, harness.RoleMember), e.newParty(t, harness.RoleMember)
		email := b.email()
		member := harness.SeedMember(t, harness.Tenant{TenantID: b.o.id}, harness.MemberOpts{Role: harness.RoleOwner, Email: email})
		a.as(email, uuid.NewString())
		unchanged := frozen(t, a.o, b.o)
		// The browser asks for A, and the provider of A names a member of B.
		attempted, r := e.signIn(t, a.email())
		e.assertRefused(t, attempted.b, r, ssoNotCovered)
		unchanged()
		harness.Equal(t, "identities of the user", ssoAccounts(t, member.UserID), []accountRow{})
		harness.Equal(t, "memberships in A", rolesOf(t, a.o, member.UserID), []string{})
	})

	t.Run("AC8 the same sub from two connections is two identities", func(t *testing.T) {
		a, b, sub := e.newParty(t, harness.RoleMember), e.newParty(t, harness.RoleViewer), uuid.NewString()
		// Both organizations use the same provider: the same issuer and the same subject.
		e.save(t, b.o, body(a.idp.URL, map[string]any{"defaultRole": "viewer"}))
		b.idp = a.idp
		emailA, emailB := a.email(), b.email()
		a.as(emailA, sub)
		first, r := e.signIn(t, emailA)
		userA := e.assertSignedIn(t, first, r, a, emailA, sub, harness.RoleMember)
		b.as(emailB, sub)
		second, r := e.signIn(t, emailB)
		userB := e.assertSignedIn(t, second, r, b, emailB, sub, harness.RoleViewer)
		if userA == userB {
			t.Fatal("two connections gave one user")
		}
		accountsA, accountsB := ssoAccounts(t, userA), ssoAccounts(t, userB)
		if len(accountsA) != 1 || len(accountsB) != 1 || accountsA[0].Provider == accountsB[0].Provider {
			t.Errorf("identities %+v and %+v, want one per connection with its own provider id", accountsA, accountsB)
		}
		harness.Equal(t, "A's user in B", rolesOf(t, b.o, userA), []string{})
		harness.Equal(t, "B's user in A", rolesOf(t, a.o, userB), []string{})
	})
}
