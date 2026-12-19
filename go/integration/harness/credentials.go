package harness

import (
	"slices"
	"testing"
)

// As is the cookie credential of the user of the organization with the role.
func (o WorldOrg) As(role Role) Credential { return Credential{Cookie: o.Cookies[role]} }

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

// CredentialNamed returns the credential of org with the name AllCredentials gives it ("cookie:admin",
// "service-key:viewer", "personal-token:owner", "ingest-key").
func CredentialNamed(t testing.TB, org WorldOrg, name string) Credential {
	t.Helper()
	for _, c := range AllCredentials(org) {
		if c.Name == name {
			return c.Credential
		}
	}
	t.Fatalf("unknown credential %q", name)
	return Credential{}
}

// OwnerCredential seeds an owner of the tenant and returns their session as a credential.
func OwnerCredential(t testing.TB, tenant Tenant) Credential {
	t.Helper()
	return Credential{Cookie: SeedSession(t, tenant)}
}
