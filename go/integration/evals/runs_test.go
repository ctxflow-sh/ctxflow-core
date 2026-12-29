//go:build integration

package evals

import (
	"encoding/json"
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
	t.Run("a turn with a tool call without a result is judged and the prompt says so", f.toolResults)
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

// assertCompleted checks that the run has completed, and its turns by outcome.
func assertCompleted(t *testing.T, run harness.EvalRun, scored, skipped, failed int) {
	t.Helper()
	harness.Equal(t, "status", run.Status, "completed")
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
	assertCompleted(t, ended, turns, 0, 0)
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
	assertCompleted(t, r.judge.Wait(t, run.ID, runWait), turns-2, 2, 0)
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
	assertCompleted(t, r.judge.Wait(t, run.ID, runWait), turns-1, 0, 1)
	item := harness.Find(t, r.judge.Items(t, run.ID), "item of the bad answer",
		func(i harness.EvalItem) bool { return i.TraceID == harness.TraceOf(bad) })
	harness.Equal(t, "status and reason", [2]string{item.Status, harness.Deref(t, item.Reason, "reason")},
		[2]string{"failed", "invalid_answer"})
	harness.Equal(t, "scored turns", traceIDs(r.judged(t)), []string{harness.TraceOf(1), harness.TraceOf(3)})
}

// The turns of toolResults, equal but for their tool call.
const (
	noToolTurn = iota + 1
	noResultTurn
	resultTurn

	toolTurns  = 3
	toolResult = "result-of-the-order-lookup"
	noRecord   = "Result: not recorded"
)

// toolTurnSpans are the turn n: a question, a retrieved chunk with its text, the answer and, but for noToolTurn, a tool
// call, whose result is recorded in resultTurn only.
func toolTurnSpans(n int, at string) []harness.OTLPSpan {
	trace, root := harness.TraceOf(n), harness.SpanOf(n)
	child := func(id int, name string, attrs ...harness.KeyValue) harness.OTLPSpan {
		return harness.WireSpan(harness.WireSpanOptions{
			TraceID: trace, SpanID: harness.SpanOf(id), ParentSpanID: root, Name: name,
			Start: harness.Nano(at, 100), End: harness.Nano(at, 200), Status: map[string]any{"code": 1}, Attributes: attrs,
		})
	}
	spans := []harness.OTLPSpan{
		harness.WireSpan(harness.WireSpanOptions{
			TraceID: trace, SpanID: root, Name: "agent", Start: harness.Nano(at, 0), End: harness.Nano(at, 500),
			Status: map[string]any{"code": 1},
			Attributes: []harness.KeyValue{
				harness.Attribute("openinference.span.kind", "AGENT"), harness.Attribute("session.id", "judge-tools"),
				harness.Attribute("input.value", question(n)), harness.Attribute("output.value", "the answer"),
			},
		}),
		child(10+n, "retriever", harness.Attribute("openinference.span.kind", "RETRIEVER"),
			harness.Attribute("retrieval.documents.0.document.id", "chunk-1"),
			harness.Attribute("retrieval.documents.0.document.content", "orders ship in two days")),
	}
	if n == noToolTurn {
		return spans
	}
	attrs := []harness.KeyValue{
		harness.Attribute("ctxflow.tool.kind", "tool"), harness.Attribute("ctxflow.tool.name", "get_order"),
	}
	if n == resultTurn {
		attrs = append(attrs, harness.Attribute("output.value", toolResult))
	}
	return append(spans, child(20+n, "get_order", attrs...))
}

// assertToolResult checks what the prompt of the turn n says about the result of its tool call.
func assertToolResult(t *testing.T, where string, n int, prompt string) {
	t.Helper()
	lines := strings.Split(prompt, "\n")
	notRecorded := slices.ContainsFunc(lines, func(l string) bool { return strings.TrimSpace(l) == noRecord })
	// AC1: the line is there for the call without a result; AC2: and for no other turn
	harness.Equal(t, where+": has the line "+noRecord+"\n"+prompt, notRecorded, n == noResultTurn)
	// AC2: the recorded result is in the prompt
	harness.Equal(t, where+": has the recorded result\n"+prompt, strings.Contains(prompt, toolResult), n == resultTurn)
}

// promptSent is the text of the messages of the one request to the model about the turn n.
func promptSent(t *testing.T, model *harness.FakeModel, n int) string {
	t.Helper()
	about := harness.Select(model.Requests(), func(r string) bool { return strings.Contains(r, question(n)) })
	request := harness.Only(t, about, "requests about the turn")
	var body struct {
		Messages []struct {
			Content string `json:"content"`
		} `json:"messages"`
	}
	if err := json.Unmarshal([]byte(request), &body); err != nil {
		t.Fatalf("request to the model: %v\n%s", err, request)
	}
	var prompt strings.Builder
	for _, m := range body.Messages {
		prompt.WriteString(m.Content + "\n")
	}
	return prompt.String()
}

func (f *runSuite) toolResults(t *testing.T) {
	model := harness.NewFakeModel(t, nil)
	tenant, cookie := harness.SeedOwnedTenant(t, "judge-tools")
	cred := harness.Credential{Cookie: cookie}
	at := time.Now().Add(-time.Minute).UTC().Format(time.RFC3339)
	var spans []harness.OTLPSpan
	for n := range toolTurns {
		spans = append(spans, toolTurnSpans(n+1, at)...)
	}
	harness.IngestOK(t, f.s, tenant.Secret, harness.ExportRequest(harness.ExportOptions{Spans: spans}))
	judge := harness.NewJudge(t, f.s, cred, tenant, model)
	harness.API(t, f.s, cred, http.MethodPatch, harness.ProjectsPath+"/"+tenant.ProjectID+"/evaluators/"+judge.EvaluatorID,
		map[string]any{"instructions": "Question: {{question}}\nContext: {{context}}\nTools: {{tools}}\nAnswer: {{answer}}"}).
		RequireStatus(t, http.StatusOK)

	conversation := harness.ConversationRefOf(t, f.s, cred, tenant, "judge-tools", toolTurns)
	turns := harness.Paged[harness.TurnSummary](t, f.s, cred, tenant.API()+"/conversations/"+conversation+"/turns")
	for n := range toolTurns {
		turn := harness.Find(t, turns, "turn", func(s harness.TurnSummary) bool { return s.TraceID == harness.TraceOf(n+1) })
		// AC5: the preview has no skip reason and says the same as the run
		preview := harness.OK[struct {
			Prompt     *string `json:"prompt"`
			SkipReason *string `json:"skipReason"`
		}](t, harness.API(t, f.s, cred, http.MethodPost, judge.Route()+"/preview",
			map[string]any{"evaluatorId": judge.EvaluatorID, "turnRef": turn.Ref}))
		if preview.SkipReason != nil {
			t.Errorf("skip reason of the preview of turn %d: %q, want none", n+1, *preview.SkipReason)
		}
		assertToolResult(t, "preview", n+1, harness.Deref(t, preview.Prompt, "prompt"))
	}

	run := judge.Launch(t, map[string]any{}, toolTurns)
	// AC1, AC2: all three are judged
	assertCompleted(t, judge.Wait(t, run.ID, runWait), toolTurns, 0, 0)
	for n := range toolTurns {
		assertToolResult(t, "run", n+1, promptSent(t, model, n+1))
	}
}
