//go:build integration

// Package jobclaim tests the background jobs that activity starts: an authenticated request or an OTLP ingest claims a
// due task and runs it, a task that ran lately is not run again, and a text past its retention reads as expired before
// any sweep ran.
package jobclaim

import (
	"fmt"
	"net/http"
	"testing"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

// tasks are the background jobs a request may claim.
var tasks = []string{"text:sweep", "purge:sweep", "ledger:sweep", "auth:sweep"}

type suite struct {
	s *harness.Server
}

func TestJobTrigger(t *testing.T) {
	f := &suite{s: harness.StartServer(t)}
	t.Run("job trigger: sweeps started by activity", func(t *testing.T) {
		t.Run("an authenticated request claims a due task and runs it (AC-3)", f.requestClaims)
		t.Run("an OTLP ingest request claims a due task and runs it (AC-4)", f.ingestClaims)
		t.Run("within an hour of a run, requests do not run the task again (AC-5)", f.recentRunNotRepeated)
	})
	t.Run("text retention at read time", func(t *testing.T) {
		t.Run("a text past its retention reads expired before any sweep (AC-8)", f.expiredAtRead)
	})
}

// setJobRuns sets started_at of every task to ago (a Postgres interval) before now.
func setJobRuns(t *testing.T, ago string) {
	t.Helper()
	harness.Exec(t, `update job_run set started_at = now() - $1::interval where name = any($2)`, ago, tasks)
}

// ageOf is the age in seconds of the last run of the task.
func ageOf(t *testing.T, name string) float64 {
	t.Helper()
	return harness.One[float64](t, `select extract(epoch from now() - started_at)::float8 from job_run where name = $1`, name)
}

// waitFor polls check until it holds or 20 s pass.
func waitFor(check func() bool) bool {
	for deadline := time.Now().Add(20 * time.Second); time.Now().Before(deadline); time.Sleep(250 * time.Millisecond) {
		if check() {
			return true
		}
	}
	return check()
}

// ingestText posts one root span with an input text, so the environment has a span_text row, and returns its trace id.
func (f *suite) ingestText(t *testing.T, tenant harness.Tenant, label int) string {
	t.Helper()
	body := harness.SimpleTraceBody("trigger-it", label, harness.Attribute("input.value", fmt.Sprintf("text of %d", label)))
	harness.PostTraces(t, f.s, tenant.Secret, body).RequireStatus(t, http.StatusOK)
	return harness.TraceOf(label)
}

// patchRetention sets the text retention of the project to one day as cred.
func (f *suite) patchRetention(t *testing.T, tenant harness.Tenant, cred harness.Credential) {
	t.Helper()
	harness.API(t, f.s, cred, http.MethodPatch, harness.ProjectsPath+"/"+tenant.ProjectID+"/settings", map[string]any{"textRetentionDays": 1}).RequireStatus(t, http.StatusOK)
}

// retentionTenant is a tenant with a text retention of one day, and the cookie of its owner.
func (f *suite) retentionTenant(t *testing.T) (harness.Tenant, harness.Credential) {
	t.Helper()
	tenant := harness.SeedTenant(t, "trigger")
	cred := harness.Credential{Cookie: harness.SeedSession(t, tenant)}
	f.patchRetention(t, tenant, cred)
	return tenant, cred
}

// liveTexts is the number of texts of the trace that still hold a value.
func liveTexts(t *testing.T, tenant harness.Tenant, traceID string) int {
	t.Helper()
	return harness.One[int](t, `select count(*)::int from span_text where tenant_id = $1 and trace_id = $2 and value is not null`, tenant.TenantID, traceID)
}

// expireTexts makes the texts of the trace older than the one-day retention.
func expireTexts(t *testing.T, tenant harness.Tenant, traceID string) {
	t.Helper()
	harness.Exec(t, `update span_text set received_at = now() - interval '2 days' where tenant_id = $1 and trace_id = $2`, tenant.TenantID, traceID)
}

func (f *suite) requestClaims(t *testing.T) {
	setJobRuns(t, "1 minute") // no setup request may claim
	tenant, cred := f.retentionTenant(t)
	traceID := f.ingestText(t, tenant, 0xa3)
	if liveTexts(t, tenant, traceID) == 0 {
		t.Fatal("the ingest stored no text")
	}
	expireTexts(t, tenant, traceID)
	setJobRuns(t, "2 hours")

	f.patchRetention(t, tenant, cred)

	if !waitFor(func() bool { return liveTexts(t, tenant, traceID) == 0 }) {
		t.Error("the due text sweep did not run")
	}
	if age := ageOf(t, "text:sweep"); age >= 60 {
		t.Errorf("text:sweep ran %v s ago, want under 60", age)
	}
}

func (f *suite) ingestClaims(t *testing.T) {
	setJobRuns(t, "1 minute") // no setup request may claim
	tenant, _ := f.retentionTenant(t)
	traceID := f.ingestText(t, tenant, 0xa4)
	expireTexts(t, tenant, traceID)
	setJobRuns(t, "2 hours")

	f.ingestText(t, tenant, 0xa5)

	if !waitFor(func() bool { return liveTexts(t, tenant, traceID) == 0 }) {
		t.Error("the due text sweep did not run")
	}
	if age := ageOf(t, "text:sweep"); age >= 60 {
		t.Errorf("text:sweep ran %v s ago, want under 60", age)
	}
}

// jobRun is a row of job_run.
type jobRun struct {
	Name      string    `db:"name"`
	StartedAt time.Time `db:"started_at"`
}

func jobRuns(t *testing.T) []jobRun {
	t.Helper()
	return harness.Rows[jobRun](t, `select name, started_at from job_run where name = any($1) order by name`, tasks)
}

func (f *suite) recentRunNotRepeated(t *testing.T) {
	setJobRuns(t, "1 minute") // no setup request may claim
	tenant, cred := f.retentionTenant(t)
	traceID := f.ingestText(t, tenant, 0xa6)
	expireTexts(t, tenant, traceID)
	setJobRuns(t, "10 minutes")
	before := jobRuns(t)

	for range 3 {
		f.patchRetention(t, tenant, cred)
	}
	f.ingestText(t, tenant, 0xa7)
	time.Sleep(5 * time.Second)

	harness.AssertEqual(t, jobRuns(t), before, "job runs")
	if liveTexts(t, tenant, traceID) == 0 {
		t.Error("the text was swept although the task ran lately")
	}
}

// addTexts is a transform of an ingested fixture: the root spans get an input and an output text.
func addTexts(body any) {
	request, _ := body.(map[string]any)
	for _, rs := range objects(request["resourceSpans"]) {
		for _, ss := range objects(rs["scopeSpans"]) {
			for _, span := range objects(ss["spans"]) {
				if parent, _ := span["parentSpanId"].(string); parent == "" {
					attrs, _ := span["attributes"].([]any)
					span["attributes"] = append(attrs, harness.Attribute("input.value", "the question"), harness.Attribute("output.value", "the answer"))
				}
			}
		}
	}
}

// objects is the JSON objects of a decoded JSON array.
func objects(v any) []map[string]any {
	var out []map[string]any
	items, _ := v.([]any)
	for _, item := range items {
		if m, ok := item.(map[string]any); ok {
			out = append(out, m)
		}
	}
	return out
}

// turnText is the body of GET .../turns/{ref}/text.
type turnText struct {
	Prompt, Answer struct {
		State string  `json:"state"`
		Text  *string `json:"text"`
	}
}

func (f *suite) expiredAtRead(t *testing.T) {
	setJobRuns(t, "1 minute") // no setup request may claim
	tenant := harness.IngestFixture(t, f.s, "ctxobs", harness.IngestOptions{Transform: addTexts})
	cred := harness.Credential{Cookie: harness.SeedSession(t, tenant)}
	f.patchRetention(t, tenant, cred)

	ref := harness.One[string](t, `select t.trace_id || '-' || t.span_id from span t
		where t.tenant_id = $1 and t.turn_kind = 'agent' order by t.started_at limit 1`, tenant.TenantID)
	url := "/api/v1/environments/" + tenant.EnvironmentID + "/turns/" + ref + "/text"
	read := func() turnText {
		r := harness.Get(t, f.s, cred, url).RequireStatus(t, http.StatusOK)
		r.ValidateContract(t)
		return harness.Decode[turnText](t, r)
	}

	// No sweep may run during the read: every task counts as just run.
	setJobRuns(t, "1 minute")
	harness.AssertEqual(t, read().Prompt.State, "stored", "prompt state")

	harness.Exec(t, `update span_text set received_at = now() - interval '2 days' where tenant_id = $1`, tenant.TenantID)
	got := read()
	harness.AssertEqual(t, [4]any{got.Prompt.State, got.Prompt.Text, got.Answer.State, got.Answer.Text},
		[4]any{"expired", (*string)(nil), "expired", (*string)(nil)}, "texts past the retention")
	// The sweep has not run: the value is still in the database.
	if harness.One[int](t, `select count(*)::int from span_text where tenant_id = $1 and value is not null`, tenant.TenantID) == 0 {
		t.Error("the texts were swept")
	}
}
