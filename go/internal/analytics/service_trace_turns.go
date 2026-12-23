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
	for _, view := range firsts {
		turn := out[view.TraceID]
		turn.Question = questions[view.Ref]
		out[view.TraceID] = turn
	}
	return out, err
}

// addOwnQuestions adds the question of each turn that has it only in its own spans; spans[i] are those of turns[i].
func (s textScope) addOwnQuestions(ctx context.Context, tx db.TenantTx, turns []TurnView, spans []ownQuestionSpans, out map[string]string) error {
	if len(spans) == 0 {
		return nil
	}
	rows, err := s.ownQuestionRows(ctx, tx, spans)
	if err != nil {
		return err
	}
	for i, view := range turns {
		if question, found := pickQuestion(rowsOfSpans(rows[view.TraceID], spans[i].SpanIDs)); found {
			out[view.Ref] = question
		}
	}
	return nil
}

// readQuestions is the question of each of these turns that has a live text for it, by turn ref: two turns can share a
// trace. The turn spans are read first, and the turn's own spans only for the turns with no input there.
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
	var lacking []TurnView
	for _, view := range turns {
		question, found := pickQuestion(rowsOfSpans(roots[view.TraceID], []string{view.SpanID}))
		if found {
			out[view.Ref] = question
		} else if own := ownQuestionSpansOf(view); len(own.SpanIDs) > 0 {
			missing, lacking = append(missing, own), append(lacking, view)
		}
	}
	if err := scope.addOwnQuestions(ctx, tx, lacking, missing, out); err != nil {
		return nil, err
	}
	for id, question := range out {
		out[id] = shortQuestion(question)
	}
	return out, nil
}
