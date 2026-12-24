//go:build integration

package credentials

import (
	"net/http"
	"testing"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

const whoamiPath = "/api/v1/whoami"

// whoami is the answer of GET /api/v1/whoami (CredentialsCurrent).
type whoami struct {
	Credential   whoamiCredential `json:"credential"`
	User         *whoamiUser      `json:"user"`
	Organization whoamiRef        `json:"organization"`
	Role         harness.Role     `json:"role"`
	Project      *whoamiRef       `json:"project"`
}

type whoamiCredential struct {
	Type      string  `json:"type"`
	ID        *string `json:"id"`
	Name      *string `json:"name"`
	ExpiresAt *string `json:"expiresAt"`
}

type whoamiUser struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Email string `json:"email"`
}

type whoamiRef struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// organizationRef is the organization of a seeded tenant, named by its label.
func organizationRef(tenant harness.Tenant, label string) whoamiRef {
	return whoamiRef{ID: tenant.TenantID, Name: label}
}

func (cs *credSuite) whoami(t *testing.T) {
	t.Run("tells a service key its key, organization and role, with no user and no project", cs.whoamiServiceKey)
	t.Run("tells a personal token its token, owner, organization and role, with no project", cs.whoamiPersonalToken)
	t.Run("tells a key limited to one project that project", cs.whoamiProjectKey)
	t.Run("answers UNAUTHORIZED with a Bearer challenge without a credential", cs.whoamiAnonymous)
}

// assertWhoami asks who secret is and compares the whole answer: a field that whoami does not name, such as a secret or
// its hash, fails. The expiry is compared as an instant with expiresAt, the one the creation of the credential gave.
func (cs *credSuite) assertWhoami(t *testing.T, secret string, expiresAt *string, want whoami) {
	t.Helper()
	got := harness.OKExact[whoami](t, cs.get(t, secret, whoamiPath))
	wantExpiry := harness.ParseTime(t, harness.Deref(t, expiresAt, "expiresAt of the created credential"))
	gotExpiry := harness.ParseTime(t, harness.Deref(t, got.Credential.ExpiresAt, "credential.expiresAt"))
	if !gotExpiry.Equal(wantExpiry) {
		t.Errorf("credential.expiresAt = %s, want %s", gotExpiry, wantExpiry)
	}
	got.Credential.ExpiresAt = nil
	harness.Equal(t, "whoami", harness.JSON(t, got), harness.JSON(t, want))
}

// assertServiceKeyWhoami creates a service key named after label in the tenant, limited to a second project of the tenant when limited,
// and checks who it is.
func (cs *credSuite) assertServiceKeyWhoami(t *testing.T, label string, role harness.Role, limited bool) {
	t.Helper()
	tenant, cookie := tenantWithOwner(t, label)
	body := map[string]any{"name": label + "-key", "role": role}
	var project *whoamiRef
	if limited {
		second, _ := seedSecondProject(t, tenant)
		body["projectId"] = second
		project = &whoamiRef{ID: second, Name: "q"} // the name seedSecondProject gives
	}
	key := cs.createServiceKey(t, cookie, body)
	name := label + "-key"
	cs.assertWhoami(t, key.Secret, key.ExpiresAt, whoami{
		Credential:   whoamiCredential{Type: "service_key", ID: &key.ID, Name: &name},
		Organization: organizationRef(tenant, label),
		Role:         role,
		Project:      project,
	})
}

func (cs *credSuite) whoamiServiceKey(t *testing.T) {
	// Two organizations: each key is told its own organization only.
	cs.assertServiceKeyWhoami(t, "whoami-key-a", harness.RoleViewer, false)
	cs.assertServiceKeyWhoami(t, "whoami-key-b", harness.RoleAdmin, false)
}

func (cs *credSuite) whoamiProjectKey(t *testing.T) {
	cs.assertServiceKeyWhoami(t, "whoami-project-a", harness.RoleAdmin, true)
	cs.assertServiceKeyWhoami(t, "whoami-project-b", harness.RoleMember, true)
}

func (cs *credSuite) whoamiPersonalToken(t *testing.T) {
	// One user in two organizations, with another role in each: a token tells only the organization it was made in.
	orgA, orgB := harness.SeedTenant(t, "whoami-token-a"), harness.SeedTenant(t, "whoami-token-b")
	inA := harness.SeedMember(t, orgA, harness.MemberOpts{Role: harness.RoleOwner})
	inB := harness.SeedMember(t, orgB, harness.MemberOpts{Role: harness.RoleViewer, Email: inA.Email})
	// A seeded user has the name every token gets, so give the user one of their own.
	harness.Exec(t, `update "user" set name = 'Whoami Owner' where id = $1`, inA.UserID)
	user := &whoamiUser{ID: inA.UserID, Name: "Whoami Owner", Email: inA.Email}
	name := "it" // the name createPersonalToken gives every token
	for _, c := range []struct {
		cookie       string
		organization whoamiRef
		role         harness.Role
	}{
		{inA.Cookie, organizationRef(orgA, "whoami-token-a"), harness.RoleOwner},
		{inB.Cookie, organizationRef(orgB, "whoami-token-b"), harness.RoleViewer},
	} {
		token := cs.createPersonalToken(t, c.cookie)
		cs.assertWhoami(t, token.Secret, token.ExpiresAt, whoami{
			Credential:   whoamiCredential{Type: "personal_token", ID: &token.ID, Name: &name},
			User:         user,
			Organization: c.organization,
			Role:         c.role,
		})
	}
}

func (cs *credSuite) whoamiAnonymous(t *testing.T) {
	r := harness.API(t, cs.s, harness.Anonymous, http.MethodGet, whoamiPath, nil)
	harness.AssertCode(t, r, 401, "UNAUTHORIZED")
	harness.AssertBearerChallenge(t, r, cs.s.APIResourceMetadata())
}
