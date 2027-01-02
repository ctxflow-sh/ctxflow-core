//go:build integration

package audit

import (
	"net/http"
	"strings"
	"testing"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

// secretAnswer is what an answer that mints a secret carries.
type secretAnswer struct {
	ID            string `json:"id"`
	Secret        string `json:"secret"`
	SigningSecret string `json:"signingSecret"`
}

// secretSuite collects every secret value that was sent or returned.
type secretSuite struct {
	*projectSuite
	secrets []string
}

// mint records one mutation, keeps the secrets it answers and returns the answer and the row.
func (f *secretSuite) mint(t *testing.T, method, path string, body any) (secretAnswer, event) {
	t.Helper()
	r, e := f.record(t, method, path, body)
	var got secretAnswer
	if len(r.Body) > 0 {
		got = harness.Decode[secretAnswer](t, r)
	}
	// the random end of a secret: a public prefix or a hint may be recorded, the rest never
	for _, secret := range []string{got.Secret, got.SigningSecret} {
		if secret != "" {
			f.secrets = append(f.secrets, secret, secret[len(secret)-20:])
		}
	}
	return got, e
}

// assertChanged checks that a row of a secret field records it as "changed".
func assertChanged(t *testing.T, e event) {
	t.Helper()
	if !strings.Contains(e.Changes, `"changed"`) {
		t.Errorf("%s: changes %s do not record the secret field as \"changed\"", e.Action, e.Changes)
	}
}

// AC-4: no secret value appears anywhere in audit_event.
func TestNoSecretIsRecorded(t *testing.T) {
	f := &secretSuite{projectSuite: newProjectSuite(t)}
	f.keys(t)
	f.channels(t)
	f.connections(t)
	rows := harness.Rows[string](t, `select a::text from audit_event a where tenant_id = $1`, f.tenant)
	text := strings.Join(rows, "\n")
	for _, secret := range f.secrets {
		if strings.Contains(text, secret) {
			t.Errorf("AC-4: audit_event carries the secret %q", secret)
		}
	}
}

func (f *secretSuite) keys(t *testing.T) {
	a := f.w.A.Tenant
	base := f.projectPath() + "/environments/" + a.EnvironmentID + "/api-keys"
	first, _ := f.mint(t, http.MethodPost, base, map[string]any{"name": "secret"})
	f.mint(t, http.MethodPost, base+"/"+first.ID+"/rotate", map[string]any{"name": "secret two"})
	f.mint(t, http.MethodPost, orgAPI+"/service-keys", map[string]any{"name": "secret", "role": "member"})
	f.mint(t, http.MethodPost, api+"/account/personal-tokens", map[string]any{"name": "secret", "expiresInDays": 30})
}

func (f *secretSuite) channels(t *testing.T) {
	base := f.projectPath() + "/alert-channels"
	f.secrets = append(f.secrets, "hookPathOne", "tokenOneZxC3", "hookPathTwo", "tokenTwoVbN4",
		"slackSecretOneQwE1", "slackSecretTwoRtY2")
	for _, c := range []struct{ kind, url, next string }{
		{"webhook", publicHook + "hookPathOne?token=tokenOneZxC3", publicHook + "hookPathTwo?token=tokenTwoVbN4"},
		{
			"slack", "https://hooks.slack.com/services/T0000/B0000/slackSecretOneQwE1",
			"https://hooks.slack.com/services/T0000/B0000/slackSecretTwoRtY2",
		},
	} {
		made, e := f.mint(t, http.MethodPost, base, map[string]any{"name": c.kind, "type": c.kind, "url": c.url})
		assertChanged(t, e)
		_, e = f.mint(t, http.MethodPatch, base+"/"+made.ID, map[string]any{"url": c.next})
		assertChanged(t, e)
		if c.kind == "webhook" {
			_, e = f.mint(t, http.MethodPost, base+"/"+made.ID+"/rotate-secret", nil)
			assertChanged(t, e)
		}
	}
}

func (f *secretSuite) connections(t *testing.T) {
	base := f.projectPath() + "/llm-connections"
	f.secrets = append(f.secrets, "providerKeyOne", "providerKeyTwo")
	made, e := f.mint(t, http.MethodPost, base,
		map[string]any{"name": "secret", "provider": "openai", "apiKey": providerKey("providerKeyOne-0001")})
	assertChanged(t, e)
	_, e = f.mint(t, http.MethodPatch, base+"/"+made.ID, map[string]any{"apiKey": providerKey("providerKeyTwo-0002")})
	assertChanged(t, e)
}
