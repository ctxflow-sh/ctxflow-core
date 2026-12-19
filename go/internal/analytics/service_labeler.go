package analytics

import (
	"context"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/erasure"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/ledger"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/db"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/trace"
)

// TurnLabeler resolves who owns each turn of some traces by the rule of the conversation pages, for the erasure search.
// It sees the whole ledger of the environment: erasure does not apply the retention floor.
type TurnLabeler struct{}

var _ erasure.TurnLabeler = TurnLabeler{}

// LabelTraces labels the latest versions of the spans of each trace. A trace with no span is left out.
func (TurnLabeler) LabelTraces(ctx context.Context, tx db.TenantTx, c ledger.Context, traceIDs []string) ([]erasure.LabeledTrace, error) {
	env := db.Environment{TenantID: c.TenantID, ProjectID: c.ProjectID, EnvironmentID: c.EnvironmentID}
	loaded, err := trace.LoadLabelSpans(ctx, tx, env, traceIDs, trace.WholeLedger)
	if err != nil {
		return nil, err
	}
	out := make([]erasure.LabeledTrace, 0, len(loaded))
	for _, spans := range loaded {
		labels := trace.LabelTrace(spans)
		lt := erasure.LabeledTrace{Spans: make([]erasure.LabeledSpan, len(spans)), Turns: make([]erasure.LabeledTurn, len(labels.Turns))}
		for i, s := range spans {
			lt.Spans[i] = erasure.LabeledSpan{SpanID: s.SpanID, EndUserRef: s.EndUserRef, Turn: labels.Spans[s.SpanID].Turn.Value}
		}
		for i, turn := range labels.Turns {
			lt.Turns[i] = erasure.LabeledTurn{TurnSpanID: turn.TurnSpanID, EndUser: turn.EndUser, Conversation: turn.Conversation.Value}
		}
		out = append(out, lt)
	}
	return out, nil
}
