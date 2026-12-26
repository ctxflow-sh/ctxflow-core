//go:build integration

package semconv

import (
	"encoding/json"
	"slices"
	"testing"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

// n8nSuite reads recorded workflow executions of n8n as pipeline runs.
type n8nSuite struct{ dialectSuite }

// ingest sends the recorded trace of an execution into a tenant of its own.
func (f *n8nSuite) ingest(t *testing.T, file string) fxRun {
	t.Helper()
	run := loadFixture(t, fixtureCase{file: "n8n__n8n-2.50.20__" + file})
	f.send(t, &run, run.export)
	return run
}

// onlyRun is the one pipeline run of an ingested execution, as the list and then the detail show it. The id of a run is
// "<workflow id>:<execution id>".
func (f *n8nSuite) onlyRun(t *testing.T, ingested fxRun, ref, name string) harness.PipelineRunDetail {
	t.Helper()
	listed := harness.Only(t, harness.PipelineRuns(t, f.s, ingested.cred(), ingested.tenant, "").Items, "pipeline run of the execution")
	harness.Equal(t, "ref of the run", listed.Ref, ref)
	harness.Equal(t, "name of the run", harness.Deref(t, listed.Name, "run name"), name)
	return harness.RunDetailOf(t, f.s, ingested.cred(), ingested.tenant, listed.Ref)
}

// stepStatuses are the steps of a run as "name: status", sorted.
func stepStatuses(run harness.PipelineRunDetail) []string {
	steps := harness.Pluck(run.Steps, func(s harness.RunStep) string { return s.Name + ": " + s.Status })
	slices.Sort(steps)
	return steps
}

// n8nExecution is the run a user must see for a recorded execution of nodes without GenAI attributes.
type n8nExecution struct {
	name, file     string
	ref, workflow  string
	status         string
	failed         int
	stepsAndStatus []string
}

func n8nExecutions() []n8nExecution {
	return []n8nExecution{
		{
			// AC-1: one run with the workflow name, status ok, one step per node and no failed step.
			name: "a successful execution: is one ok run with one step per node", file: "workflow-ok",
			ref: "wfing:18", workflow: "Ingest", status: "ok",
			stepsAndStatus: []string{"Loader: ok", "Store: ok", "Webhook: ok"},
		},
		{
			// AC-2: the failing node is the only failed step, and the node that did not run (Save) is no step.
			name: "a failed execution: is one failed run where only the failing node failed", file: "workflow-node-error",
			ref: "wfsync:17", workflow: "Customer sync", status: "failed", failed: 1,
			stepsAndStatus: []string{"Get customer: failed", "Prepare: ok", "Webhook: ok"},
		},
	}
}

func (f *n8nSuite) execution(t *testing.T, c n8nExecution) {
	run := f.onlyRun(t, f.ingest(t, c.file), c.ref, c.workflow)
	harness.Equal(t, "status of the run", run.Status, c.status)
	harness.Equal(t, "failed steps", run.FailedSteps, c.failed)
	harness.Equal(t, "step count", run.StepCount, len(c.stepsAndStatus))
	harness.Equal(t, "steps", stepStatuses(run), c.stepsAndStatus)
}

// agentExecution is AC-3: the agent node is a step and the only one with a turn, model and tool nodes are no steps, and
// the trace keeps its one turn with its tokens and its two tool calls.
func (f *n8nSuite) agentExecution(t *testing.T) {
	ingested := f.ingest(t, "workflow-agent-tools")
	turn := harness.Only(t, harness.TraceTurns[harness.TurnDetail](t, f.s, ingested.cred(), ingested.tenant, ingested.traceID), "turn of the trace")
	agent := harness.Deref(t, turn.Agent, "agent of the turn")
	harness.Equal(t, "agent of the turn", harness.Deref(t, agent.Name, "agent name"), "AI Agent")
	harness.Equal(t, "input tokens", harness.Deref(t, turn.TokensIn, "tokensIn"), 128)
	harness.Equal(t, "output tokens", harness.Deref(t, turn.TokensOut, "tokensOut"), 20)
	tools := harness.Pluck(turn.ToolCalls, func(c harness.ToolCall) string { return c.ToolName })
	slices.Sort(tools)
	harness.Equal(t, "tool calls", tools, []string{"Calculator", "Policy KB"})

	run := f.onlyRun(t, ingested, "wfchat:19", "Support chat")
	harness.Equal(t, "status of the run", run.Status, "ok")
	harness.Equal(t, "failed steps", run.FailedSteps, 0)
	// The memory node ran twice: only the names of the steps are fixed, not how its two runs are counted.
	harness.Equal(t, "steps", slices.Compact(stepStatuses(run)), []string{"AI Agent: ok", "Memory: ok", "Reply: ok", "Webhook: ok"})

	var withTurn []string
	for _, step := range run.Steps {
		for _, u := range step.Turns {
			withTurn = append(withTurn, step.Name+": "+u.Ref)
		}
	}
	harness.Equal(t, "steps with a turn", withTurn, []string{"AI Agent: " + turn.Ref})
}

// executionWithoutNodeSpans keeps only the span of the whole execution of a failed recording (what n8n sends without node
// spans): spec "a workflow.execute span in error is a failed run with zero steps and zero failed steps, listed with
// status=failed and not with status=ok".
func (f *n8nSuite) executionWithoutNodeSpans(t *testing.T) {
	const executionSpan = "a9ef3efa573b2983"
	ingested := loadFixture(t, fixtureCase{file: "n8n__n8n-2.50.20__workflow-node-error"})
	f.send(t, &ingested, ingested.export.only(t, func(id string) bool { return id == executionSpan }))

	run := f.onlyRun(t, ingested, "wfsync:17", "Customer sync")
	harness.Equal(t, "status of the run", run.Status, "failed")
	harness.Equal(t, "failed steps", run.FailedSteps, 0)
	harness.Equal(t, "step count", run.StepCount, 0)
	harness.Equal(t, "steps", len(run.Steps), 0)
	refs := func(query string) []string {
		items := harness.PipelineRuns(t, f.s, ingested.cred(), ingested.tenant, query).Items
		return harness.Pluck(items, func(r harness.PipelineRun) string { return r.Ref })
	}
	harness.Equal(t, "runs with status=failed", refs("status=failed"), []string{"wfsync:17"})
	harness.Equal(t, "number of runs with status=ok", len(refs("status=ok")), 0)
}

// startMarker is the zero-length "<name>.started" child that n8n sends for a span: it repeats the ids and names of that
// span and has no status, items, GenAI attributes, execution status or termination reason.
func startMarker(t *testing.T, raw json.RawMessage) json.RawMessage {
	t.Helper()
	var span struct {
		TraceID, SpanID, Name, StartTimeUnixNano string
		Attributes                               []harness.KeyValue
	}
	if err := json.Unmarshal(raw, &span); err != nil {
		t.Fatalf("decode span: %v", err)
	}
	idsAndNames := []any{"n8n.workflow.id", "n8n.workflow.name", "n8n.execution.id", "n8n.node.id", "n8n.node.name"}
	marker, err := json.Marshal(harness.WireSpan(harness.WireSpanOptions{
		TraceID: span.TraceID, SpanID: "f" + span.SpanID[1:], ParentSpanID: span.SpanID, Name: span.Name + ".started",
		Start: span.StartTimeUnixNano, End: span.StartTimeUnixNano,
		Attributes: harness.Select(span.Attributes, func(a harness.KeyValue) bool { return slices.Contains(idsAndNames, a["key"]) }),
	}))
	if err != nil {
		t.Fatalf("encode start marker: %v", err)
	}
	return marker
}

// startMarkers is the export of one start marker for each span of the export.
func startMarkers(t *testing.T, export fxExport) fxExport {
	t.Helper()
	var out fxExport
	for _, r := range export.ResourceSpans {
		resource := fxResource{Resource: r.Resource}
		for _, sc := range r.ScopeSpans {
			scope := fxScope{Scope: sc.Scope}
			for _, raw := range sc.Spans {
				scope.Spans = append(scope.Spans, startMarker(t, raw))
			}
			resource.ScopeSpans = append(resource.ScopeSpans, scope)
		}
		out.ResourceSpans = append(out.ResourceSpans, resource)
	}
	return out
}

// n8nTurn is what a user sees of a turn, without the refs that differ between tenants. Its tool calls are
// "name: kind side status", sorted.
type n8nTurn struct {
	agent               string
	tokensIn, tokensOut int
	toolCalls           []string
}

// n8nOutcome is what a user sees of the agent execution, without the refs that differ between tenants.
type n8nOutcome struct {
	status            string
	stepCount, failed int
	steps             []string
	turns             []n8nTurn
}

func turnOutcome(t *testing.T, turn fxTurn) n8nTurn {
	t.Helper()
	agent := harness.Deref(t, turn.Agent, "agent of the turn")
	tools := harness.Pluck(turn.ToolCalls, func(c harness.ToolCall) string {
		return c.ToolName + ": " + c.Kind + " " + c.Side + " " + c.Status
	})
	slices.Sort(tools)
	return n8nTurn{
		agent:    harness.Deref(t, agent.Name, "agent name"),
		tokensIn: harness.Deref(t, turn.TokensIn, "tokensIn"), tokensOut: harness.Deref(t, turn.TokensOut, "tokensOut"),
		toolCalls: tools,
	}
}

func (f *n8nSuite) outcome(t *testing.T, ingested fxRun) n8nOutcome {
	t.Helper()
	run := f.onlyRun(t, ingested, "wfchat:19", "Support chat")
	return n8nOutcome{
		status: run.Status, stepCount: run.StepCount, failed: run.FailedSteps, steps: stepStatuses(run),
		turns: harness.Pluck(f.turns(t, ingested), func(turn fxTurn) n8nTurn { return turnOutcome(t, turn) }),
	}
}

// executionWithStartMarkers is the spec clause "start markers change nothing": the same execution with and without them
// gives the same run (steps, step count, status) and the same turns (agent, tokens, tool calls). The markers arrive first,
// as they end first.
func (f *n8nSuite) executionWithStartMarkers(t *testing.T) {
	without := f.ingest(t, "workflow-agent-tools")
	with := loadFixture(t, fixtureCase{file: "n8n__n8n-2.50.20__workflow-agent-tools"})
	f.send(t, &with, startMarkers(t, with.export))
	f.send(t, &with, with.export)

	harness.Equal(t, "execution with start markers", f.outcome(t, with), f.outcome(t, without))
}

func TestN8nWorkflows(t *testing.T) {
	f := &n8nSuite{dialectSuite{s: harness.StartServer(t)}}
	for _, c := range n8nExecutions() {
		t.Run(c.name, func(t *testing.T) { f.execution(t, c) })
	}
	t.Run("an execution with an agent: the agent node is the only step with a turn, and the turn is one", f.agentExecution)
	t.Run("a failed execution without node spans: is a failed run with no steps, found by the status filter", f.executionWithoutNodeSpans)
	t.Run("an execution sent with start markers: gives the same run and turns as without them", f.executionWithStartMarkers)
}
