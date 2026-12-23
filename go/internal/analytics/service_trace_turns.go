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
	var firsts []TurnView
	for id, t := range traces {
		turn := scoring.TraceTurn{TraceRef: wire.StableRef(env.EnvironmentID, id)}
		if views := turnViewsOf(t); len(views) > 0 {
			turn.TurnRef = views[0].Ref
			firsts = append(firsts, views[0])
		}
		out[id] = turn
	}
	if len(firsts) == 0 {
		return out, nil
	}
	questions, err := readQuestions(ctx, tx, env, firsts)
	for id, question := range questions {
		turn := out[id]
		turn.Question = question
		out[id] = turn
	}
	return out, err
}

// readQuestions is the question of each of these turns that has a live text for it: the turn spans are read first, and
// the turn's own spans only for the turns with no input there.
func readQuestions(ctx context.Context, tx db.TenantTx, env db.Environment, turns []TurnView) (map[string]string, error) {
	_, _, liveFrom, ok, err := loadTextSettings(ctx, tx, env)
	if err != nil || !ok {
		return nil, err
	}
	scope := textScope{env: env, liveFrom: liveFrom}
	roots, err := scope.turnQuestionRows(ctx, tx, turns)
	if err != nil {
		return nil, err
	}
	out := map[string]string{}
	var missing []ownQuestionSpans
	for _, view := range turns {
		question, found := pickQuestion(roots[view.TraceID])
		if found {
			out[view.TraceID] = question
		} else if own := ownQuestionSpansOf(view); len(own.SpanIDs) > 0 {
			missing = append(missing, own)
		}
	}
	if len(missing) > 0 {
		rows, err := scope.ownQuestionRows(ctx, tx, missing)
		if err != nil {
			return nil, err
		}
		for id, r := range rows {
			out[id], _ = pickQuestion(r)
		}
	}
	for id, question := range out {
		out[id] = shortQuestion(question)
	}
	return out, nil
}
