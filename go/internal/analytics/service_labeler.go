package analytics

import (
	"context"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/erasure"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/ledger"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/db"
)

// TurnLabeler resolves who owns each turn of some traces by the rule of the conversation pages, for the erasure search.
// It sees the whole ledger of the environment: erasure does not apply the retention floor.
type TurnLabeler struct{}

var _ erasure.TurnLabeler = TurnLabeler{}

// LabelTraces labels the latest versions of the spans of each trace. A trace with no span is left out.
func (TurnLabeler) LabelTraces(ctx context.Context, tx db.TenantTx, c ledger.Context, traceIDs []string) ([]erasure.LabeledTrace, error) {
	env := db.Environment{TenantID: c.TenantID, ProjectID: c.ProjectID, EnvironmentID: c.EnvironmentID}
	traces, err := loadDetailTraces(ctx, tx, env, traceIDs)
	if err != nil {
		return nil, err
	}
	out := make([]erasure.LabeledTrace, 0, len(traces))
	for _, t := range traces {
		lt := erasure.LabeledTrace{Spans: make([]erasure.LabeledSpan, len(t.Spans)), Turns: make([]erasure.LabeledTurn, len(t.Labels.Turns))}
		for i := range t.Spans {
			s := &t.Spans[i]
			lt.Spans[i] = erasure.LabeledSpan{SpanID: s.SpanID, EndUserRef: s.EndUserRef, Turn: t.Labels.Spans[s.SpanID].Turn.Value}
		}
		for i, turn := range t.Labels.Turns {
			lt.Turns[i] = erasure.LabeledTurn{TurnSpanID: turn.TurnSpanID, EndUser: turn.EndUser, Conversation: turn.Conversation.Value}
		}
		out = append(out, lt)
	}
	return out, nil
}
