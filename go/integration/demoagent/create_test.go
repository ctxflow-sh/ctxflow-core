//go:build integration

package demoagent

import (
	"net/http"
	neturl "net/url"
	"slices"
	"testing"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

// createdBody is the answer of the create route.
type createdBody struct {
	Project       harness.Project `json:"project"`
	EnvironmentID string          `json:"environmentId"`
	SampleSpans   int             `json:"sampleSpans"`
}

// envRow is an environment of a project, as the database holds it.
type envRow struct {
	ID                  string `db:"id"`
	Name                string `db:"name"`
	Slug                string `db:"slug"`
	LedgerRetentionDays *int   `db:"ledger_retention_days"`
}

// spanPage is a page of the spans of an environment: the end of each span.
type spanPage struct {
	Items []struct {
		EndedAt *string `json:"endedAt"`
	} `json:"items"`
	NextCursor *string `json:"nextCursor"`
}

// freshOrg is an organization of its own (no demo project yet) and its owner.
func freshOrg(t *testing.T, label string) (harness.Tenant, harness.Credential) {
	t.Helper()
	tenant, cookie := harness.SeedOwnedTenant(t, label)
	return tenant, harness.Credential{Cookie: cookie}
}

// devSpanEnds is the end of every span of an environment, read through the API (default window: the last 24 h of reception).
func (f *suite) devSpanEnds(t *testing.T, cred harness.Credential, environmentID string) []time.Time {
	t.Helper()
	var ends []time.Time
	path := "/api/v1/environments/" + environmentID + "/spans?limit=100"
	for cursor := (*string)(nil); ; {
		url := path
		if cursor != nil {
			url += "&cursor=" + neturl.QueryEscape(*cursor)
		}
		page := harness.OK[spanPage](t, harness.Get(t, f.on, cred, url))
		for _, span := range page.Items {
			if span.EndedAt != nil {
				ends = append(ends, harness.ParseTime(t, *span.EndedAt))
			}
		}
		if cursor = page.NextCursor; cursor == nil {
			return ends
		}
	}
}

// create calls the create route as cred.
func (f *suite) create(t *testing.T) {
	f.denied(t, createPath, " and nothing changes", []deniedRow{
		{"cookie:member", 403, "FORBIDDEN"},
		{"cookie:viewer", 403, "FORBIDDEN"},
		{"service-key:admin", 403, "FORBIDDEN"},
		{"personal-token:owner", 403, "FORBIDDEN"},
		{"ingest-key", 401, "UNAUTHORIZED"},
	}, false)
	t.Run("answers 404 NOT_FOUND when the demo agent is not configured, before any write", f.createOff)
	t.Run("creates the project with its three environments and sample spans, once per organization", f.createOnce)
	t.Run("shifts the sample spans by whole days so that the last one ends at least 60 s and less than 24 h + 60 s before the call", f.sampleWindow)
	t.Run("lets an admin create it, and takes the next free name when demo-agent is in use", f.createAsAdmin)
}

func (f *suite) createOff(t *testing.T) {
	tenant, owner := freshOrg(t, "demo-off")
	before := harness.SnapshotTenant(t, tenant.TenantID)
	harness.AssertCode(t, harness.API(t, f.off, owner, http.MethodPost, createPath, map[string]any{}), http.StatusNotFound, "NOT_FOUND")
	harness.AssertUnchanged(t, tenant.TenantID, before)
}

func (f *suite) createOnce(t *testing.T) {
	tenant, owner := freshOrg(t, "demo-create")
	// A standard project made through the API: the oracle of the default retentions.
	std := harness.CreateProject(t, f.on, owner, "standard")
	stdEnvs := harness.Rows[envRow](t, `select id, name, slug, ledger_retention_days from environment where project_id = $1`, std.ID)
	beforeA, beforeB := harness.SnapshotTenant(t, tenant.TenantID), harness.SnapshotTenant(t, f.w.B.Tenant.TenantID)
	keysBefore := harness.Rows[string](t, `select id from api_key where tenant_id = $1 order by id`, tenant.TenantID)
	credentialsBefore := harness.Rows[string](t, `select id from apikey where reference_id = $1 order by id`, tenant.TenantID)

	created := harness.OK[createdBody](t, harness.API(t, f.on, owner, http.MethodPost, createPath, map[string]any{}))
	p := created.Project
	harness.Equal(t, "project", [5]any{p.TenantID, p.Name, p.Kind, p.DeletedAt, p.TextRetentionDays},
		[5]any{tenant.TenantID, "demo-agent", "demo", (*string)(nil), std.TextRetentionDays})
	if created.SampleSpans <= 0 {
		t.Errorf("sampleSpans %d, want more than 0", created.SampleSpans)
	}

	// Database: the project, its environments, the sample data in Development only.
	row := harness.One[struct {
		Name, Slug, Kind  string
		TextRetentionDays int `db:"text_retention_days"`
	}](t, `select name, slug, kind, text_retention_days from project where id = $1`, p.ID)
	harness.Equal(t, "project row", [4]any{row.Name, row.Slug, row.Kind, row.TextRetentionDays}, [4]any{"demo-agent", p.Slug, "demo", std.TextRetentionDays})
	envs := harness.Rows[envRow](t, `select id, name, slug, ledger_retention_days from environment where project_id = $1 order by created_at`, p.ID)
	harness.Equal(t, "environments", harness.Pluck(envs, func(e envRow) [2]string { return [2]string{e.Name, e.Slug} }),
		[][2]string{{"Development", "dev"}, {"Staging", "staging"}, {"Production", "prod"}})
	for _, env := range envs {
		same := harness.Find(t, stdEnvs, "the environment "+env.Slug+" of the standard project", func(e envRow) bool { return e.Slug == env.Slug })
		harness.Equal(t, "ledger retention of "+env.Slug, env.LedgerRetentionDays, same.LedgerRetentionDays)
	}
	harness.Equal(t, "development", harness.First(t, envs, "environments").ID, created.EnvironmentID)
	harness.Equal(t, "span events of development",
		harness.One[int](t, `select count(*)::int from evidence_event where environment_id = $1 and kind = 'span'`, created.EnvironmentID), created.SampleSpans)
	harness.Equal(t, "events of the other environments",
		harness.One[int](t, `select count(*)::int from evidence_event where project_id = $1 and environment_id <> $2`, p.ID, created.EnvironmentID), 0)

	// Must not change: no key of any kind, nothing of the organization row, nothing of B.
	harness.Equal(t, "ingest keys", harness.Rows[string](t, `select id from api_key where tenant_id = $1 order by id`, tenant.TenantID), keysBefore)
	harness.Equal(t, "credentials", harness.Rows[string](t, `select id from apikey where reference_id = $1 order by id`, tenant.TenantID), credentialsBefore)
	afterA := harness.SnapshotTenant(t, tenant.TenantID)
	for _, table := range []string{"api_key", "apikey", "organization"} {
		harness.Equal(t, table, afterA[table], beforeA[table])
	}
	harness.AssertUnchanged(t, f.w.B.Tenant.TenantID, beforeB)

	// Read back: the project, its environments and the sample spans of Development.
	projects := harness.OK[[]harness.Project](t, harness.Get(t, f.on, owner, harness.ProjectsPath))
	harness.Equal(t, "the project listed", harness.Find(t, projects, "the demo project", func(x harness.Project) bool { return x.ID == p.ID }), p)
	harness.Equal(t, "projects", len(projects), 3)
	listed := harness.OK[[]struct{ ID string }](t, harness.Get(t, f.on, owner, harness.ProjectsPath+"/"+p.ID+"/environments"))
	harness.Equal(t, "environments listed", slices.Sorted(slices.Values(harness.Pluck(listed, func(e struct{ ID string }) string { return e.ID }))),
		slices.Sorted(slices.Values(harness.Pluck(envs, func(e envRow) string { return e.ID }))))
	harness.Equal(t, "sample spans", len(f.devSpanEnds(t, owner, created.EnvironmentID)), created.SampleSpans)

	// A second create is a CONFLICT and persists nothing.
	before := harness.SnapshotTenant(t, tenant.TenantID)
	harness.AssertCode(t, harness.API(t, f.on, owner, http.MethodPost, createPath, map[string]any{}), http.StatusConflict, "CONFLICT")
	harness.AssertUnchanged(t, tenant.TenantID, before)
}

func (f *suite) sampleWindow(t *testing.T) {
	tenant, owner := freshOrg(t, "demo-window")
	callStart := time.Now()
	res := harness.API(t, f.on, owner, http.MethodPost, createPath, map[string]any{})
	callEnd := time.Now()
	created := harness.OK[createdBody](t, res)
	ends := f.devSpanEnds(t, owner, created.EnvironmentID)
	if len(ends) == 0 {
		t.Fatal("no sample span with an end")
	}
	last := slices.MaxFunc(ends, func(a, b time.Time) int { return a.Compare(b) })
	if last.After(callEnd.Add(-60 * time.Second)) {
		t.Errorf("the last span ends at %s, later than 60 s before the call ended (%s)", last, callEnd)
	}
	if !last.After(callStart.Add(-24*time.Hour - 60*time.Second)) {
		t.Errorf("the last span ends at %s, not within 24 h + 60 s before the call started (%s)", last, callStart)
	}
	harness.Equal(t, "tenant", created.Project.TenantID, tenant.TenantID)
}

func (f *suite) createAsAdmin(t *testing.T) {
	b := f.w.B
	harness.CreateProject(t, f.on, b.As(harness.RoleOwner), "demo-agent")
	created := harness.OK[createdBody](t, harness.API(t, f.on, b.As(harness.RoleAdmin), http.MethodPost, createPath, map[string]any{}))
	harness.Equal(t, "project", [2]string{created.Project.Name, created.Project.Kind}, [2]string{"demo-agent-2", "demo"})
	kinds := harness.Rows[string](t, `select kind from project where tenant_id = $1 order by name`, b.Tenant.TenantID)
	harness.Equal(t, "kinds", slices.Sorted(slices.Values(kinds)), []string{"demo", "standard", "standard"})
}
