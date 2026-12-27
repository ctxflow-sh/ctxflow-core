package analytics

import (
	"context"
	"maps"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/db"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/scoring"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/wire"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/semconv"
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
		turn.Question = questions[view.Ref].text
		out[view.TraceID] = turn
	}
	return out, err
}

// readQuestions is the question of each of these turns that has a live text for it, by turn ref: two turns can share a
// trace. Only the end of each input is read, and further back only for the turns whose question is not there.
func readQuestions(ctx context.Context, tx db.TenantTx, env db.Environment, turns []TurnView) (map[string]listedText, error) {
	_, _, liveFrom, ok, err := loadTextSettings(ctx, tx, env)
	if err != nil || !ok {
		return nil, err
	}
	scope := textScope{env: env, liveFrom: liveFrom}
	out := map[string]listedText{}
	for tail := int64(questionTail); len(turns) > 0; tail = min(tail*questionTailGrowth, allMessages) {
		if turns, err = scope.addQuestions(ctx, tx, turns, tail, out); err != nil {
			return nil, err
		}
	}
	for id, question := range out {
		question.text = shortQuestion(question.text)
		out[id] = question
	}
	return out, nil
}

// addQuestions adds the question of each turn that the last tail messages of its input settle, and returns the others.
// The turn spans are read first, and the turn's own spans only for the turns they do not settle.
func (s textScope) addQuestions(ctx context.Context, tx db.TenantTx, turns []TurnView, tail int64, out map[string]listedText) ([]TurnView, error) {
	questions, err := s.listedQuestions(ctx, tx, turns, tail)
	if err != nil {
		return nil, err
	}
	show, err := s.readCandidates(ctx, tx, questions)
	if err != nil {
		return nil, err
	}
	var left []TurnView
	for i, q := range questions {
		question, found, ok := q.settled(show)
		switch {
		case !ok && tail < allMessages:
			left = append(left, turns[i])
		case found:
			out[q.turn] = question
		}
	}
	return left, nil
}

// readCandidates reads, for all the turns at once, the values of the text that can be each input: the first, and the
// next one only for the turns it does not settle.
func (s textScope) readCandidates(ctx context.Context, tx db.TenantTx, questions []listedQuestion) (shownTexts, error) {
	show := shownTexts{values: map[int64]string{}, fetched: map[int64]bool{}}
	pending := make([]found, len(questions))
	for i, q := range questions {
		pending[i] = q.inputs()
	}
	for len(pending) > 0 {
		var rows []*textRow
		ids, limits := map[int64]bool{}, map[int64]int{}
		for _, f := range pending {
			for _, r := range liveRows(f.rows()) {
				// Negative: a value that can be messages in JSON comes whole.
				rows, ids[r.ID], limits[r.ID] = append(rows, r), true, -questionReadChars
			}
		}
		values, _, err := s.values(ctx, tx, rows, ids, limits, false)
		if err != nil {
			return shownTexts{}, err
		}
		maps.Copy(show.values, values)
		maps.Copy(show.fetched, ids)
		var next []found
		for _, f := range pending {
			if f.next != nil && !show.settles(f) {
				next = append(next, *f.next)
			}
		}
		pending = next
	}
	return show, nil
}

// listedQuestions reads the rows of the input of each turn: of its turn span, and of its own spans when that one does
// not settle it.
func (s textScope) listedQuestions(ctx context.Context, tx db.TenantTx, turns []TurnView, tail int64) ([]listedQuestion, error) {
	roots := make([]turnSpans, len(turns))
	for i, t := range turns {
		roots[i] = turnSpans{Turn: t.Ref, TraceID: t.TraceID, SpanIDs: []string{t.SpanID}}
	}
	rootRows, err := s.sideRows(ctx, tx, roots, semconv.TextInput, true, tail)
	if err != nil {
		return nil, err
	}
	out := make([]listedQuestion, len(turns))
	var owns []turnSpans
	for i, t := range turns {
		rows := rootRows[t.Ref]
		out[i] = listedQuestion{turn: t.Ref, root: ownRole(rows, semconv.TextInput), rootMore: moreRows(rows)}
		own := ownSpansOf(wantOf(t, nil))
		if isStep(t, own) {
			out[i].root = stepTexts(out[i].root)
		}
		if len(own.SpanIDs) > 0 && out[i].root.rank != rankRawText {
			owns = append(owns, own)
		}
	}
	ownRows, err := s.sideRows(ctx, tx, owns, semconv.TextInput, true, tail)
	if err != nil {
		return nil, err
	}
	for i, t := range turns {
		rows := ownRows[t.Ref]
		out[i].own, out[i].ownMore = ownRole(rows, semconv.TextInput), moreRows(rows)
	}
	return out, nil
}
