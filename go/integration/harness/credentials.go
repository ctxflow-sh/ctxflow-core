package harness

import (
	"slices"
	"testing"
)

// As is the cookie credential of the user of the organization with the role.
func (o WorldOrg) As(role Role) Credential { return Credential{Cookie: o.Cookies[role]} }

// CredentialNamed is the credential of APICredentials with the given name (for example "service-key:admin").
func (o WorldOrg) CredentialNamed(t testing.TB, name string) Credential {
	t.Helper()
	creds := APICredentials(o)
	i := slices.IndexFunc(creds, func(c NamedCredential) bool { return c.Name == name })
	if i < 0 {
		t.Fatalf("no credential named %q", name)
	}
	return creds[i].Credential
}

// CredentialsWithout lists APICredentials of the organization except the named ones.
func CredentialsWithout(org WorldOrg, names ...string) []NamedCredential {
	var out []NamedCredential
	for _, c := range APICredentials(org) {
		if !slices.Contains(names, c.Name) {
			out = append(out, c)
		}
	}
	return out
}

// Bearer is the credential of a Bearer secret (a service key, a personal token, an ingest key or any text).
func Bearer(secret string) Credential { return Credential{Bearer: secret} }
