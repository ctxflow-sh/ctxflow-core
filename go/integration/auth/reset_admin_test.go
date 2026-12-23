//go:build integration

package auth

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"

	"github.com/google/uuid"
)

// resetLinkBody is the 200 body of POST /api/v1/users/{userId}/password-reset-link.
type resetLinkBody struct {
	URL       string    `json:"url"`
	ExpiresAt time.Time `json:"expiresAt"`
}

// resetLinkPath is the path of the operation createPasswordResetLink for a user id.
func resetLinkPath(userID string) string {
	return "/api/v1/users/" + userID + "/password-reset-link"
}

// createLink asks for a reset link of a user with the session of cookie.
func (f *resetSuite) createLink(t *testing.T, cookie, userID string) harness.Resp {
	t.Helper()
	return f.call(t, cookie, resetLinkPath(userID), nil)
}

// userID reads the id of a user by email.
func (f *resetSuite) userID(t *testing.T, email string) string {
	t.Helper()
	return harness.OneOn[string](t, f.db, `select id from "user" where email = $1`, email)
}

// newAdminLinkSuite is an instance with password sign-in, no mail transport and its first admin (a listed instance
// admin) created, plus an organization the admin invites to.
func newAdminLinkSuite(t *testing.T) *resetSuite {
	t.Helper()
	f := &resetSuite{instance: startInstance(t, map[string]string{
		"CTXFLOW_TRUSTED_IP_HEADER": "x-test-client-ip",
		"CTXFLOW_INSTANCE_ADMINS":   adminEmail,
	})}
	created := f.setup(t, account{Name: "Admin", Email: adminEmail, Password: password})
	if created.Status != http.StatusOK {
		t.Fatalf("setup -> %d: %s", created.Status, created.Body)
	}
	f.adminCookie = created.SessionCookie()
	f.adminID = f.userID(t, adminEmail)
	f.org = "org-" + uuid.NewString()
	harness.ExecOn(t, f.db, `insert into organization (id, name, slug, created_at) values ($1, 'reset', $1, now())`, f.org)
	return f
}

// TestPasswordResetLinkByAdmin checks the reset link that an instance admin creates (AC1, AC2) on a server with
// password sign-in and no mail transport.
func TestPasswordResetLinkByAdmin(t *testing.T) {
	f := newAdminLinkSuite(t)
	t.Run("AC1 an instance admin creates a link; the user sets a password with it and signs in; the link works once", f.adminLinkJourney)
	t.Run("AC2 a user who is not an instance admin gets 403 and no token is created", f.nonAdminRefused)
}

// adminLinkJourney is the whole journey: the admin creates the link, the user resets with it, the link is spent.
func (f *resetSuite) adminLinkJourney(t *testing.T) {
	user := f.joinUser(t)
	userID := f.userID(t, user.email)
	before := f.verificationIDs(t)

	res := f.createLink(t, f.adminCookie, userID)
	if res.Status != http.StatusOK {
		t.Fatalf("create link -> %d: %s", res.Status, res.Body)
	}
	res.ValidateContract(t)
	link := harness.Decode[resetLinkBody](t, res)
	if !strings.HasPrefix(link.URL, f.s.BaseURL+"/reset-password?token=") {
		t.Errorf("url %q, want %s/reset-password?token=<token>", link.URL, f.s.BaseURL)
	}
	if left := time.Until(link.ExpiresAt); left < 28*time.Minute || left > 31*time.Minute {
		t.Errorf("expiresAt in %s, want about 30 minutes", left)
	}
	token := tokenOf(t, link.URL)
	f.assertTokenNotStored(t, token)
	rows := f.rowsSince(t, before)
	if len(rows) != 1 {
		t.Fatalf("%d new verification rows, want 1", len(rows))
	}
	assertExpiresIn(t, rows[0], 28*time.Minute, 31*time.Minute)

	// Issuing a link ends no session and leaves the old password working.
	if got := strings.TrimSpace(string(sessionOf(t, f.s, user.cookie).Body)); got == "null" {
		t.Error("issuing a link ended the session of the user")
	}
	if res := f.signIn(t, user.email, password); res.Status != http.StatusOK {
		t.Errorf("old password after issuing a link -> %d, want 200", res.Status)
	}

	// The user sets a password with the link: signed in, other sessions ended, the new password works.
	reset := f.reset(t, token, newPassword)
	if reset.Status != http.StatusOK {
		t.Fatalf("reset with the admin link -> %d: %s", reset.Status, reset.Body)
	}
	if reset.SessionCookie() == "" {
		t.Fatal("the reset set no session cookie")
	}
	session := harness.Decode[harness.SessionBody](t, sessionOf(t, f.s, reset.SessionCookie()))
	if session.User.Email != user.email {
		t.Errorf("session user %q, want %s", session.User.Email, user.email)
	}
	if got := strings.TrimSpace(string(sessionOf(t, f.s, user.cookie).Body)); got != "null" {
		t.Errorf("the earlier session still answers %s, want null", got)
	}
	if res := f.signIn(t, user.email, password); res.Status != http.StatusUnauthorized {
		t.Errorf("old password -> %d, want 401", res.Status)
	}
	if res := f.signIn(t, user.email, newPassword); res.Status != http.StatusOK {
		t.Errorf("new password -> %d, want 200", res.Status)
	}

	// Single use: the same link again is refused and the token row is gone.
	assertInvalidToken(t, f.reset(t, token, "yet another passphrase"))
	if got := f.rowsSince(t, before); len(got) != 0 {
		t.Errorf("%d verification rows left after the use, want 0", len(got))
	}
	if res := f.signIn(t, user.email, newPassword); res.Status != http.StatusOK {
		t.Errorf("password after the refused second use -> %d, want 200", res.Status)
	}
}

// nonAdminRefused checks that a member who is not an instance admin cannot create a link, and that nothing changes.
func (f *resetSuite) nonAdminRefused(t *testing.T) {
	caller := f.joinUser(t)
	target := f.joinUser(t)
	targetID := f.userID(t, target.email)
	before := f.verificationIDs(t)

	assertErrorCode(t, f.createLink(t, caller.cookie, targetID), http.StatusForbidden, "FORBIDDEN")
	// Not even for their own account.
	assertErrorCode(t, f.createLink(t, caller.cookie, f.userID(t, caller.email)), http.StatusForbidden, "FORBIDDEN")

	if got := f.rowsSince(t, before); len(got) != 0 {
		t.Errorf("%d verification rows after the refusals, want 0", len(got))
	}
	if res := f.signIn(t, target.email, password); res.Status != http.StatusOK {
		t.Errorf("password of the target after the refusals -> %d, want 200", res.Status)
	}
}
