//go:build integration

package sso

import (
	"net/http"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

// refusedBody is the error body of a refused start.
type refusedBody struct {
	Code string `json:"code"`
	Data struct {
		Code    string `json:"code"`
		Feature string `json:"feature"`
	} `json:"data"`
}

// assertStartRefused starts a sign-in that must be refused with the status and code; reason, when given, is the code
// of the data of LICENSE_REQUIRED for the sso feature. Nothing is created and the provider is not named.
func (e *signEnv) assertStartRefused(t *testing.T, email string, status int, code, reason string) {
	t.Helper()
	states := harness.One[int](t, `select count(*)::int from verification`)
	r := e.startWith(t, e.browser(t), email)
	e.assertStartError(t, r, status, code, reason)
	harness.Equal(t, "stored states", harness.One[int](t, `select count(*)::int from verification`), states)
}

// assertStartError checks the error of a start.
func (e *signEnv) assertStartError(t *testing.T, r harness.Resp, status int, code, reason string) {
	t.Helper()
	if r.Status != status {
		t.Errorf("status %d, want %d: %s", r.Status, status, r.Body)
	}
	got := harness.Decode[refusedBody](t, r)
	harness.Equal(t, "code", got.Code, code)
	if reason != "" {
		harness.Equal(t, "data", []string{got.Data.Code, got.Data.Feature}, []string{reason, "sso"})
	}
}

// AC5: refusals of the start.
func TestSignInStartRefusals(t *testing.T) {
	e := startSignIn(t)
	unavailable := func(t *testing.T, email string, orgs ...org) {
		t.Helper()
		unchanged := frozen(t, orgs...)
		e.assertStartRefused(t, email, http.StatusBadRequest, "SSO_NOT_AVAILABLE", "")
		unchanged()
	}

	t.Run("AC5 no verified domain covers the email", func(t *testing.T) {
		p := e.newParty(t, harness.RoleMember)
		pending := newDomain()
		e.added(t, p.o, pending)
		child := e.verified(t, p.o, "eu."+newDomain())
		for name, email := range map[string]string{
			"an unknown domain":                   "p@" + newDomain(),
			"a domain still pending":              "p@" + pending,
			"a longer name that ends alike":       "p@x" + p.domain,
			"the parent of a verified domain":     "p@" + child[len("eu."):],
			"the verified domain as a left label": "p@" + p.domain + ".example.org",
		} {
			t.Run(name, func(t *testing.T) { unavailable(t, email, p.o) })
		}
	})

	t.Run("AC5 the connection is off or missing", func(t *testing.T) {
		p := e.newParty(t, harness.RoleMember)
		e.save(t, p.o, body(p.idp.URL, map[string]any{"enabled": false}))
		unavailable(t, p.email(), p.o)
		e.deleteConnection(t, p.o).RequireStatus(t, http.StatusNoContent)
		unavailable(t, p.email(), p.o)
	})

	t.Run("AC5 the organization is deleted", func(t *testing.T) {
		p := e.newParty(t, harness.RoleMember)
		harness.API(t, e.s, p.o.cred, http.MethodDelete, "/api/v1/organization", nil).RequireStatus(t, http.StatusOK)
		unavailable(t, p.email(), p.o)
		harness.Equal(t, "requests to the provider after the delete", len(p.idp.Authorizations()), 0)
	})

	t.Run("AC5 the feature is off", func(t *testing.T) {
		p := e.newParty(t, harness.RoleMember)
		resetLicense(t)
		t.Cleanup(func() { resetLicense(t); e.grant(t, "sso") })
		unchanged := frozen(t, p.o)
		e.assertStartRefused(t, p.email(), http.StatusForbidden, "LICENSE_REQUIRED", "feature_not_licensed")
		e.grant(t, "feature_a")
		e.assertStartRefused(t, p.email(), http.StatusForbidden, "LICENSE_REQUIRED", "feature_not_licensed")
		unchanged()
	})

	t.Run("AC5 invalid input is VALIDATION", func(t *testing.T) {
		p := e.newParty(t, harness.RoleMember)
		for name, b := range map[string]map[string]any{
			"no email":       {"callbackURL": landingURL},
			"not an email":   {"email": "nobody", "callbackURL": landingURL},
			"no callbackURL": {"email": p.email()},
		} {
			t.Run(name, func(t *testing.T) {
				unchanged := frozen(t, p.o)
				r := e.browser(t).Post(t, e.s, startPath, b)
				e.assertStartError(t, r, http.StatusBadRequest, "VALIDATION", "")
				unchanged()
			})
		}
	})

	t.Run("AC5 untrusted URLs are refused as the social sign-in refuses them", func(t *testing.T) {
		p := e.newParty(t, harness.RoleMember)
		for _, field := range []string{"callbackURL", "errorCallbackURL"} {
			t.Run(field, func(t *testing.T) {
				const evil = "https://evil.example.test/steal"
				social := map[string]any{"provider": "google", "callbackURL": "/", field: evil}
				want := e.browser(t).Post(t, e.s, "/api/v1/auth/sign-in/social", social)
				if want.Status < 400 {
					t.Fatalf("the social sign-in accepts %s: %d %s", field, want.Status, want.Body)
				}
				b := startBody(p.email())
				b[field] = evil
				unchanged := frozen(t, p.o)
				got := e.browser(t).Post(t, e.s, startPath, b)
				e.assertStartError(t, got, want.Status, harness.Decode[refusedBody](t, want).Code, "")
				unchanged()
			})
		}
	})

	t.Run("AC5 the start is rate limited per client address", func(t *testing.T) {
		p := e.newParty(t, harness.RoleMember)
		b := e.browser(t)
		for range 200 {
			r := e.startWith(t, b, p.email())
			if r.Status == http.StatusTooManyRequests {
				e.assertStartError(t, r, http.StatusTooManyRequests, "RATE_LIMITED", "")
				return
			}
			r.RequireStatus(t, http.StatusOK)
		}
		t.Error("200 starts from one address and no 429")
	})
}

// badLogin is a sign-in of a new person whose id_token or provider answer the row changes.
type badLogin struct {
	name string
	code string
	set  func(l *harness.OIDCLogin)
}

func setClaim(name string, value any) func(*harness.OIDCLogin) {
	return func(l *harness.OIDCLogin) { l.Claims[name] = value }
}

// at is a claim set to a time relative to now, taken when the row runs.
func at(name string, offset time.Duration) func(*harness.OIDCLogin) {
	return func(l *harness.OIDCLogin) { l.Claims[name] = time.Now().Add(offset).Unix() }
}

// AC6, AC7: refusals of the callback. Each leaves no session, user, identity or membership.
func TestSignInCallbackRefusals(t *testing.T) {
	e := startSignIn(t)
	t.Run("AC6 the provider and its token", func(t *testing.T) { badTokens(t, e) })
	t.Run("AC6 the state", func(t *testing.T) { badStates(t, e) })
	t.Run("AC6 sso stops between the start and the callback", func(t *testing.T) { turnedOff(t, e) })
}

func badTokens(t *testing.T, e *signEnv) {
	p, other := e.newParty(t, harness.RoleMember), e.newParty(t, harness.RoleMember)
	rows := []badLogin{
		{"the provider answers an error", ssoFailed, func(l *harness.OIDCLogin) { l.AuthorizeError = "access_denied" }},
		{"the token endpoint refuses the code", ssoFailed, func(l *harness.OIDCLogin) { l.TokenStatus, l.TokenError = 400, "invalid_grant" }},
		{"the token endpoint fails", ssoFailed, func(l *harness.OIDCLogin) { l.TokenStatus, l.TokenError = 500, "server_error" }},
		{"signature of another key", ssoFailed, func(l *harness.OIDCLogin) { l.ForeignKey = true }},
		{"unknown kid", ssoFailed, func(l *harness.OIDCLogin) { l.ForeignKey, l.KeyID = true, "nobody" }},
		{"alg none", ssoFailed, func(l *harness.OIDCLogin) { l.Alg = harness.OIDCAlgNone }},
		{"alg HS256", ssoFailed, func(l *harness.OIDCLogin) { l.Alg = harness.OIDCAlgHS256 }},
		{"wrong iss", ssoFailed, setClaim("iss", "https://another-issuer.example.test")},
		{"wrong aud", ssoFailed, setClaim("aud", "another-client")},
		{"several audiences without azp", ssoFailed, setClaim("aud", []string{ssoClientID, "another-client"})},
		{"several audiences with the azp of another", ssoFailed, func(l *harness.OIDCLogin) {
			l.Claims["aud"], l.Claims["azp"] = []string{ssoClientID, "another-client"}, "another-client"
		}},
		{"AC7 expired 120 s ago", ssoFailed, at("exp", -120*time.Second)},
		{"AC7 issued 120 s ahead", ssoFailed, at("iat", 120*time.Second)},
		{"no exp", ssoFailed, setClaim("exp", nil)},
		{"wrong nonce", ssoFailed, setClaim("nonce", "another-nonce")},
		{"no nonce", ssoFailed, setClaim("nonce", nil)},
		{"no sub", ssoFailed, setClaim("sub", nil)},
		{"no email", ssoNotCovered, setClaim("email", nil)},
		{"email of a domain nobody verified", ssoNotCovered, setClaim("email", "p@"+newDomain())},
		{"email of a domain of another organization", ssoNotCovered, setClaim("email", other.email())},
		{"email of a name that ends like the domain", ssoNotCovered, setClaim("email", "p@x"+p.domain)},
	}
	for _, row := range rows {
		t.Run(row.name, func(t *testing.T) {
			email := p.email()
			login := harness.OIDCLogin{Claims: claims(email, uuid.NewString())}
			row.set(&login)
			p.idp.Login(login)
			unchanged := frozen(t, p.o, other.o)
			a, r := e.signIn(t, email)
			e.assertRefused(t, a.b, r, row.code)
			unchanged()
			harness.Equal(t, "users", usersWith(t, email), []string{})
		})
	}

	// Algorithms: only the asymmetric ones the discovery document lists.
	for _, tc := range []struct {
		name   string
		listed []string
		alg    string
	}{
		{"HS256 that the discovery document lists", []string{"RS256", "HS256"}, harness.OIDCAlgHS256},
		{"none that the discovery document lists", []string{"RS256", "none"}, harness.OIDCAlgNone},
		{"RS256 that the discovery document does not list", []string{"ES256"}, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			q := party{o: newOrg(t), idp: harness.NewFakeOIDC(t)}
			q.idp.Client(ssoClientID, clientSecret)
			q.idp.Set("id_token_signing_alg_values_supported", tc.listed)
			e.save(t, q.o, body(q.idp.URL, nil))
			q.domain = e.verified(t, q.o, newDomain())
			email := q.email()
			q.idp.Login(harness.OIDCLogin{Claims: claims(email, uuid.NewString()), Alg: tc.alg})
			unchanged := frozen(t, q.o)
			a, r := e.signIn(t, email)
			e.assertRefused(t, a.b, r, ssoFailed)
			unchanged()
		})
	}

	t.Run("the stored client secret is not the one of the provider", func(t *testing.T) {
		q := e.newParty(t, harness.RoleMember)
		q.idp.Client(ssoClientID, "rotated-at-the-provider")
		email := q.email()
		q.as(email, uuid.NewString())
		unchanged := frozen(t, q.o)
		a, r := e.signIn(t, email)
		e.assertRefused(t, a.b, r, ssoFailed)
		unchanged()
	})

	t.Run("a refusal with no errorCallbackURL goes to the login page", func(t *testing.T) {
		email := p.email()
		p.idp.Login(harness.OIDCLogin{AuthorizeError: "access_denied"})
		b := e.browser(t)
		started := harness.OK[struct{ URL string }](t,
			b.Post(t, e.s, startPath, map[string]any{"email": email, "callbackURL": landingURL}))
		back := b.Get(t, started.URL).Header.Get("Location")
		e.assertRefused(t, b, b.Get(t, back), ssoFailed, loginURL)
	})
}

// A refusal about the state may not know the errorCallbackURL of the sign-in.
var statePages = []string{failureURL, loginURL}

func badStates(t *testing.T, e *signEnv) {
	p := e.newParty(t, harness.RoleMember)
	prepare := func(t *testing.T) (attempt, string) {
		t.Helper()
		email := p.email()
		p.as(email, uuid.NewString())
		return e.start(t, email), email
	}
	refuse := func(t *testing.T, b *harness.Browser, callback string) {
		t.Helper()
		unchanged := frozen(t, p.o)
		e.assertRefused(t, b, b.Get(t, callback), ssoFailed, statePages...)
		unchanged()
	}

	t.Run("a browser without the state cookie", func(t *testing.T) {
		a, _ := prepare(t)
		refuse(t, e.browser(t), e.consent(t, a).String())
	})
	t.Run("the state cookie of another sign-in", func(t *testing.T) {
		a, _ := prepare(t)
		other, _ := prepare(t)
		refuse(t, other.b, e.consent(t, a).String())
	})
	t.Run("a state that was never issued", func(t *testing.T) {
		a, _ := prepare(t)
		back := e.consent(t, a)
		q := back.Query()
		q.Set("state", harness.RandomToken(24))
		back.RawQuery = q.Encode()
		refuse(t, a.b, back.String())
	})
	t.Run("no state", func(t *testing.T) {
		a, _ := prepare(t)
		back := e.consent(t, a)
		q := back.Query()
		q.Del("state")
		back.RawQuery = q.Encode()
		refuse(t, a.b, back.String())
	})
	t.Run("a used state, with a fresh code and the same cookie", func(t *testing.T) {
		a, email := prepare(t)
		first, second := e.consent(t, a), e.consent(t, a)
		// The cookie as the start set it: the first callback may clear it from the browser.
		cookie := a.started.SessionCookie()
		a.b.Get(t, first.String())
		if s := e.sessionOf(t, a.b); s == nil || s.User.Email != email {
			t.Fatalf("the first use of the state did not sign in: %+v", s)
		}
		unchanged := frozen(t, p.o)
		replay := harness.NewBrowser(t, harness.FromNewClient(signClientPrefix))
		r := harness.GetNoFollow(t, second.String(), map[string]string{
			"Cookie": cookie, "x-test-client-ip": harness.FromNewClient(signClientPrefix)["x-test-client-ip"],
		})
		e.assertRefused(t, replay, r, ssoFailed, statePages...)
		unchanged()
	})
	t.Run("a state older than 10 minutes", func(t *testing.T) {
		before := harness.Rows[string](t, `select id from verification`)
		a, _ := prepare(t)
		ids := harness.Rows[string](t, `select id from verification where not id = any($1)`, before)
		if len(ids) != 1 {
			t.Fatalf("the start stored %d verification rows, want its state", len(ids))
		}
		expires := harness.One[struct {
			At time.Time `db:"expires_at"`
		}](t, `select expires_at from verification where id = $1`, ids[0]).At
		if left := time.Until(expires); left < 9*time.Minute || left > 11*time.Minute {
			t.Errorf("the state lives %s, want 10 minutes", left)
		}
		back := e.consent(t, a)
		// The 10 minutes are over (no API route moves the clock).
		harness.Exec(t, `update verification set expires_at = now() - interval '1 second' where id = $1`, ids[0])
		refuse(t, a.b, back.String())
	})
}

func turnedOff(t *testing.T, e *signEnv) {
	for _, tc := range []struct {
		name, code string
		off        func(t *testing.T, p party)
	}{
		{"connection off", ssoUnavailable, func(t *testing.T, p party) { e.save(t, p.o, body(p.idp.URL, map[string]any{"enabled": false})) }},
		{"connection removed", ssoUnavailable, func(t *testing.T, p party) { e.deleteConnection(t, p.o).RequireStatus(t, http.StatusNoContent) }},
		{"organization deleted", ssoUnavailable, func(t *testing.T, p party) {
			harness.API(t, e.s, p.o.cred, http.MethodDelete, "/api/v1/organization", nil).RequireStatus(t, http.StatusOK)
		}},
		{"license off", ssoUnavailable, func(t *testing.T, _ party) {
			resetLicense(t)
			t.Cleanup(func() { resetLicense(t); e.grant(t, "sso") })
		}},
		{"domain removed", ssoNotCovered, func(t *testing.T, p party) {
			e.deleteDomain(t, p.o, p.domain).RequireStatus(t, http.StatusNoContent)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := e.newParty(t, harness.RoleMember)
			email := p.email()
			p.as(email, uuid.NewString())
			a := e.start(t, email)
			back := e.consent(t, a)
			tc.off(t, p)
			unchanged := frozen(t, p.o)
			e.assertRefused(t, a.b, a.b.Get(t, back.String()), tc.code)
			unchanged()
			harness.Equal(t, "users", usersWith(t, email), []string{})
		})
	}
}

// GET /api/v1/auth-providers says sso when a verified domain of an organization that is not deleted exists.
func TestSignInProviders(t *testing.T) {
	e := startSignIn(t)
	sso := func(t *testing.T) bool {
		t.Helper()
		got := harness.OK[struct {
			SSO *bool `json:"sso"`
		}](t, harness.Get(t, e.s, harness.Anonymous, "/api/v1/auth-providers"))
		if got.SSO == nil {
			t.Fatal("auth-providers has no sso")
		}
		return *got.SSO
	}
	// SQL: the domains the other tests of this package left verified.
	harness.Exec(t, `delete from sso_domain`)
	o, name := newOrg(t), newDomain()
	harness.Equal(t, "no domain", sso(t), false)
	e.publish(t, e.added(t, o, name))
	harness.Equal(t, "a pending domain", sso(t), false)
	e.verify(t, o, name).RequireStatus(t, http.StatusOK)
	harness.Equal(t, "a verified domain, with no connection", sso(t), true)
	harness.API(t, e.s, o.cred, http.MethodDelete, "/api/v1/organization", nil).RequireStatus(t, http.StatusOK)
	harness.Equal(t, "the organization of the domain is deleted", sso(t), false)
	other := newOrg(t)
	second := e.verified(t, other, newDomain())
	harness.Equal(t, "another organization verifies", sso(t), true)
	e.deleteDomain(t, other, second).RequireStatus(t, http.StatusNoContent)
	harness.Equal(t, "the domain is removed", sso(t), false)
}
