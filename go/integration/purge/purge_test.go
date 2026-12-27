//go:build integration

// Package purge tests what a delete leaves behind and what a restore brings back: the purge of an environment, the
// restore of an environment, a project or an organization, and the delete of an account, an organization, a project and
// an environment.
package purge

import (
	"net/http"
	"net/url"
	"testing"

	"github.com/google/uuid"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

// suite is a server and a helper to call it as a session.
type suite struct {
	s *harness.Server
}

// call sends a request as the session cookie.
func (f *suite) call(t *testing.T, cookie, method, path string, body any) harness.Resp {
	t.Helper()
	return harness.API(t, f.s, harness.Credential{Cookie: cookie}, method, path, body)
}

// ids lists the id of each item of a list route, as cookie.
func (f *suite) ids(t *testing.T, cookie, path string) []string {
	t.Helper()
	items := harness.OK[[]struct{ ID string }](t, f.call(t, cookie, http.MethodGet, path, nil))
	return harness.Pluck(items, func(i struct{ ID string }) string { return i.ID })
}

// envStatus is the status the environment status route answers with.
func (f *suite) envStatus(t *testing.T, cookie, environmentID string) int {
	t.Helper()
	return f.call(t, cookie, http.MethodGet, "/api/v1/environments/"+environmentID+"/status", nil).Status
}

// ingestText posts one span with an input text, so the environment has span_text rows.
func (f *suite) ingestText(t *testing.T, tenant harness.Tenant, spanID string) {
	t.Helper()
	harness.IngestOK(t, f.s, tenant.Secret, harness.InputTextRequest("purge-it", harness.InputText{SpanID: spanID, Text: "text of " + spanID}))
}

// ingestMessage posts one span with a one-message input list, which is stored as a content.
func (f *suite) ingestMessage(t *testing.T, tenant harness.Tenant, message string) {
	t.Helper()
	harness.IngestOK(t, f.s, tenant.Secret,
		harness.RecentSpan("purge-message", harness.Attribute("gen_ai.input.messages", harness.MessageList(message))))
}

// catalogTotals is what the project-wide catalog counts (with environment empty): the retrievals of its documents and of
// the chunks of the most retrieved source. A deleted environment must not add to either.
type catalogTotals struct{ Documents, Chunks int }

// catalogDocuments and catalogChunks are the pages of the catalog that the totals read.
type (
	catalogDocuments struct {
		Items []struct {
			SourceID  *string
			Retrieved int
		}
	}
	catalogChunks struct{ Items []struct{ Retrieved int } }
)

func (f *suite) catalog(t *testing.T, cookie, projectID, environment string) catalogTotals {
	t.Helper()
	filter := url.Values{}
	if environment != "" {
		filter.Set("environment", environment)
	}
	base := harness.ProjectsPath + "/" + projectID + "/catalog"
	docs := harness.OK[catalogDocuments](t, f.call(t, cookie, http.MethodGet, base+"/documents?"+filter.Encode(), nil))
	var totals catalogTotals
	var top *string
	for _, d := range docs.Items {
		totals.Documents += d.Retrieved
		if top == nil {
			top = d.SourceID
		}
	}
	if top != nil {
		filter.Set("source", *top)
		for _, c := range harness.OK[catalogChunks](t, f.call(t, cookie, http.MethodGet, base+"/chunks?"+filter.Encode(), nil)).Items {
			totals.Chunks += c.Retrieved
		}
	}
	return totals
}

// rowsOf counts the rows of every table that has an environment_id column, for one environment, with the environment
// row itself. The audit is left out: it outlives what it describes (checked apart).
func rowsOf(t *testing.T, environmentID string) map[string]int {
	t.Helper()
	counts := harness.RowsWhere(t, "environment_id", environmentID, "purge_audit")
	// The environment itself has no environment_id: its own row counts as one.
	counts["environment"] = harness.One[int](t, `select count(*)::int from environment where id = $1`, environmentID)
	return counts
}

// counterRowsOf counts the usage_counter rows of one environment.
func counterRowsOf(t *testing.T, environmentID string) int {
	t.Helper()
	return harness.One[int](t, `select count(*)::int from usage_counter where environment_id = $1`, environmentID)
}

// monthSpans is the spans of the current month that GET /api/v1/usage reports for the organization of the session.
func (f *suite) monthSpans(t *testing.T, cookie string) int {
	t.Helper()
	return harness.OK[struct{ Spans int }](t, f.call(t, cookie, http.MethodGet, "/api/v1/usage", nil)).Spans
}

func allZero(counts map[string]int) bool {
	for _, n := range counts {
		if n != 0 {
			return false
		}
	}
	return true
}

// TestEnvironmentPurge checks the delete of an environment with data, from the instant it hides to the purge.
func TestEnvironmentPurge(t *testing.T) {
	f := &suite{s: harness.StartServer(t)}
	t.Run("hides it at once, purges it after the grace period and leaves the others alone", f.purgeAfterGrace)
	t.Run("keeps the app role from writing deleted_at (no grace bypass)", f.noGraceBypass)
}

func (f *suite) purgeAfterGrace(t *testing.T) {
	// E1 and E2 of one project, both with data.
	e1 := harness.IngestFixture(t, f.s, "ctxobs", harness.IngestOptions{})
	e2 := harness.SeedEnvironment(t, e1, "e2")
	harness.IngestFixtureInto(t, f.s, e2, "ctxobs", harness.IngestOptions{})
	f.ingestText(t, e1, "00f067aa0ba902b7")
	f.ingestText(t, e2, "00f067aa0ba902b8")
	// Both environments also hold the same split message, so each has its own stored content.
	message := harness.ChatMessage(t, "user", "a message both environments sent")
	f.ingestMessage(t, e1, message)
	f.ingestMessage(t, e2, message)
	cookie := harness.SeedSession(t, e1)

	e1Before, e2Before := rowsOf(t, e1.EnvironmentID), rowsOf(t, e2.EnvironmentID)
	for _, table := range []string{"evidence_event", "evidence_chain_head", "api_key", "span", "span_document", "span_text", "span_text_content"} {
		if e1Before[table] <= 0 {
			t.Errorf("%s has no rows for the environment before the delete", table)
		}
	}
	// Both environments retrieved the same fixture: the project-wide catalog counts both.
	catalogBoth := f.catalog(t, cookie, e1.ProjectID, "")
	catalogE2 := f.catalog(t, cookie, e1.ProjectID, e2.EnvironmentID)
	if catalogE2.Documents <= 0 || catalogE2.Chunks <= 0 || catalogBoth.Documents <= catalogE2.Documents {
		t.Errorf("catalog of both %+v and of E2 %+v: want E2 with documents and chunks, and both with more documents", catalogBoth, catalogE2)
	}

	// The organization's month usage is what both environments ingested, read before the delete.
	usageBefore := f.monthSpans(t, cookie)
	counterBefore := counterRowsOf(t, e1.EnvironmentID)
	if usageBefore <= 0 || counterBefore <= 0 {
		t.Fatalf("usage %d and counter rows of E1 %d before the delete, want both above 0", usageBefore, counterBefore)
	}

	// Delete E1.
	base := harness.ProjectsPath + "/" + e1.ProjectID + "/environments"
	f.call(t, cookie, http.MethodDelete, base+"/"+e1.EnvironmentID, nil).RequireStatus(t, http.StatusOK)
	// At once: its key stops (401), it is a 404, it is not in the list; E2 is untouched.
	harness.Equal(t, "ingest with the key of E1", harness.PostEmptyExport(t, f.s, e1.Secret), http.StatusUnauthorized)
	harness.Equal(t, "ingest with the key of E2", harness.PostEmptyExport(t, f.s, e2.Secret), http.StatusOK)
	harness.Equal(t, "status of E1", f.envStatus(t, cookie, e1.EnvironmentID), http.StatusNotFound)
	harness.Equal(t, "status of E2", f.envStatus(t, cookie, e2.EnvironmentID), http.StatusOK)
	harness.Equal(t, "environments", f.ids(t, cookie, base), []string{e2.EnvironmentID})
	f.call(t, cookie, http.MethodDelete, base+"/"+e1.EnvironmentID, nil).RequireStatus(t, http.StatusNotFound)
	// Project-wide reads (no ?environment=) no longer count E1 although its rows still exist.
	harness.Equal(t, "catalog", f.catalog(t, cookie, e1.ProjectID, ""), catalogE2)
	// Nothing is deleted yet.
	harness.Equal(t, "rows of E1", rowsOf(t, e1.EnvironmentID), e1Before)

	// Past the grace period (the test sets the time; the 7 days are in the database).
	harness.Exec(t, `update environment set deleted_at = now() - interval '8 days' where id = $1`, e1.EnvironmentID)
	harness.RunTaskUntil(t, f.s, harness.TaskPurgeSweep, func() bool {
		return harness.One[int](t, `select count(*)::int from environment where id = $1`, e1.EnvironmentID) == 0
	}, 0)

	// Every table is empty for E1 but the usage counter, which belongs to the organization: its rows stay and the
	// month usage is the same. E2 is as it was, and the audit says what happened.
	after := rowsOf(t, e1.EnvironmentID)
	harness.Equal(t, "usage_counter rows of E1 after the purge", after["usage_counter"], counterBefore)
	delete(after, "usage_counter")
	if !allZero(after) {
		t.Errorf("rows of E1 after the purge: %v", after)
	}
	harness.Equal(t, "month usage after the purge", f.monthSpans(t, cookie), usageBefore)
	harness.Equal(t, "rows of E2", rowsOf(t, e2.EnvironmentID), e2Before)
	// AC 3: no content of the purged environment is left, and E2 keeps its own, still referenced.
	harness.Equal(t, "contents of E1", harness.StoredContents(t, e1.EnvironmentID), []string{})
	harness.Equal(t, "contents of E2", harness.StoredContents(t, e2.EnvironmentID), []string{message})
	harness.Equal(t, "contents of E2 that no row uses", harness.UnreferencedContents(t, e2.EnvironmentID), 0)
	f.assertPurgeAudit(t, e1, e1Before["evidence_event"], e1Before["span_text_content"])

	// The app role still cannot delete from the ledger.
	err := harness.AppExec(t, e2.TenantID, e2.ProjectID, `delete from evidence_event where environment_id = $1`, e2.EnvironmentID)
	harness.AssertErrorHas(t, "delete from the ledger", err, "permission denied")
	harness.Equal(t, "rows of E2", rowsOf(t, e2.EnvironmentID), e2Before)
}

// assertPurgeAudit checks the audit of a purged environment: the request, the purge steps, who asked and the ledger rows
// and text contents that the steps counted. The contents would also go by cascade with the environment row: the count
// shows that the purge deleted them itself, in its batches.
func (f *suite) assertPurgeAudit(t *testing.T, e harness.Tenant, ledgerRows, contents int) {
	t.Helper()
	audit := harness.PurgeAuditRows(t, harness.AuditFilter{TenantID: e.TenantID, EnvironmentID: e.EnvironmentID})
	harness.Find(t, audit, "the requested audit row", func(a harness.AuditRow) bool { return a.Event == "requested" })
	purged := harness.Select(audit, func(a harness.AuditRow) bool { return a.Event == "purged" })
	harness.First(t, purged, "purged audit rows")
	if last := purged[len(purged)-1]; !last.Complete {
		t.Errorf("the last purged audit row is not complete: %+v", last)
	}
	counted, countedContents := 0, 0
	for _, a := range purged {
		if a.RequestedBy == nil {
			t.Errorf("a purged audit row has no requested_by: %+v", a)
		}
		counted += a.RowCounts["evidence_event"]
		countedContents += a.RowCounts["span_text_content"]
	}
	harness.Equal(t, "ledger rows counted by the purge", counted, ledgerRows)
	harness.Equal(t, "text contents counted by the purge", countedContents, contents)
}

func (f *suite) noGraceBypass(t *testing.T) {
	tenant := harness.IngestFixture(t, f.s, "ctxobs", harness.IngestOptions{})
	// A bare UPDATE (no WHERE) that sets deleted_at fails the WITH CHECK, on both tables; an INSERT with deleted_at set too.
	for _, c := range []struct {
		name, sql string
		args      []any
	}{
		{"update environment", `update environment set deleted_at = now() - interval '30 days'`, nil},
		{"update project", `update project set deleted_at = now() - interval '30 days'`, nil},
		{"insert environment", `insert into environment (id, tenant_id, project_id, name, slug, deleted_at)
			values ($1, $2, $3, 'x', 'x', now() - interval '30 days')`, []any{"env-bypass-" + tenant.EnvironmentID, tenant.TenantID, tenant.ProjectID}},
		{"insert project", `insert into project (id, tenant_id, name, slug, deleted_at)
			values ($1, $2, 'x', 'x', now() - interval '30 days')`, []any{"prj-bypass-" + tenant.ProjectID, tenant.TenantID}},
	} {
		harness.AssertErrorHas(t, c.name, harness.AppExec(t, tenant.TenantID, tenant.ProjectID, c.sql, c.args...), "row-level security")
	}
	harness.Equal(t, "deleted rows", harness.One[int](t, `select count(*)::int from (
		select 1 from environment where tenant_id = $1 and deleted_at is not null
		union all
		select 1 from project where tenant_id = $1 and deleted_at is not null) x`, tenant.TenantID), 0)
}

// markPurgeStarted leaves what purge_step leaves when it has deleted something: a purged row of the scope. The row of an
// organization has no project; environmentID is empty for a row of no environment.
func markPurgeStarted(t *testing.T, scope string, tenant harness.Tenant, environmentID string) {
	t.Helper()
	var project, environment *string
	if scope != "organization" {
		project = &tenant.ProjectID
	}
	if environmentID != "" {
		environment = &environmentID
	}
	harness.Exec(t, `insert into purge_audit (id, event, scope, tenant_id, project_id, environment_id, purged_at, row_counts)
		values ($1, 'purged', $2, $3, $4, $5, now(), '{"evidence_event": 1}'::jsonb)`,
		"pa-"+uuid.NewString(), scope, tenant.TenantID, project, environment)
}
