//go:build integration

package evals

import (
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

// runWait is how long a run may take to end; after a crash the server must first take the run up again.
const runWait = 6 * time.Minute

type runSuite struct{ *suite }

// TestEvaluatorRuns checks what a run of the judge leaves behind.
func TestEvaluatorRuns(t *testing.T) {
	s := harness.StartServer(t, harness.PrivateModels())
	f := &runSuite{&suite{s: s, w: harness.SeedWorld(t, s)}}
	t.Run("a run that a crash interrupts ends after a restart with one judge score per turn", f.restart)
	t.Run("a cancelled run keeps its scores and writes no more", f.cancel)
	t.Run("a turn whose stored text expired is skipped and its text is not sent", f.expiredText)
	t.Run("an answer outside the schema fails its turn only", f.invalidAnswer)
}

// judgedRun is an environment with turns, the model that judges them and the judge of the project.
type judgedRun struct {
	s      *harness.Server
	cred   harness.Credential
	tenant harness.Tenant
	model  *harness.FakeModel
	judge  *harness.Judge
}

// question is a text only the turn n has, so that a request to the model tells which turn it is about.
func question(n int) string { return "question-of-turn-" + strings.Repeat("z", n) + "-end" }

// newJudgedRun ingests turns turns, numbered from 1, into a new organization and connects it to the model.
func newJudgedRun(t *testing.T, s *harness.Server, label string, turns int, model *harness.FakeModel) *judgedRun {
	t.Helper()
	tenant, cookie := harness.SeedOwnedTenant(t, label)
	r := &judgedRun{s: s, cred: harness.Credential{Cookie: cookie}, tenant: tenant, model: model}
	at := time.Now().Add(-time.Minute).UTC().Format(time.RFC3339)
	spans := make([]harness.OTLPSpan, turns)
	for i := range spans {
		n := i + 1
		spans[i] = harness.WireSpan(harness.WireSpanOptions{
			TraceID: harness.TraceOf(n), SpanID: harness.SpanOf(n), Name: "agent",
			Start: harness.Nano(at, 0), End: harness.Nano(at, 500), Status: map[string]any{"code": 1},
			Attributes: []harness.KeyValue{
				harness.Attribute("openinference.span.kind", "AGENT"),
				harness.Attribute("input.value", question(n)), harness.Attribute("output.value", "the answer"),
			},
		})
	}
	harness.IngestOK(t, s, tenant.Secret, harness.ExportRequest(harness.ExportOptions{
		Resource: []harness.KeyValue{harness.Attribute("service.name", "judged")}, Scope: map[string]any{"name": "it.evals"},
		Spans: spans,
	}))
	r.judge = harness.NewJudge(t, s, r.cred, tenant, model)
	return r
}

func (r *judgedRun) launch(t *testing.T, turns int) harness.EvalRun {
	t.Helper()
	return r.judge.Launch(t, map[string]any{}, turns)
}

// judged are the current and replaced judge scores of the environment, by trace.
func (r *judgedRun) judged(t *testing.T) []harness.ScoreRow {
	t.Helper()
	rows := harness.Select(harness.ScoreRows(t, r.tenant), func(s harness.ScoreRow) bool { return s.Source == "judge" })
	slices.SortFunc(rows, func(a, b harness.ScoreRow) int { return strings.Compare(a.TraceID, b.TraceID) })
	return rows
}

// scoredItems waits until the run has n scored turns.
func (r *judgedRun) scoredItems(t *testing.T, run string, n int) []harness.EvalItem {
	t.Helper()
	return harness.Eventually(t, time.Minute, func() ([]harness.EvalItem, bool) {
		got := harness.Select(r.judge.Items(t, run), func(i harness.EvalItem) bool { return i.Status == "scored" })
		return got, len(got) == n
	})
}

// traces are the trace ids of the turns 1 to n.
func traces(n int) []string {
	out := make([]string, n)
	for i := range out {
		out[i] = harness.TraceOf(i + 1)
	}
	return out
}

func traceIDs(rows []harness.ScoreRow) []string {
	return harness.Pluck(rows, func(s harness.ScoreRow) string { return s.TraceID })
}

// assertCounts checks the turns of a run by outcome.
func assertCounts(t *testing.T, run harness.EvalRun, status string, scored, skipped, failed int) {
	t.Helper()
	harness.Equal(t, "status", run.Status, status)
	harness.Equal(t, "scored, skipped, failed, pending", [4]int{run.Scored, run.Skipped, run.Failed, run.Pending},
		[4]int{scored, skipped, failed, 0})
}

func (f *runSuite) restart(t *testing.T) {
	const turns, answered = 8, 3
	model := harness.NewFakeModel(t, nil)
	model.Hold(answered)
	first := harness.StartServer(t, harness.PrivateModels())
	r := newJudgedRun(t, first, "judge-restart", turns, model)
	run := r.launch(t, turns)
	r.scoredItems(t, run.ID, answered)
	harness.Eventually(t, time.Minute, func() (int, bool) {
		n := len(model.Requests())
		return n, n > answered // the run is in the middle: a call is open
	})
	first.Kill()
	saved := r.judged(t)
	harness.Equal(t, "scores saved before the crash", len(saved), answered)
	model.Release()

	// the same database, a new process
	second := harness.StartServer(t, harness.PrivateModels())
	r.judge.Reconnect(second)
	ended := r.judge.Wait(t, run.ID, runWait)
	assertCounts(t, ended, "completed", turns, 0, 0)
	rows := r.judged(t)
	harness.Equal(t, "one judge score per turn", traceIDs(rows), slices.Sorted(slices.Values(traces(turns))))
	for _, before := range saved {
		harness.Equal(t, "score saved before", harness.Find(t, rows, "score "+before.ID,
			func(s harness.ScoreRow) bool { return s.ID == before.ID }), before)
	}
}

func (f *runSuite) cancel(t *testing.T) {
	const turns, answered = 8, 2
	model := harness.NewFakeModel(t, nil)
	model.Hold(answered)
	r := newJudgedRun(t, f.s, "judge-cancel", turns, model)
	run := r.launch(t, turns)
	r.scoredItems(t, run.ID, answered)
	harness.Eventually(t, time.Minute, func() (int, bool) {
		n := len(model.Requests())
		return n, n > answered
	})

	cancelled := harness.OK[harness.EvalRun](t, harness.API(t, f.s, r.cred, http.MethodPost, r.judge.Route()+"/"+run.ID+"/cancel", nil))
	harness.Equal(t, "status of the answer", cancelled.Status, "cancelled")
	kept := r.judged(t)
	harness.Equal(t, "scores at the cancel", len(kept), answered)
	calls := len(model.Requests())
	model.Release()
	// nothing tells when a worker has dropped its open call: give it time to write what it must not
	time.Sleep(5 * time.Second)

	harness.Equal(t, "scores after the cancel", r.judged(t), kept)
	harness.Equal(t, "calls after the cancel", len(model.Requests()), calls)
	read := r.judge.Run(t, run.ID)
	harness.Equal(t, "status read back", read.Status, "cancelled")
	harness.Equal(t, "scored turns", read.Scored, answered)
	harness.Equal(t, "scored items", len(r.scoredItems(t, run.ID, answered)), answered)
}

func (f *runSuite) expiredText(t *testing.T) {
	const turns, swept, unswept = 4, 1, 2
	model := harness.NewFakeModel(t, nil)
	r := newJudgedRun(t, f.s, "judge-expired", turns, model)
	harness.API(t, f.s, r.cred, http.MethodPatch, harness.ProjectsPath+"/"+r.tenant.ProjectID+"/settings",
		map[string]any{"textRetentionDays": 1}).RequireStatus(t, http.StatusOK)
	// SQL on purpose: received_at is the server clock; the API cannot make text older.
	age := func(n int) {
		harness.Exec(t, `update span_text set received_at = now() - interval '10 days' where environment_id = $1 and trace_id = $2`,
			r.tenant.EnvironmentID, harness.TraceOf(n))
	}
	stored := func(n int) int {
		return harness.One[int](t, `select count(*)::int from span_text where environment_id = $1 and trace_id = $2 and value is not null`,
			r.tenant.EnvironmentID, harness.TraceOf(n))
	}
	age(swept)
	harness.RunTaskUntil(t, f.s, harness.TaskTextSweep, func() bool { return stored(swept) == 0 }, 0)
	age(unswept) // past the retention and still stored
	if stored(unswept) == 0 {
		t.Fatal("the turn that the sweep has not reached has no text")
	}

	run := r.launch(t, turns)
	assertCounts(t, r.judge.Wait(t, run.ID, runWait), "completed", turns-2, 2, 0)
	items := r.judge.Items(t, run.ID)
	for _, n := range []int{swept, unswept} {
		item := harness.Find(t, items, "item of the expired turn", func(i harness.EvalItem) bool { return i.TraceID == harness.TraceOf(n) })
		harness.Equal(t, "status and reason", [2]string{item.Status, harness.Deref(t, item.Reason, "reason")},
			[2]string{"skipped", "text_expired"})
		for _, request := range model.Requests() {
			harness.AssertNoSubstring(t, "request to the model", &request, question(n))
		}
	}
	harness.Equal(t, "requests to the model", len(model.Requests()), turns-2)
	harness.Equal(t, "scored turns", traceIDs(r.judged(t)), []string{harness.TraceOf(3), harness.TraceOf(4)})
}

func (f *runSuite) invalidAnswer(t *testing.T) {
	const turns, bad = 3, 2
	model := harness.NewFakeModel(t, func(request string) string {
		if strings.Contains(request, question(bad)) {
			return `{"reason":"outside the schema","value":"perhaps"}`
		}
		return harness.JudgeAnswer(request)
	})
	r := newJudgedRun(t, f.s, "judge-invalid", turns, model)
	run := r.launch(t, turns)
	assertCounts(t, r.judge.Wait(t, run.ID, runWait), "completed", turns-1, 0, 1)
	item := harness.Find(t, r.judge.Items(t, run.ID), "item of the bad answer",
		func(i harness.EvalItem) bool { return i.TraceID == harness.TraceOf(bad) })
	harness.Equal(t, "status and reason", [2]string{item.Status, harness.Deref(t, item.Reason, "reason")},
		[2]string{"failed", "invalid_answer"})
	harness.Equal(t, "scored turns", traceIDs(r.judged(t)), []string{harness.TraceOf(1), harness.TraceOf(3)})
}
