//go:build integration

package auth

import (
	"crypto/sha256"
	"encoding/base64"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"

	"github.com/google/uuid"
)

// authProviders is the body of GET /api/v1/auth-providers.
type authProviders struct {
	Password             bool   `json:"password"`
	SetupOpen            bool   `json:"setupOpen"`
	SetupAdminConfigured bool   `json:"setupAdminConfigured"`
	MagicLink            bool   `json:"magicLink"`
	Mail                 bool   `json:"mail"`
	Google               bool   `json:"google"`
	GitHub               bool   `json:"github"`
	BaseURL              string `json:"baseUrl"`
}

// providersOf reads the sign-in methods of a server and checks the body against the contract.
func providersOf(t *testing.T, s *harness.Server) authProviders {
	t.Helper()
	res := harness.API(t, s, harness.Anonymous, http.MethodGet, "/api/v1/auth-providers", nil)
	if res.Status != http.StatusOK {
		t.Fatalf("auth-providers -> %d: %s", res.Status, res.Body)
	}
	res.ValidateContract(t)
	return harness.Decode[authProviders](t, res)
}

const deleteUser = "/api/v1/auth/delete-user"

// TestSignInMethodsByConfiguration checks what a server with password sign-in only and no mail does.
func TestSignInMethodsByConfiguration(t *testing.T) {
	// Password only (trimmed, any case, repeated) and no mail transport.
	s := harness.StartServer(t, harness.WithEnv("CTXFLOW_AUTH_METHODS", " Password , PASSWORD"),
		harness.WithoutEnv("CTXFLOW_MAIL_TRANSPORT", "CTXFLOW_SMTP_URL"))

	t.Run("refuses an account delete with no mail, and writes nothing", func(t *testing.T) {
		tenant := harness.SeedTenant(t, "auth-methods")
		member := harness.SeedMember(t, tenant, harness.MemberOpts{})
		res := harness.API(t, s, harness.Credential{Cookie: member.Cookie}, http.MethodPost, deleteUser, map[string]any{})
		if res.Status != http.StatusNotImplemented {
			t.Fatalf("status %d, want 501: %s", res.Status, res.Body)
		}
		if !strings.Contains(string(res.Body), "no mail configured") {
			t.Errorf("body %s does not say that no mail is configured", res.Body)
		}
		type counts struct {
			Users  int `db:"users"`
			Tokens int `db:"tokens"`
		}
		got := harness.One[counts](t, `
			select (select count(*) from "user" u join member m on m.user_id = u.id where m.organization_id = $1)::int as users,
				(select count(*) from verification v join member m on m.user_id = v.value
					where v.identifier like 'delete-account-%' and m.organization_id = $1)::int as tokens`, tenant.TenantID)
		if got != (counts{Users: 1, Tokens: 0}) {
			t.Errorf("rows %+v, want 1 user and no delete-account token", got)
		}
	})

	t.Run("starts without mail, reports the methods and has no magic-link endpoint", func(t *testing.T) {
		got := providersOf(t, s)
		want := authProviders{Password: true, BaseURL: s.BaseURL, SetupOpen: got.SetupOpen, SetupAdminConfigured: got.SetupAdminConfigured}
		if got != want {
			t.Errorf("auth-providers %+v, want %+v", got, want)
		}
		magic := harness.API(t, s, harness.Anonymous, http.MethodPost, "/api/v1/auth/sign-in/magic-link", map[string]any{"email": "someone@example.test"})
		if magic.Status != http.StatusNotFound {
			t.Errorf("POST sign-in/magic-link -> %d, want 404", magic.Status)
		}
		verify := harness.Raw(t, s, http.MethodGet, "/api/auth/magic-link/verify?token=x", nil, nil)
		if verify.Status != http.StatusNotFound {
			t.Errorf("GET magic-link/verify -> %d, want 404", verify.Status)
		}
	})
}

// TestSignInMethodsAtBoot checks the configurations of CTXFLOW_AUTH_METHODS the server refuses.
func TestSignInMethodsAtBoot(t *testing.T) {
	cases := []struct {
		name     string
		opts     []harness.ServerOption
		mentions string
	}{
		{"does not boot with an unknown method", []harness.ServerOption{harness.WithEnv("CTXFLOW_AUTH_METHODS", "password,sso")}, "CTXFLOW_AUTH_METHODS must be"},
		{"does not boot with magic-link and no mail", []harness.ServerOption{
			harness.WithEnv("CTXFLOW_AUTH_METHODS", "magic-link"), harness.WithoutEnv("CTXFLOW_MAIL_TRANSPORT", "CTXFLOW_SMTP_URL"),
		}, "no mail configured"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := harness.StartRefused(t, c.opts...)
			if got.Code <= 0 {
				t.Errorf("exit code %d, want a non-zero exit", got.Code)
			}
			if !strings.Contains(got.Output, c.mentions) {
				t.Errorf("output does not contain %q:\n%s", c.mentions, got.Output)
			}
		})
	}
}

// verificationRow is a row of the verification table.
type verificationRow struct {
	Identifier string    `db:"identifier"`
	Value      string    `db:"value"`
	ExpiresAt  time.Time `db:"expires_at"`
}

// mailSuite is what the cases of TestVerificationRowsAndSessions share: a server with mail on.
type mailSuite struct {
	s *harness.Server
}

// TestVerificationRowsAndSessions checks the verification rows and sessions of the mail flows.
func TestVerificationRowsAndSessions(t *testing.T) {
	f := &mailSuite{s: harness.StartServer(t, harness.WithEnv("CTXFLOW_AUTH_METHODS", "password,magic-link"), harness.WithEnv("CTXFLOW_MAIL_TRANSPORT", "log"))}
	t.Run("an account-delete request stores one 24 h token and changes nothing else; a sole owner of others is refused with 409", f.deleteRequest)
	t.Run("a magic link stores a 300 s hashed token, is consumed once, and signs in with the oldest live org", f.magicLink)
}

func (f *mailSuite) deleteRequest(t *testing.T) {
	tenant := harness.SeedTenant(t, "am-delete")
	owner := harness.SeedMember(t, tenant, harness.MemberOpts{Email: "solo-" + uuid.NewString() + "@example.test"})
	cred := harness.Credential{Cookie: owner.Cookie}
	before := harness.SnapshotTenant(t, tenant.TenantID)

	if res := harness.API(t, f.s, cred, http.MethodPost, deleteUser, map[string]any{}); res.Status != http.StatusOK {
		t.Fatalf("delete-user -> %d: %s", res.Status, res.Body)
	}
	rows := deleteTokens(t, owner.UserID)
	if len(rows) != 1 {
		t.Fatalf("%d delete-account rows, want 1", len(rows))
	}
	if hours := harness.HoursUntil(rows[0].ExpiresAt); hours <= 23 || hours >= 25 {
		t.Errorf("the token expires in %.2f h, want about 24", hours)
	}
	harness.AssertUnchanged(t, tenant.TenantID, before)

	// Read back: the impact shows what the delete takes.
	impact := harness.Get(t, f.s, cred, "/api/v1/account/delete-impact")
	if impact.Status != http.StatusOK {
		t.Fatalf("delete-impact -> %d: %s", impact.Status, impact.Body)
	}
	body := harness.Decode[struct {
		Impact    struct{ AlsoDeletesOrganizations []string } `json:"impact"`
		BlockedBy []any                                       `json:"blockedBy"`
	}](t, impact)
	if len(body.Impact.AlsoDeletesOrganizations) != 1 || body.Impact.AlsoDeletesOrganizations[0] != "am-delete" || len(body.BlockedBy) != 0 {
		t.Errorf("delete-impact %s, want am-delete deleted and nothing blocking", impact.Body)
	}

	// Another member joins: the owner is now the only owner with others, so the request is refused.
	harness.SeedMember(t, tenant, harness.MemberOpts{Role: harness.RoleMember})
	blocked := harness.API(t, f.s, cred, http.MethodPost, deleteUser, map[string]any{})
	if blocked.Status != http.StatusConflict || !strings.Contains(string(blocked.Body), "You are the only owner of") {
		t.Errorf("blocked request -> %d %s, want 409 \"You are the only owner of\"", blocked.Status, blocked.Body)
	}
	if got := len(deleteTokens(t, owner.UserID)); got != 1 {
		t.Errorf("%d delete-account rows after the refusal, want 1", got)
	}
	anon := harness.API(t, f.s, harness.Anonymous, http.MethodPost, deleteUser, map[string]any{})
	if e := harness.AssertEnvelope(t, anon, http.StatusUnauthorized); e.Code != "UNAUTHORIZED" {
		t.Errorf("anonymous code %s, want UNAUTHORIZED", e.Code)
	}
}

// deleteTokens returns the delete-account verification rows of a user.
func deleteTokens(t *testing.T, userID string) []verificationRow {
	t.Helper()
	return harness.Rows[verificationRow](t, `select identifier, value, expires_at from verification
		where identifier like 'delete-account-%' and value = $1`, userID)
}

func (f *mailSuite) magicLink(t *testing.T) {
	tenant := harness.SeedTenant(t, "am-magic")
	email := "magic-" + uuid.NewString() + "@example.test"
	member := harness.SeedMember(t, tenant, harness.MemberOpts{Role: harness.RoleMember, Email: email})
	// The verification rows of this sign-in: their JSON value names the email.
	rowsOfEmail := func() []verificationRow {
		return harness.Rows[verificationRow](t, `select identifier, value, expires_at from verification where value like $1`, "%"+email+"%")
	}
	if got := len(rowsOfEmail()); got != 0 {
		t.Fatalf("%d verification rows before the request, want 0", got)
	}

	asked := harness.API(t, f.s, harness.Anonymous, http.MethodPost, "/api/v1/auth/sign-in/magic-link", map[string]any{"email": email})
	if asked.Status != http.StatusOK || strings.TrimSpace(string(asked.Body)) != `{"status":true}` {
		t.Fatalf("magic-link -> %d %s, want 200 {\"status\":true}", asked.Status, asked.Body)
	}
	rows := rowsOfEmail()
	if len(rows) != 1 {
		t.Fatalf("%d verification rows, want 1", len(rows))
	}
	if secs := harness.HoursUntil(rows[0].ExpiresAt) * 3600; secs <= 280 || secs >= 301 {
		t.Errorf("the link expires in %.0f s, want about 300", secs)
	}

	link := f.s.LoggedLink(t, email, "Your ctxflow sign-in link")
	f.assertHashedToken(t, link, rows[0])

	sessionsBefore := sessionsOf(t, member.UserID)
	verified := harness.GetNoFollow(t, link, nil)
	if verified.Status >= http.StatusBadRequest || strings.Contains(verified.Header.Get("Location"), "error=") {
		t.Fatalf("verify -> %d, location %q", verified.Status, verified.Header.Get("Location"))
	}
	sessions := sessionsOf(t, member.UserID)
	if len(sessions) != len(sessionsBefore)+1 {
		t.Fatalf("%d sessions, want %d", len(sessions), len(sessionsBefore)+1)
	}
	if got := sessions[len(sessions)-1]; got == nil || *got != tenant.TenantID {
		t.Errorf("the new session is active in %v, want %s", got, tenant.TenantID)
	}
	// Single use: the row is consumed, a second visit makes no session.
	if got := len(rowsOfEmail()); got != 0 {
		t.Errorf("%d verification rows after the link, want 0", got)
	}
	replay := harness.GetNoFollow(t, link, nil)
	if !strings.Contains(replay.Header.Get("Location"), "error=") {
		t.Errorf("replay location %q, want an error", replay.Header.Get("Location"))
	}
	if got := len(sessionsOf(t, member.UserID)); got != len(sessions) {
		t.Errorf("%d sessions after the replay, want %d", got, len(sessions))
	}
}

// assertHashedToken checks that the verification row holds the SHA-256 of the token in the link, never the token.
func (f *mailSuite) assertHashedToken(t *testing.T, link string, row verificationRow) {
	t.Helper()
	parsed, err := url.Parse(link)
	if err != nil {
		t.Fatal(err)
	}
	token := parsed.Query().Get("token")
	if token == "" {
		t.Fatalf("no token in the link %s", link)
	}
	sum := sha256.Sum256([]byte(token))
	if want := "magic-link:" + base64.RawURLEncoding.EncodeToString(sum[:]); row.Identifier != want {
		t.Errorf("identifier %q, want %q", row.Identifier, want)
	}
	if got := harness.Rows[string](t, `select id from verification where identifier = $1 or value = $1`, token); len(got) != 0 {
		t.Errorf("the token itself is stored in %d rows", len(got))
	}
}

// sessionsOf returns the active organization of every session of a user, oldest first.
func sessionsOf(t *testing.T, userID string) []*string {
	t.Helper()
	return harness.Rows[*string](t, `select active_organization_id from session where user_id = $1 order by created_at`, userID)
}
