//go:build integration

package sso

import (
	"net/http"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

const organizationAuthPath = "/api/v1/auth/organization"

// limitMembers replaces the instance cert, whose limits would win, with an org cert that keeps single sign-on on and
// limits the members of the organization. The instance cert is back when the test ends.
func (e *signEnv) limitMembers(t *testing.T, o org, limit int) {
	t.Helper()
	resetLicense(t)
	t.Cleanup(func() { resetLicense(t); e.grant(t, "sso") })
	now := time.Now()
	cert := e.key.Sign(map[string]any{
		"v": 1, "license_id": "lic_sso_limit", "scope": "org", "org_id": o.id, "instance_id": e.instanceID, "plan": "paid",
		"features": []string{"sso"}, "limits": map[string]any{"members.max": limit},
		"iat": now.Add(-time.Minute).Unix(), "exp": now.Add(10 * 24 * time.Hour).Unix(), "sub_end": now.Add(300 * 24 * time.Hour).Unix(),
	})
	harness.API(t, e.s, harness.Anonymous, http.MethodPost, "/api/license/org-cert", map[string]any{"cert": cert}).
		RequireStatus(t, http.StatusOK)
}

func (e *signEnv) inviteTo(t *testing.T, o org, email string, role harness.Role) harness.Resp {
	t.Helper()
	return harness.APIWithHeaders(t, e.s, o.cred, harness.FromNewClient(signClientPrefix), http.MethodPost,
		organizationAuthPath+"/invite-member", map[string]any{"email": email, "role": role})
}

// acceptCase is a pending invitation of a person who signs in with single sign-on before accepting it.
type acceptCase struct {
	name          string
	invited, want harness.Role
	// atLimit sets the member limit to the number of members before the accept.
	atLimit bool
}

// AC11: a member who accepts a pending invitation of the organization keeps the higher of the two roles, and the member
// limit does not apply to them.
func TestSignInThenAcceptInvitation(t *testing.T) {
	e := startSignIn(t)
	for _, tc := range []acceptCase{
		{name: "invited admin over member becomes admin", invited: harness.RoleAdmin, want: harness.RoleAdmin},
		{name: "invited viewer over member stays member", invited: harness.RoleViewer, want: harness.RoleMember},
		{name: "an existing member accepts at the member limit", invited: harness.RoleAdmin, want: harness.RoleAdmin, atLimit: true},
	} {
		t.Run("AC11 "+tc.name, func(t *testing.T) { assertAccept(t, e, tc) })
	}
}

func assertAccept(t *testing.T, e *signEnv, tc acceptCase) {
	t.Helper()
	p, sub := e.newParty(t, harness.RoleMember), uuid.NewString()
	email := p.email()
	invited := e.inviteTo(t, p.o, email, tc.invited).RequireStatus(t, http.StatusOK)
	id := harness.Decode[struct{ ID string }](t, invited).ID
	p.as(email, sub)
	a, r := e.signIn(t, email)
	userID := e.assertSignedIn(t, a, r, p, email, sub, harness.RoleMember)
	if tc.atLimit {
		// The owner and the new member are the two members.
		e.limitMembers(t, p.o, 2)
		e.inviteTo(t, p.o, p.email(), harness.RoleMember).RequireStatus(t, http.StatusConflict)
	}

	res := a.b.Post(t, e.s, organizationAuthPath+"/accept-invitation", map[string]any{"invitationId": id}).
		RequireStatus(t, http.StatusOK)
	body := harness.Decode[struct {
		Invitation struct{ ID, Status string }
		Member     struct{ UserID, OrganizationID, Role string }
	}](t, res)
	harness.Equal(t, "invitation of the answer", []string{body.Invitation.ID, body.Invitation.Status}, []string{id, "accepted"})
	harness.Equal(t, "member of the answer", []string{body.Member.UserID, body.Member.OrganizationID, body.Member.Role},
		[]string{userID, p.o.id, string(tc.want)})

	harness.Equal(t, "invitation status", harness.One[string](t, `select status from invitation where id = $1`, id), "accepted")
	harness.Equal(t, "member rows", rolesOf(t, p.o, userID), []string{string(tc.want)})
	session := e.sessionOf(t, a.b)
	if session == nil || session.Session.ActiveOrganizationID == nil || *session.Session.ActiveOrganizationID != p.o.id {
		t.Errorf("session after the accept: %+v, want active in %s", session, p.o.id)
	}
	listed := a.b.Get(t, e.s.BaseURL+organizationAuthPath+"/list-members").RequireStatus(t, http.StatusOK)
	var roles []string
	for _, m := range harness.Decode[struct {
		Members []struct{ UserID, Role string } `json:"members"`
	}](t, listed).Members {
		if m.UserID == userID {
			roles = append(roles, m.Role)
		}
	}
	harness.Equal(t, "read back of the membership", roles, []string{string(tc.want)})
}
