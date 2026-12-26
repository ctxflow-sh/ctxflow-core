//go:build integration

package semconv

import (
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

func TestN8nWorkflows(t *testing.T) {
	f := &n8nSuite{dialectSuite{s: harness.StartServer(t)}}
	for _, c := range n8nExecutions() {
		t.Run(c.name, func(t *testing.T) { f.execution(t, c) })
	}
	t.Run("an execution with an agent: the agent node is the only step with a turn, and the turn is one", f.agentExecution)
}
