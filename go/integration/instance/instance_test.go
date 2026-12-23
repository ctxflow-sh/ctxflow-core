//go:build integration

// Package instance tests the reads of the instance: health, ingest health, legal links, sign-in methods, rebuild
// status, usage, the OpenAPI document, the third-party notices and the instance-level reads of a project (retention
// settings, pending erasures).
package instance

import (
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

// noticesText is the file the notices server serves.
const noticesText = "Third-party notices of the instance test\nline two\n"

// suite is what the cases of TestInstance share.
type suite struct {
	// s is the default server: no instance admin, no legal links, ingest health off.
	s *harness.Server
	// adminServer lists the owner of organization A as the instance admin.
	adminServer, legalServer, noticesServer *harness.Server
	w                                       *harness.World
}

// ingestBody is the body of GET /health/ingest.
type ingestBody struct {
	Status          string   `json:"status"`
	Stale           bool     `json:"stale"`
	AgeSeconds      *float64 `json:"ageSeconds"`
	StaleAfterHours *float64 `json:"staleAfterHours"`
}

// usageBody is the body of GET /usage.
type usageBody struct {
	Month   string `json:"month"`
	Spans   int    `json:"spans"`
	Quota   *int   `json:"quota"`
	HardCap *int   `json:"hardCap"`
	Metered bool   `json:"metered"`
	WarnAt  *int   `json:"warnAt"`
	// ResetsAt is when the monthly counter resets.
	ResetsAt string `json:"resetsAt"`
	Exports  struct {
		Used     int    `json:"used"`
		Limit    *int   `json:"limit"`
		ResetsAt string `json:"resetsAt"`
	} `json:"exports"`
}

func TestInstance(t *testing.T) {
	f := &suite{s: harness.StartServer(t)}
	f.w = harness.SeedWorld(t, f.s)
	ownerEmail := harness.One[string](t, `select email from "user" where id = $1`, f.w.A.UserIDs[harness.RoleOwner])
	f.adminServer = harness.StartServer(t, harness.WithEnv("CTXFLOW_INSTANCE_ADMINS", ownerEmail))
	f.legalServer = harness.StartServer(t, legalEnv()...)
	noticesFile := filepath.Join(t.TempDir(), "notices.txt")
	if err := os.WriteFile(noticesFile, []byte(noticesText), 0o600); err != nil {
		t.Fatal(err)
	}
	f.noticesServer = harness.StartServer(t, harness.WithEnv("CTXFLOW_NOTICES_FILE", noticesFile))

	t.Run("health (contract getHealth, public)", func(t *testing.T) {
		t.Run("answers 200 {status ok, db ok, semconv} with no credential and writes nothing", f.health)
	})
	t.Run("ingest health (contract getIngestHealth)", func(t *testing.T) {
		t.Run("is 200 off while CTXFLOW_INGEST_STALE_HOURS is unset", f.ingestHealthOff)
		t.Run("lifecycle on an instance with an empty ledger: empty, then fresh after an ingest, then stale past the threshold; rebuild stays at zero", f.ingestHealthLifecycle)
		t.Run("does not boot with an invalid CTXFLOW_INGEST_STALE_HOURS", f.invalidStaleHours)
	})
	t.Run("legal links (contract getLegalLinks)", func(t *testing.T) {
		t.Run("is null while no terms URL is configured", f.legalNull)
		t.Run("returns the configured terms, privacy and version", f.legalConfigured)
	})
	t.Run("sign-in methods (contract getAuthProviders)", func(t *testing.T) {
		t.Run("reports magic link and mail on, password and OAuth off, and who may set up", f.authProviders)
	})
	t.Run("rebuild status (contract getRebuildStatus, instance admin only)", f.rebuild)
	t.Run("usage (contract getUsage)", func(t *testing.T) {
		t.Run("lifecycle: an accepted span raises this month's count of that org only, as the counter row says", f.usageLifecycle)
		t.Run("reads 200 for every management credential of the org (viewer cookie to personal token)", f.usageEveryCredential)
		t.Run("answers 401 for the ingest key and for no credential", f.usageUnauthorized)
	})
	t.Run("OpenAPI document and third-party notices", func(t *testing.T) {
		t.Run("serves the public OpenAPI document with the public procedures only", f.openAPIDocument)
		t.Run("serves the notices file named by CTXFLOW_NOTICES_FILE as text", f.notices)
	})
}

// legalEnv configures the terms and privacy links and the terms version.
func legalEnv() []harness.ServerOption {
	return []harness.ServerOption{
		harness.WithEnv("CTXFLOW_LEGAL_TERMS_URL", "https://example.test/terms"),
		harness.WithEnv("CTXFLOW_LEGAL_PRIVACY_URL", "https://example.test/privacy"),
		harness.WithEnv("CTXFLOW_LEGAL_TERMS_VERSION", "2026-01"),
	}
}

// get is an unauthenticated GET.
func get(t *testing.T, s *harness.Server, route string) harness.Resp {
	t.Helper()
	return harness.Raw(t, s, http.MethodGet, route, nil, nil)
}

// utcMonth is the current month as the usage counters write it.
func utcMonth() string { return time.Now().UTC().Format("2006-01") }

// oneSpan is an OTLP request with one span with the label, carrying a source id.
func oneSpan(label int) map[string]any {
	return harness.SimpleTraceBody("ingest", label, harness.Attribute("ctxflow.source_id", "doc-1"))
}

func (f *suite) health(t *testing.T) {
	before := harness.SnapshotTenant(t, f.w.A.Tenant.TenantID)
	r := get(t, f.s, "/api/v1/health").RequireStatus(t, http.StatusOK)
	r.ValidateContract(t)
	body := r.Map(t)
	harness.Equal(t, "health", [2]any{body["status"], body["db"]}, [2]any{"ok", "ok"})
	if s, _ := body["semconv"].(string); s == "" {
		t.Errorf("health without a semconv version: %s", r.Body)
	}
	harness.AssertUnchanged(t, f.w.A.Tenant.TenantID, before)
}

func (f *suite) ingestHealthOff(t *testing.T) {
	r := get(t, f.s, "/api/v1/health/ingest").RequireStatus(t, http.StatusOK)
	r.ValidateContract(t)
	harness.Equal(t, "ingest health", harness.Decode[ingestBody](t, r), ingestBody{Status: "off"})
}

// instanceAdminServer starts a server on the database of an empty instance with the email as its instance admin.
func instanceAdminServer(t *testing.T, appURL, email, staleHours string) *harness.Server {
	t.Helper()
	return harness.StartServer(t, harness.WithDatabaseURL(appURL), harness.WithEnv("CTXFLOW_INSTANCE_ADMINS", email),
		harness.WithEnv("CTXFLOW_INGEST_STALE_HOURS", staleHours))
}

func (f *suite) ingestHealthLifecycle(t *testing.T) {
	// A fresh instance has no ledger event: this one is a copy of the migrated template.
	empty := harness.NewEmptyInstance(t)
	db := empty.Pool(t)
	email := fmt.Sprintf("instance-admin-%s@example.test", uuid.NewString())
	tenant := harness.SeedTenantOn(t, db, "instance-empty")
	cookie := harness.SeedMemberOn(t, db, tenant, harness.MemberOpts{Role: harness.RoleOwner, Email: email}).Cookie
	emptyServer := instanceAdminServer(t, empty.AppURL, email, "24")
	// A threshold of 3.6 microseconds: any event is older than that.
	staleServer := instanceAdminServer(t, empty.AppURL, email, "0.000000001")
	assertRebuildIdle := func() {
		t.Helper()
		r := harness.Get(t, emptyServer, harness.Credential{Cookie: cookie}, "/api/v1/rebuild").RequireStatus(t, http.StatusOK)
		r.ValidateContract(t)
		harness.Equal(t, "rebuild status", r.Map(t), map[string]any{"pending": float64(0), "capped": false})
	}
	harness.Equal(t, "events of the empty instance", harness.OneOn[int](t, db, `select count(*)::int from evidence_event`), 0)

	none := get(t, emptyServer, "/api/v1/health/ingest").RequireStatus(t, http.StatusOK)
	none.ValidateContract(t)
	harness.Equal(t, "ingest health of an empty ledger", harness.Decode[ingestBody](t, none), ingestBody{Status: "empty", StaleAfterHours: new(24.0)})
	assertRebuildIdle()

	harness.PostTraces(t, emptyServer, tenant.Secret, oneSpan(0x1001)).RequireStatus(t, http.StatusOK)
	fresh := get(t, emptyServer, "/api/v1/health/ingest").RequireStatus(t, http.StatusOK)
	fresh.ValidateContract(t)
	body := harness.Decode[ingestBody](t, fresh)
	harness.Equal(t, "ingest health after an ingest", [3]any{body.Status, body.Stale, body.StaleAfterHours}, [3]any{"fresh", false, new(24.0)})
	if body.AgeSeconds == nil || *body.AgeSeconds >= 600 {
		t.Errorf("ageSeconds = %v, want under 600", body.AgeSeconds)
	}
	assertRebuildIdle()

	stale := get(t, staleServer, "/api/v1/health/ingest")
	refusal := harness.AssertCode(t, stale, http.StatusServiceUnavailable, "INGEST_STALE")
	stale.ValidateContract(t)
	harness.Equal(t, "stale data", [3]any{refusal.Data["status"], refusal.Data["stale"], refusal.Data["staleAfterHours"]}, [3]any{"stale", true, 1e-9})
	if refusal.Data["ageSeconds"] == nil {
		t.Error("the stale refusal has no ageSeconds")
	}
}

func (f *suite) invalidStaleHours(t *testing.T) {
	got := harness.StartRefused(t, harness.WithEnv("CTXFLOW_INGEST_STALE_HOURS", "not-a-number"))
	if got.Code <= 0 {
		t.Errorf("exit code %d, want a non-zero exit", got.Code)
	}
	if !strings.Contains(got.Output, "CTXFLOW_INGEST_STALE_HOURS must be") {
		t.Errorf("output does not explain the variable:\n%s", got.Output)
	}
}

func (f *suite) legalNull(t *testing.T) { assertLegalNull(t, f.s) }

func (f *suite) legalConfigured(t *testing.T) { assertLegalLinks(t, f.legalServer) }

// assertLegalNull checks that the server has no legal links to show (no terms URL is configured).
func assertLegalNull(t *testing.T, s *harness.Server) {
	t.Helper()
	r := get(t, s, "/api/v1/legal").RequireStatus(t, http.StatusOK)
	r.ValidateContract(t)
	harness.Equal(t, "body", strings.TrimSpace(string(r.Body)), "null")
}

// assertLegalLinks checks the links and the version that legalEnv configures.
func assertLegalLinks(t *testing.T, s *harness.Server) {
	t.Helper()
	r := get(t, s, "/api/v1/legal").RequireStatus(t, http.StatusOK)
	r.ValidateContract(t)
	harness.Equal(t, "legal links", r.Map(t), map[string]any{
		"termsUrl": "https://example.test/terms", "privacyUrl": "https://example.test/privacy", "termsVersion": "2026-01",
	})
}

func (f *suite) authProviders(t *testing.T) {
	plain := get(t, f.s, "/api/v1/auth-providers").RequireStatus(t, http.StatusOK)
	plain.ValidateContract(t)
	harness.Equal(t, "sign-in methods", plain.Map(t), map[string]any{
		"password": false, "setupOpen": false, "setupAdminConfigured": false, "magicLink": true, "mail": true, "passwordReset": false,
		"signupOpen": false, "passwordSignup": false, "google": false, "github": false, "baseUrl": f.s.BaseURL,
	})
	configured := get(t, f.adminServer, "/api/v1/auth-providers").RequireStatus(t, http.StatusOK)
	configured.ValidateContract(t)
	harness.Equal(t, "setupAdminConfigured", configured.Map(t)["setupAdminConfigured"], any(true))
}

func (f *suite) rebuild(t *testing.T) {
	for _, c := range []struct {
		name   string
		server *harness.Server
		role   harness.Role
	}{
		{"owner when no admin is listed", f.s, harness.RoleOwner},
		{"admin of the org, not listed as instance admin", f.adminServer, harness.RoleAdmin},
		{"member of the org, not listed as instance admin", f.adminServer, harness.RoleMember},
		{"viewer of the org, not listed as instance admin", f.adminServer, harness.RoleViewer},
	} {
		t.Run(c.name+": 403 FORBIDDEN, nothing changed", func(t *testing.T) {
			a, b := f.w.A.Tenant.TenantID, f.w.B.Tenant.TenantID
			aBefore, bBefore := harness.SnapshotTenant(t, a), harness.SnapshotTenant(t, b)
			harness.AssertCode(t, harness.Get(t, c.server, f.w.A.As(c.role), "/api/v1/rebuild"), http.StatusForbidden, "FORBIDDEN")
			harness.AssertUnchanged(t, a, aBefore)
			harness.AssertUnchanged(t, b, bBefore)
		})
	}
	t.Run("answers 401 UNAUTHORIZED with no session", func(t *testing.T) {
		harness.AssertCode(t, get(t, f.adminServer, "/api/v1/rebuild"), http.StatusUnauthorized, "UNAUTHORIZED")
	})
}

// readUsage reads the usage of an organization as its viewer.
func (f *suite) readUsage(t *testing.T, org harness.WorldOrg) usageBody {
	t.Helper()
	r := harness.Get(t, f.s, org.As(harness.RoleViewer), "/api/v1/usage").RequireStatus(t, http.StatusOK)
	r.ValidateContract(t)
	return harness.Decode[usageBody](t, r)
}

func (f *suite) usageLifecycle(t *testing.T) {
	a, b := f.w.A, f.w.B
	beforeA, beforeB := f.readUsage(t, a), f.readUsage(t, b)
	harness.Equal(t, "month", beforeA.Month, utcMonth())
	harness.Equal(t, "limits", [3]any{beforeA.Quota, beforeA.HardCap, beforeA.Exports.Limit}, [3]any{(*int)(nil), (*int)(nil), (*int)(nil)})
	// No license, no quota: not metered and nothing to warn about.
	harness.Equal(t, "signal", [2]any{beforeA.Metered, beforeA.WarnAt}, [2]any{false, (*int)(nil)})
	harness.Equal(t, "exports used", beforeA.Exports.Used, 0)
	resets := harness.ParseTime(t, beforeA.ResetsAt)
	exportsReset := harness.ParseTime(t, beforeA.Exports.ResetsAt)
	if !resets.After(time.Now()) || !exportsReset.After(time.Now()) || exportsReset.After(resets) {
		t.Errorf("resetsAt %v and exports resetsAt %v are not in the future, exports first", resets, exportsReset)
	}

	harness.PostTraces(t, f.s, a.IngestKey, oneSpan(0x2001)).RequireStatus(t, http.StatusOK)

	afterA := f.readUsage(t, a)
	harness.Equal(t, "spans of A", afterA.Spans, beforeA.Spans+1)
	harness.Equal(t, "usage of B", f.readUsage(t, b), beforeB)
	counted := harness.One[int](t, `select sum(spans)::int from usage_counter where tenant_id = $1 and month = $2::date`, a.Tenant.TenantID, utcMonth()+"-01")
	harness.Equal(t, "usage_counter spans", counted, afterA.Spans)
}

func (f *suite) usageEveryCredential(t *testing.T) {
	for _, c := range harness.APICredentials(f.w.A) {
		r := harness.Get(t, f.s, c.Credential, "/api/v1/usage")
		if r.Status != http.StatusOK {
			t.Errorf("%s: status %d, want 200: %s", c.Name, r.Status, r.Body)
			continue
		}
		r.ValidateContract(t)
	}
}

func (f *suite) usageUnauthorized(t *testing.T) {
	harness.Equal(t, "status with the ingest key", harness.Get(t, f.s, harness.Credential{Bearer: f.w.A.IngestKey}, "/api/v1/usage").Status, http.StatusUnauthorized)
	harness.AssertCode(t, get(t, f.s, "/api/v1/usage"), http.StatusUnauthorized, "UNAUTHORIZED")
}

func (f *suite) openAPIDocument(t *testing.T) {
	r := get(t, f.s, "/api/v1/openapi.json").RequireStatus(t, http.StatusOK)
	if !r.IsJSON() {
		t.Errorf("content-type %q is not JSON", r.Header.Get("Content-Type"))
	}
	doc := harness.Decode[struct {
		OpenAPI string         `json:"openapi"`
		Paths   map[string]any `json:"paths"`
	}](t, r)
	if !strings.HasPrefix(doc.OpenAPI, "3.") {
		t.Errorf("openapi version %q", doc.OpenAPI)
	}
	has := func(suffix string) bool {
		for p := range doc.Paths {
			if strings.HasSuffix(p, suffix) {
				return true
			}
		}
		return false
	}
	// `usage` and `health` are `audience: public`; license, legal and rebuild are internal.
	for _, public := range []string{"/usage", "/health"} {
		if !has(public) {
			t.Errorf("the public document lacks %s", public)
		}
	}
	for _, internal := range []string{"/license", "/legal", "/rebuild", "/entitlements"} {
		if has(internal) {
			t.Errorf("the public document holds the internal %s", internal)
		}
	}
}

func (f *suite) notices(t *testing.T) {
	r := get(t, f.noticesServer, "/third-party-notices.txt").RequireStatus(t, http.StatusOK)
	if got := r.Header.Get("Content-Type"); !strings.Contains(got, "text/plain") {
		t.Errorf("content-type %q", got)
	}
	harness.Equal(t, "body", string(r.Body), noticesText)
}
