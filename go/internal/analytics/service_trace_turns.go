package analytics

import (
	"context"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/db"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/scoring"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/wire"
)

// TraceTurns is the first turn of each of these traces and the start of its question, in the transaction of the caller.
// A trace with no span is absent. The text follows the rules of the text of a turn: only live values of the project's
// text retention. Pass the traces of one page: their spans and texts are read together, never one by one.
func (s *Service) TraceTurns(ctx context.Context, tx db.TenantTx, env db.Environment, traceIDs []string) (map[string]scoring.TraceTurn, error) {
	traces, err := loadDetailTraces(ctx, tx, env, traceIDs)
	if err != nil {
		return nil, err
	}
	out := make(map[string]scoring.TraceTurn, len(traces))
	spans := map[string]questionSpans{}
	var withTurn, spanIDs []string
	for id, t := range traces {
		turn := scoring.TraceTurn{TraceRef: wire.StableRef(env.EnvironmentID, id)}
		if views := turnViewsOf(t); len(views) > 0 {
			turn.TurnRef = views[0].Ref
			spans[id] = questionSpansOf(views[0])
			withTurn = append(withTurn, id)
			spanIDs = append(append(spanIDs, spans[id].root), spans[id].own...)
		}
		out[id] = turn
	}
	if len(withTurn) == 0 {
		return out, nil
	}
	questions, err := readQuestions(ctx, tx, env, withTurn, spanIDs, spans)
	for id, question := range questions {
		turn := out[id]
		turn.Question = question
		out[id] = turn
	}
	return out, err
}

// readQuestions is the question of each trace that has a live text for it.
func readQuestions(ctx context.Context, tx db.TenantTx, env db.Environment, traceIDs, spanIDs []string,
	spans map[string]questionSpans,
) (map[string]string, error) {
	_, _, liveFrom, ok, err := loadTextSettings(ctx, tx, env)
	if err != nil || !ok {
		return nil, err
	}
	scope := textScope{env: env, liveFrom: liveFrom}
	rows, err := scope.questionRows(ctx, tx, traceIDs, spanIDs)
	if err != nil {
		return nil, err
	}
	out := map[string]string{}
	for _, id := range traceIDs {
		if question := pickQuestion(spans[id], rows[id]); question != "" {
			out[id] = shortQuestion(question)
		}
	}
	return out, nil
}
