package harness

import "slices"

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
