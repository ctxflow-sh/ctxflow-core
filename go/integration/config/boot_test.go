//go:build integration

package config

import (
	"net/http"
	"regexp"
	"strings"
	"testing"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

// longSecret is a valid CTXFLOW_AUTH_SECRET / demo agent secret: 40 characters.
var longSecret = strings.Repeat("x", 40)

// TestBootRefusedConfigurations starts the server with a configuration the README and .env.example say it refuses: it
// must exit non-zero before it ever listens, and the message must name the variable.
func TestBootRefusedConfigurations(t *testing.T) {
	cases := []struct {
		name     string
		opts     []harness.ServerOption
		mentions string
	}{
		{"CTXFLOW_AUTH_SECRET missing (required)", []harness.ServerOption{harness.WithoutEnv("CTXFLOW_AUTH_SECRET")}, "CTXFLOW_AUTH_SECRET"},
		{"CTXFLOW_AUTH_SECRET shorter than 32 characters", []harness.ServerOption{harness.WithEnv("CTXFLOW_AUTH_SECRET", strings.Repeat("x", 31))}, "CTXFLOW_AUTH_SECRET"},
		{"CTXFLOW_BASE_URL missing (a built server requires it)", []harness.ServerOption{harness.WithoutEnv("CTXFLOW_BASE_URL")}, "CTXFLOW_BASE_URL"},
		{"CTXFLOW_BASE_URL not an absolute URL", []harness.ServerOption{harness.WithEnv("CTXFLOW_BASE_URL", "app.example.com")}, "CTXFLOW_BASE_URL"},
		{"CTXFLOW_BASE_URL over plain http on a non-localhost host", []harness.ServerOption{harness.WithEnv("CTXFLOW_BASE_URL", "http://app.example.com")}, "CTXFLOW_BASE_URL"},
		{"magic-link enabled with no mail transport", []harness.ServerOption{
			harness.WithEnv("CTXFLOW_AUTH_METHODS", "magic-link"), harness.WithoutEnv("CTXFLOW_MAIL_TRANSPORT", "CTXFLOW_SMTP_URL"),
		}, "CTXFLOW_AUTH_METHODS"},
		{"CTXFLOW_DATABASE_URL missing (required)", []harness.ServerOption{harness.WithoutEnv("CTXFLOW_DATABASE_URL")}, "CTXFLOW_DATABASE_URL"},
		{"CTXFLOW_LEGAL_TERMS_URL that is not an http(s) URL", []harness.ServerOption{
			harness.WithEnv("CTXFLOW_LEGAL_TERMS_URL", "ftp://example.com/terms"), harness.WithEnv("CTXFLOW_LEGAL_TERMS_VERSION", "1"),
		}, "CTXFLOW_LEGAL_TERMS_URL"},
		{"CTXFLOW_LEGAL_PRIVACY_URL that is not an http(s) URL", []harness.ServerOption{harness.WithEnv("CTXFLOW_LEGAL_PRIVACY_URL", "not a url")}, "CTXFLOW_LEGAL_PRIVACY_URL"},
		{"CTXFLOW_LEGAL_TERMS_URL without CTXFLOW_LEGAL_TERMS_VERSION", []harness.ServerOption{
			harness.WithEnv("CTXFLOW_LEGAL_TERMS_URL", "https://example.com/terms"),
		}, "CTXFLOW_LEGAL_TERMS_VERSION"},
		{"CTXFLOW_INGEST_STALE_HOURS not a number", []harness.ServerOption{harness.WithEnv("CTXFLOW_INGEST_STALE_HOURS", "soon")}, "CTXFLOW_INGEST_STALE_HOURS"},
		{"CTXFLOW_INGEST_STALE_HOURS zero", []harness.ServerOption{harness.WithEnv("CTXFLOW_INGEST_STALE_HOURS", "0")}, "CTXFLOW_INGEST_STALE_HOURS"},
		{"CTXFLOW_INGEST_STALE_HOURS negative", []harness.ServerOption{harness.WithEnv("CTXFLOW_INGEST_STALE_HOURS", "-3")}, "CTXFLOW_INGEST_STALE_HOURS"},
	}
	for _, c := range cases {
		t.Run("refuses to start: "+c.name, func(t *testing.T) {
			t.Parallel()
			got := harness.StartRefused(t, c.opts...)
			if got.Code <= 0 {
				t.Errorf("exit code %d, want a non-zero exit", got.Code)
			}
			if got.EverListened {
				t.Error("the port accepted a connection before the process exited")
			}
			if !strings.Contains(got.Output, c.mentions) {
				t.Errorf("output does not name %s:\n%s", c.mentions, got.Output)
			}
		})
	}

	t.Run("refuses a superuser database role without CTXFLOW_ALLOW_PRIVILEGED_DB_ROLE (.env.example)", func(t *testing.T) {
		got := harness.StartRefused(t, harness.WithDatabaseURL(harness.AdminURL))
		if got.Code <= 0 {
			t.Errorf("exit code %d, want a non-zero exit", got.Code)
		}
		// The role check is asynchronous: the server may accept connections briefly before it exits, so EverListened
		// is not asserted here.
		if !regexp.MustCompile(`(?i)superuser|BYPASSRLS`).MatchString(got.Output) {
			t.Errorf("output does not name the privileged role:\n%s", got.Output)
		}
	})
}

// TestBootValidConfigurations starts the server with a valid (and sometimes unusual) configuration and reads health.
func TestBootValidConfigurations(t *testing.T) {
	t.Run("starts with the minimal configuration (database, secret, URL, password sign-in) and serves health (README Check)", minimalConfigServesHealth)

	cases := []struct {
		name string
		opts []harness.ServerOption
	}{
		{"a CTXFLOW_AUTH_SECRET of exactly 32 characters", []harness.ServerOption{harness.WithEnv("CTXFLOW_AUTH_SECRET", longSecret[:32])}},
		{"plain http when CTXFLOW_BASE_URL is localhost (README: https unless localhost)", []harness.ServerOption{harness.WithEnv("CTXFLOW_BASE_URL", "http://localhost:3999")}},
		{"a superuser database role with CTXFLOW_ALLOW_PRIVILEGED_DB_ROLE=1 (.env.example)", []harness.ServerOption{
			harness.WithEnv("CTXFLOW_ALLOW_PRIVILEGED_DB_ROLE", "1"), harness.WithDatabaseURL(harness.AdminURL),
		}},
		{"a complete demo agent configuration", []harness.ServerOption{
			harness.WithEnv("CTXFLOW_DEMO_AGENT_URL", "https://demo.example.com"), harness.WithEnv("CTXFLOW_DEMO_AGENT_SECRET", longSecret),
		}},
	}
	for _, c := range cases {
		t.Run("starts with "+c.name+" and serves health", func(t *testing.T) {
			t.Parallel()
			s := harness.StartServer(t, c.opts...)
			if res := harness.Raw(t, s, http.MethodGet, "/api/v1/health", nil, nil); res.Status != http.StatusOK {
				t.Errorf("health -> %d", res.Status)
			}
		})
	}

	secrets := []struct{ name, secret string }{{"missing", ""}, {"shorter than 32 characters", "short"}}
	for _, c := range secrets {
		t.Run("demo agent URL with a secret "+c.name+": starts, warns naming CTXFLOW_DEMO_AGENT_SECRET, demo agent off", func(t *testing.T) {
			t.Parallel()
			demoAgentOffWithBadSecret(t, c.secret)
		})
	}
}

func minimalConfigServesHealth(t *testing.T) {
	s := harness.StartServer(t, harness.WithEnv("CTXFLOW_AUTH_METHODS", "password"), harness.WithoutEnv("CTXFLOW_MAIL_TRANSPORT", "CTXFLOW_SMTP_URL"))
	res := harness.Raw(t, s, http.MethodGet, "/api/v1/health", nil, nil)
	if res.Status != http.StatusOK {
		t.Fatalf("health -> %d", res.Status)
	}
	if !regexp.MustCompile(`^\{"status":"ok","db":"ok"`).Match(res.Body) {
		t.Errorf("health body %s", res.Body)
	}
	body := res.Map(t)
	if body["status"] != "ok" || body["db"] != "ok" {
		t.Errorf("health body %v", body)
	}
	if _, ok := body["semconv"]; !ok {
		t.Errorf("health body has no semconv: %v", body)
	}
}

// demoAgentOffWithBadSecret starts a server with a demo agent URL and a missing or too short secret: it starts, warns
// naming the variable, and reports the demo agent as disabled. An empty secret means missing.
func demoAgentOffWithBadSecret(t *testing.T, secret string) {
	cookie := harness.SeedSession(t, harness.SeedTenant(t, "boot-demo"))
	opts := []harness.ServerOption{harness.WithEnv("CTXFLOW_DEMO_AGENT_URL", "https://demo.example.com")}
	if secret != "" {
		opts = append(opts, harness.WithEnv("CTXFLOW_DEMO_AGENT_SECRET", secret))
	}
	s := harness.StartServer(t, opts...)
	out := s.Output()
	if !strings.Contains(out, "CTXFLOW_DEMO_AGENT_SECRET") {
		t.Errorf("output does not name CTXFLOW_DEMO_AGENT_SECRET:\n%s", out)
	}
	if !regexp.MustCompile(`"level":"warn"[^\n]*CTXFLOW_DEMO_AGENT_SECRET`).MatchString(out) {
		t.Errorf("no warn line names CTXFLOW_DEMO_AGENT_SECRET:\n%s", out)
	}
	res := harness.Get(t, s, harness.Credential{Cookie: cookie}, "/api/v1/demo-agent")
	if res.Status != http.StatusOK {
		t.Fatalf("demo-agent -> %d: %s", res.Status, res.Body)
	}
	res.ValidateContract(t)
	if got := res.Map(t)["enabled"]; got != false {
		t.Errorf("demo agent enabled = %v, want false", got)
	}
}
