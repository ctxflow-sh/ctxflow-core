package analytics

import (
	"context"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/db"
)

const (
	// maxStepCalls is the most calls one step lists.
	maxStepCalls = 50
	// maxCallSteps is the most steps of a run detail whose calls are read: the steps after it list no calls and are
	// not marked as truncated.
	maxCallSteps = 100
)

// stepCallSet is the calls of one step and whether more were cut.
type stepCallSet struct {
	calls     []OperationView
	truncated bool
}

// orEmpty is the set with a list, never null on the wire.
func (c stepCallSet) orEmpty() stepCallSet {
	if c.calls == nil {
		c.calls = []OperationView{}
	}
	return c
}

// loadStepCalls is the HTTP, database and MCP calls of each step that belong to no turn, by `trace/span` of the step.
// The spans of a trace are read once for all its steps.
func loadStepCalls(ctx context.Context, tx db.TenantTx, env db.Environment, steps []stepRow, traces map[string]*labeledTrace) (map[string]stepCallSet, error) {
	steps = steps[:min(len(steps), maxCallSteps)]
	var traceIDs []string
	seen := map[string]bool{}
	for _, s := range steps {
		if traces[s.TraceID] != nil && !seen[s.TraceID] {
			seen[s.TraceID] = true
			traceIDs = append(traceIDs, s.TraceID)
		}
	}
	details, err := loadDetailTraces(ctx, tx, env, traceIDs)
	if err != nil {
		return nil, err
	}
	out := map[string]stepCallSet{}
	for _, s := range steps {
		labeled, detail := traces[s.TraceID], details[s.TraceID]
		if labeled == nil || detail == nil {
			continue
		}
		spans := make([]*DetailSpan, len(detail.Spans))
		for i := range detail.Spans {
			spans[i] = &detail.Spans[i]
		}
		// In the step and in no turn: a call of a turn is the turn's (its tool's).
		views := operationViews(operationsOf(env.EnvironmentID, spans, func(x *DetailSpan) bool {
			label, ok := labeled.Labels.Spans[x.SpanID]
			return ok && label.Step.Value != nil && *label.Step.Value == s.SpanID && label.Turn.Value == nil
		}))
		set := stepCallSet{calls: []OperationView{}, truncated: len(views) > maxStepCalls}
		for _, v := range views[:min(len(views), maxStepCalls)] {
			set.calls = append(set.calls, v.node.done())
		}
		out[s.TraceID+"/"+s.SpanID] = set
	}
	return out, nil
}
