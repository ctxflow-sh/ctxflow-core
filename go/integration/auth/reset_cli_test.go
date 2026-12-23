//go:build integration

package auth

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

// TestResetPasswordCLI checks `ctxflow reset-password` (AC1, AC2, AC3) on a server with password and magic-link sign-in.
func TestResetPasswordCLI(t *testing.T) {
	f := newResetSuite(t, "password,magic-link", true)
	t.Run("AC1 AC2 prints a link that sets the password once and signs the user in", f.cliReset)
	t.Run("AC3 exits 1 with user_not_found for an unknown email and issues no token", f.cliUnknownUser)
}

// cliReset runs the command for a user and uses the printed link in the existing reset API.
func (f *resetSuite) cliReset(t *testing.T) {
	user := f.joinUser(t)
	before := f.verificationIDs(t)

	res := f.s.ResetPassword(t, user.email)
	if res.ExitCode != 0 {
		t.Fatalf("reset-password exit %d, want 0: stdout %q stderr %q", res.ExitCode, res.Stdout, res.Stderr)
	}
	lines := strings.Split(strings.TrimSpace(res.Stdout), "\n")
	if len(lines) != 2 {
		t.Fatalf("stdout %q, want a header line and the link", res.Stdout)
	}
	wantHeader := "Password reset link for " + user.email + " (expires in 30 minutes, works once):"
	if lines[0] != wantHeader {
		t.Errorf("header %q, want %q", lines[0], wantHeader)
	}
	link := strings.TrimSpace(lines[1])
	if !strings.HasPrefix(link, f.s.BaseURL+"/reset-password?token=") {
		t.Fatalf("link %q, want %s/reset-password?token=<token>", link, f.s.BaseURL)
	}
	token := tokenOf(t, link)
	f.assertTokenNotStored(t, token)
	// The same token type as the email flow: one verification row, 30 minutes.
	rows := f.rowsSince(t, before)
	if len(rows) != 1 {
		t.Fatalf("%d new verification rows, want 1", len(rows))
	}
	assertExpiresIn(t, rows[0], 28*time.Minute, 31*time.Minute)

	// The link does not prove the address (AC1).
	if f.verified(t, user.email) {
		t.Fatal("precondition: the joined user is unverified")
	}
	// The link sets the password, signs the user in and ends the other sessions.
	set := f.reset(t, token, newPassword)
	if set.Status != http.StatusOK {
		t.Fatalf("reset with the printed token -> %d: %s", set.Status, set.Body)
	}
	if set.SessionCookie() == "" {
		t.Error("the reset set no session cookie")
	}
	if got := strings.TrimSpace(string(sessionOf(t, f.s, user.cookie).Body)); got != "null" {
		t.Errorf("the old session still answers %s, want null", got)
	}
	if f.verified(t, user.email) {
		t.Error("the link issued by the command marked the email as verified, want unverified")
	}
	if res := f.signIn(t, user.email, password); res.Status != http.StatusUnauthorized {
		t.Errorf("old password -> %d, want 401", res.Status)
	}
	if res := f.signIn(t, user.email, newPassword); res.Status != http.StatusOK {
		t.Errorf("new password -> %d, want 200", res.Status)
	}

	// Single use.
	assertInvalidToken(t, f.reset(t, token, "yet another passphrase"))
	if res := f.signIn(t, user.email, newPassword); res.Status != http.StatusOK {
		t.Errorf("password after the refused second use -> %d, want 200", res.Status)
	}
}

// cliUnknownUser checks the failure of an email with no user, in text and in JSON.
func (f *resetSuite) cliUnknownUser(t *testing.T) {
	before := f.verificationIDs(t)
	const email = "nobody-cli@example.test"

	text := f.s.ResetPassword(t, email)
	if text.ExitCode != 1 {
		t.Errorf("exit %d, want 1: stdout %q stderr %q", text.ExitCode, text.Stdout, text.Stderr)
	}
	if !strings.HasPrefix(text.Stderr, "reset-password: ") {
		t.Errorf("stderr %q, want it to start with %q", text.Stderr, "reset-password: ")
	}
	if strings.TrimSpace(text.Stdout) != "" {
		t.Errorf("stdout %q, want empty on failure", text.Stdout)
	}

	asJSON := f.s.ResetPassword(t, email, "--json")
	if asJSON.ExitCode != 1 {
		t.Errorf("--json exit %d, want 1", asJSON.ExitCode)
	}
	var body struct {
		Error string `json:"error"`
		Code  string `json:"code"`
	}
	harness.DecodeJSON(t, asJSON.Stdout, &body)
	if body.Code != "user_not_found" || body.Error == "" {
		t.Errorf("--json body %q, want code user_not_found and an error message", asJSON.Stdout)
	}
	if got := f.rowsSince(t, before); len(got) != 0 {
		t.Errorf("%d new verification rows after the refusals, want 0", len(got))
	}
}
