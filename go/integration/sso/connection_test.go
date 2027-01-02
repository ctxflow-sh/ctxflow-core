//go:build integration

package sso

import (
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

type connectionSuite struct {
	e   *env
	idp *harness.FakeOIDC
}

// AC3 and AC4: the life of the connection, and the discovery check on save.
func TestConnection(t *testing.T) {
	c := &connectionSuite{e: startLicensed(t), idp: harness.NewFakeOIDC(t)}
	t.Run("AC3 create, read, update, replace the secret, delete", c.lifecycle)
	t.Run("AC3 the last4 is empty for a secret shorter than 12 characters", c.shortSecret)
	t.Run("AC3 a new issuer or client id needs the secret", c.secretOnChange)
	t.Run("AC3 bad fields are 400 and store nothing", c.invalid)
	t.Run("AC4 a failed discovery stores nothing and keeps the stored connection", c.discoveryFails)
	t.Run("AC4 a trailing slash does not make the issuer differ", c.trailingSlash)
	t.Run("AC9 a discovery endpoint that is no http(s) URL stores nothing", c.badEndpoints)
	t.Run("AC9 https discovery endpoints are accepted", c.httpsEndpoints)
	t.Run("AC4 a private address is refused without CTXFLOW_SSO_PRIVATE_IDP=on", c.privateAddress)
}

// assertSecretHidden fails when the secret is in the database in the clear, or only encoded.
func assertSecretHidden(t *testing.T, secret string) {
	t.Helper()
	for _, form := range []string{secret, hex.EncodeToString([]byte(secret)), base64.RawStdEncoding.EncodeToString([]byte(secret))} {
		harness.Equal(t, "tables that hold the secret", harness.TablesMentioning(t, form), []string(nil))
	}
}

// assertStored checks that the row holds what the API answered, and that a read answers the same.
func (c *connectionSuite) assertStored(t *testing.T, o org, want connection) connectionRow {
	t.Helper()
	rows := connectionRows(t, o)
	if len(rows) != 1 {
		t.Fatalf("connection rows: %d, want 1", len(rows))
	}
	row := rows[0]
	harness.Equal(t, "row",
		[]any{row.Issuer, row.ClientID, row.Last4, row.DefaultRole, row.Enabled},
		[]any{want.Issuer, want.ClientID, want.ClientSecretLast4, want.DefaultRole, want.Enabled})
	if !sameInstant(row.CreatedAt, want.CreatedAt) || !sameInstant(row.UpdatedAt, want.UpdatedAt) {
		t.Errorf("row times %s %s, want %s %s", row.CreatedAt, row.UpdatedAt, want.CreatedAt, want.UpdatedAt)
	}
	harness.Equal(t, "read back", c.e.read(t, o).Connection, &want)
	return row
}

func (c *connectionSuite) lifecycle(t *testing.T) {
	o := newOrg(t)
	harness.Equal(t, "before", c.e.read(t, o), c.e.unconfigured())
	refused(t, func() harness.Resp { return c.e.deleteConnection(t, o) }, http.StatusNotFound, "NOT_FOUND", o)
	refused(t, func() harness.Resp { return c.e.put(t, o, body(c.idp.URL, map[string]any{"clientSecret": nil})) },
		http.StatusBadRequest, "VALIDATION", o)

	res := c.e.put(t, o, body(c.idp.URL, nil))
	created := harness.OKExact[connection](t, res)
	harness.AssertNoSubstring(t, "answer of the create", new(string(res.Body)), clientSecret)
	harness.Equal(t, "created",
		[]any{created.Issuer, created.ClientID, created.ClientSecretLast4, created.DefaultRole, created.Enabled},
		[]any{c.idp.URL, "it-client", clientSecret[len(clientSecret)-4:], "member", true})
	recent(t, "createdAt", created.CreatedAt)
	first := c.assertStored(t, o, created)
	assertSecretHidden(t, clientSecret)

	updated := c.e.save(t, o, body(c.idp.URL, map[string]any{"clientSecret": nil, "defaultRole": "viewer", "enabled": false}))
	harness.Equal(t, "updated", []any{updated.DefaultRole, updated.Enabled, updated.ClientSecretLast4},
		[]any{"viewer", false, created.ClientSecretLast4})
	if !sameInstant(updated.CreatedAt, created.CreatedAt) || !updated.UpdatedAt.After(created.UpdatedAt) {
		t.Errorf("times after the update: created %s updated %s, before %s %s", updated.CreatedAt, updated.UpdatedAt, created.CreatedAt, created.UpdatedAt)
	}
	kept := c.assertStored(t, o, updated)
	harness.Equal(t, "sealed secret without a new one", kept.Sealed, first.Sealed)

	const next = "it-next-secret-4Hd8Wx3R"
	replaced := c.e.save(t, o, body(c.idp.URL, map[string]any{"clientSecret": next}))
	harness.Equal(t, "last4 of the new secret", replaced.ClientSecretLast4, next[len(next)-4:])
	if row := c.assertStored(t, o, replaced); row.Sealed == first.Sealed {
		t.Error("the sealed secret did not change")
	}
	assertSecretHidden(t, next)
	for _, request := range c.idp.Requests() {
		if strings.Contains(request, clientSecret) || strings.Contains(request, next) {
			t.Errorf("the client secret went to the provider on save:\n%s", request)
		}
	}

	c.e.deleteConnection(t, o).RequireStatus(t, http.StatusNoContent)
	harness.Equal(t, "rows after delete", len(connectionRows(t, o)), 0)
	harness.Equal(t, "read after delete", c.e.read(t, o), c.e.unconfigured())
	refused(t, func() harness.Resp { return c.e.deleteConnection(t, o) }, http.StatusNotFound, "NOT_FOUND", o)
}

func (c *connectionSuite) shortSecret(t *testing.T) {
	for _, tc := range []struct{ secret, last4 string }{
		{"q", ""},
		{"elevenchars", ""},
		{"twelve-chars", "hars"},
	} {
		t.Run(fmt.Sprintf("%d characters", len(tc.secret)), func(t *testing.T) {
			o := newOrg(t)
			got := c.e.save(t, o, body(c.idp.URL, map[string]any{"clientSecret": tc.secret}))
			harness.Equal(t, "last4", got.ClientSecretLast4, tc.last4)
			c.assertStored(t, o, got)
		})
	}
}

func (c *connectionSuite) secretOnChange(t *testing.T) {
	other := harness.NewFakeOIDC(t)
	for _, tc := range []struct {
		name   string
		issuer string
		client string
	}{
		{"new issuer", other.URL, "it-client"},
		{"new client id", c.idp.URL, "another-client"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			o := newOrg(t)
			c.e.save(t, o, body(c.idp.URL, nil))
			change := map[string]any{"clientId": tc.client, "clientSecret": nil}
			refused(t, func() harness.Resp { return c.e.put(t, o, body(tc.issuer, change)) }, http.StatusBadRequest, "VALIDATION", o)
			got := c.e.save(t, o, body(tc.issuer, map[string]any{"clientId": tc.client}))
			harness.Equal(t, "saved with the secret", []string{got.Issuer, got.ClientID}, []string{tc.issuer, tc.client})
			c.assertStored(t, o, got)
		})
	}
}

func (c *connectionSuite) invalid(t *testing.T) {
	o := newOrg(t)
	for _, tc := range []struct {
		name string
		over map[string]any
	}{
		{"missing issuer", map[string]any{"issuer": nil}},
		{"empty issuer", map[string]any{"issuer": ""}},
		{"issuer that is no URL", map[string]any{"issuer": "not a url"}},
		{"issuer with another scheme", map[string]any{"issuer": "ftp://idp.example.com"}},
		{"missing client id", map[string]any{"clientId": nil}},
		{"empty client id", map[string]any{"clientId": ""}},
		{"missing secret on create", map[string]any{"clientSecret": nil}},
		{"missing default role", map[string]any{"defaultRole": nil}},
		{"default role admin", map[string]any{"defaultRole": "admin"}},
		{"default role owner", map[string]any{"defaultRole": "owner"}},
		{"missing enabled", map[string]any{"enabled": nil}},
		{"enabled as text", map[string]any{"enabled": "yes"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			refused(t, func() harness.Resp { return c.e.put(t, o, body(c.idp.URL, tc.over)) }, http.StatusBadRequest, "VALIDATION", o)
		})
	}
	harness.Equal(t, "rows", len(connectionRows(t, o)), 0)
}

// badIssuers are providers whose discovery must fail, by name.
func badIssuers(t *testing.T) map[string]string {
	t.Helper()
	broken := func(edit func(*harness.FakeOIDC)) string {
		idp := harness.NewFakeOIDC(t)
		edit(idp)
		return idp.URL
	}
	return map[string]string{
		"document with another issuer": broken(func(f *harness.FakeOIDC) { f.Set("issuer", "https://other.example.com") }),
		"no document":                  broken((*harness.FakeOIDC).Unpublish),
		"no authorization_endpoint":    broken(func(f *harness.FakeOIDC) { f.Set("authorization_endpoint", nil) }),
		"no token_endpoint":            broken(func(f *harness.FakeOIDC) { f.Set("token_endpoint", nil) }),
		"no jwks_uri":                  broken(func(f *harness.FakeOIDC) { f.Set("jwks_uri", nil) }),
		"nothing listens":              fmt.Sprintf("http://127.0.0.1:%d", harness.ClosedPort(t)),
		"host that does not resolve":   "https://idp.invalid",
	}
}

func (c *connectionSuite) discoveryFails(t *testing.T) {
	empty, configured := newOrg(t), newOrg(t)
	c.e.save(t, configured, body(c.idp.URL, nil))
	for name, issuer := range badIssuers(t) {
		t.Run(name, func(t *testing.T) {
			for _, o := range []org{empty, configured} {
				refused(t, func() harness.Resp { return c.e.put(t, o, body(issuer, nil)) },
					http.StatusUnprocessableEntity, "SSO_DISCOVERY_FAILED", o)
			}
		})
	}
	harness.Equal(t, "rows of the organization without connection", len(connectionRows(t, empty)), 0)
}

func (c *connectionSuite) trailingSlash(t *testing.T) {
	slashed := harness.NewFakeOIDC(t)
	slashed.Set("issuer", slashed.URL+"/")
	for _, tc := range []struct{ name, given, base string }{
		{"only the document has it", slashed.URL, slashed.URL},
		{"only the input has it", c.idp.URL + "/", c.idp.URL},
	} {
		t.Run(tc.name, func(t *testing.T) {
			o := newOrg(t)
			got := c.e.save(t, o, body(tc.given, nil))
			harness.Equal(t, "issuer without the slash", strings.TrimSuffix(got.Issuer, "/"), tc.base)
			c.assertStored(t, o, got)
		})
	}
}

func (c *connectionSuite) privateAddress(t *testing.T) {
	for name, options := range map[string][]harness.ServerOption{"unset": nil, "off": {harness.WithEnv("CTXFLOW_SSO_PRIVATE_IDP", "off")}} {
		t.Run(name, func(t *testing.T) {
			public := &env{s: harness.StartServer(t, append(c.e.options, options...)...)}
			idp := harness.NewFakeOIDC(t)
			o := newOrg(t)
			for _, issuer := range []string{idp.URL, "https://10.255.255.1"} {
				refused(t, func() harness.Resp { return public.put(t, o, body(issuer, nil)) },
					http.StatusUnprocessableEntity, "SSO_DISCOVERY_FAILED", o)
			}
			harness.Equal(t, "requests that reached the private provider", len(idp.Requests()), 0)
			harness.Equal(t, "rows", len(connectionRows(t, o)), 0)
			// The same provider is accepted by the server that allows private addresses.
			c.e.save(t, o, body(idp.URL, nil))
		})
	}
}

// endpoints are the fields of the discovery document that must be https URLs (the test build also accepts http).
var endpoints = []string{"authorization_endpoint", "token_endpoint", "jwks_uri"}

func (c *connectionSuite) badEndpoints(t *testing.T) {
	idp := harness.NewFakeOIDC(t)
	empty, configured := newOrg(t), newOrg(t)
	c.e.save(t, configured, body(c.idp.URL, nil))
	for _, field := range endpoints {
		for _, tc := range []struct{ name, value string }{
			{"relative", "/oauth/endpoint"},
			{"scheme relative", "//idp.example.com/endpoint"},
			{"no scheme", "idp.example.com/endpoint"},
			{"ftp", "ftp://idp.example.com/endpoint"},
			{"file", "file:///etc/passwd"},
			{"javascript", "javascript:alert(1)"},
			{"scheme without host", "https:///endpoint"},
		} {
			t.Run(field+" "+tc.name, func(t *testing.T) {
				idp.Set(field, tc.value)
				defer idp.Set(field, idp.URL+"/"+field)
				for _, o := range []org{empty, configured} {
					refused(t, func() harness.Resp { return c.e.put(t, o, body(idp.URL, nil)) },
						http.StatusUnprocessableEntity, "SSO_DISCOVERY_FAILED", o)
				}
			})
		}
	}
	harness.Equal(t, "rows of the organization without connection", len(connectionRows(t, empty)), 0)
	// With its endpoints restored the same provider is accepted.
	c.e.save(t, empty, body(idp.URL, nil))
}

func (c *connectionSuite) httpsEndpoints(t *testing.T) {
	idp := harness.NewFakeOIDC(t)
	for _, field := range endpoints {
		idp.Set(field, "https://idp.example.com/"+field)
	}
	o := newOrg(t)
	c.assertStored(t, o, c.e.save(t, o, body(idp.URL, nil)))
}
