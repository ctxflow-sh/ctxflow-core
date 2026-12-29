package analytics

import (
	"context"
	"regexp"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/modelprices"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/apierr"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/db"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/scoring"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/tenant"
)

var turnRefPattern = regexp.MustCompile(`^([0-9a-fA-F]+)-([0-9a-fA-F]+)$`)

// parseTurnRef is the trace and span a turn ref names, or ok false when the text is no turn ref.
func parseTurnRef(ref string) (traceID, spanID string, ok bool) {
	m := turnRefPattern.FindStringSubmatch(ref)
	if m == nil {
		return "", "", false
	}
	return m[1], m[2], true
}

// requireTurn is loadTurn, with NOT_FOUND when the ref is no turn of the environment.
func requireTurn(ctx context.Context, tx db.TenantTx, env db.Environment, ref string) (*TurnView, error) {
	view, err := loadTurn(ctx, tx, env, ref)
	if err == nil && view == nil {
		err = apierr.New(apierr.NotFound, "Turn not found")
	}
	return view, err
}

// loadTurn is the turn of a ref and its trace, labelled; nil when the ref is no turn of the environment.
func loadTurn(ctx context.Context, tx db.TenantTx, env db.Environment, ref string) (*TurnView, error) {
	traceID, spanID, ok := parseTurnRef(ref)
	if !ok {
		return nil, nil
	}
	traces, err := loadDetailTraces(ctx, tx, env, []string{traceID})
	if err != nil {
		return nil, err
	}
	if v, ok := firstTurnView(traces, traceID, func(id string) bool { return id == spanID }); ok {
		return &v, nil
	}
	return nil, nil
}

// firstTurnView is the first turn of the loaded trace whose span id match accepts.
func firstTurnView(traces map[string]*DetailTrace, traceID string, match func(spanID string) bool) (TurnView, bool) {
	t, ok := traces[traceID]
	if !ok {
		return TurnView{}, false
	}
	for _, v := range turnViewsOf(t) {
		if match(v.SpanID) {
			return v, true
		}
	}
	return TurnView{}, false
}

// ListConversationTurns is the turns of a conversation in time order. The cursor is the ref of the last turn of the
// previous page.
func (s *Service) ListConversationTurns(ctx context.Context, c tenant.Context, environmentID, conversationRef string, f scoring.Filter, limit int, cursor string) (out TurnRows, err error) {
	err = s.read(ctx, c, environmentID, func(ctx context.Context, tx db.TenantTx, env db.Environment) error {
		notFound := apierr.New(apierr.NotFound, "Conversation not found")
		key, ok, err := findConversationKey(ctx, tx, env, conversationRef)
		if err != nil {
			return err
		}
		if !ok {
			return notFound
		}
		kinds, facts, err := conversationFactsOf(ctx, tx, env, key)
		if err != nil {
			return err
		}
		if len(facts.Turns) == 0 {
			return notFound
		}
		start, err := pageStart(facts.Turns, cursor)
		if err != nil {
			return err
		}
		match, err := s.turnsMatching(ctx, tx, env, f, facts.Turns)
		if err != nil {
			return err
		}
		book, err := s.book(ctx, tx, env)
		if err != nil {
			return err
		}
		out = turnPage(facts, kinds, book, match, start, limit)
		return nil
	})
	return out, err
}

// conversationFactsOf is the facts of one conversation with the kinds the environment computes.
func conversationFactsOf(ctx context.Context, tx db.TenantTx, env db.Environment, key string) (kindSet, conversationFacts, error) {
	kinds, err := loadKindSet(ctx, tx, env)
	if err != nil {
		return kindSet{}, conversationFacts{}, err
	}
	all, err := loadConversationFacts(ctx, tx, env, newRetrievesMemo(), []string{key}, kinds)
	return kinds, all[key], err
}

// pageStart is the index of the turn after the cursor turn; 0 without a cursor.
func pageStart(turns []TurnView, cursor string) (int, error) {
	if cursor == "" {
		return 0, nil
	}
	for i, t := range turns {
		if t.Ref == cursor {
			return i + 1, nil
		}
	}
	return 0, apierr.NewValidation([]apierr.ValidationIssue{{Path: []any{"cursor"}, Message: "Invalid cursor"}})
}

// turnPage is the page of up to limit turns that match, from start. Each keeps its place in the whole conversation.
func turnPage(facts conversationFacts, kinds kindSet, book modelprices.Book, match func(TurnView) bool, start, limit int) TurnRows {
	out := TurnRows{Items: []TurnRow{}}
	for n := start; n < len(facts.Turns); n++ {
		t := facts.Turns[n]
		if !match(t) {
			continue
		}
		if len(out.Items) == limit {
			out.NextCursor = &out.Items[limit-1].Ref
			break
		}
		seq := n + 1
		out.Items = append(out.Items, turnRowOf(t, &seq, omissionCountsOf(kinds.Available, countsByKind(facts.Omissions[t.Ref])), book))
	}
	return out
}

// TurnNeighbours is up to radius turns before and after the turn, and the turn itself, in order, with their omissions by
// kind; NOT_FOUND when the environment has no such turn.
func (s *Service) TurnNeighbours(ctx context.Context, c tenant.Context, environmentID, turnRef string, radius int) (out []TurnRow, err error) {
	err = s.read(ctx, c, environmentID, func(ctx context.Context, tx db.TenantTx, env db.Environment) error {
		open, err := requireTurn(ctx, tx, env, turnRef)
		if err != nil {
			return err
		}
		out = []TurnRow{}
		if open.ConversationKey == nil {
			return nil
		}
		kinds, facts, err := conversationFactsOf(ctx, tx, env, *open.ConversationKey)
		if err != nil {
			return err
		}
		book, err := s.book(ctx, tx, env)
		if err != nil {
			return err
		}
		out = neighbourTurns(facts, kinds, book, open.Ref, radius)
		return nil
	})
	return out, err
}

// neighbourTurns is the turns within radius of the turn ref, and the turn itself, with their place in the conversation.
func neighbourTurns(facts conversationFacts, kinds kindSet, book modelprices.Book, ref string, radius int) []TurnRow {
	at := -1
	for i, t := range facts.Turns {
		if t.Ref == ref {
			at = i
			break
		}
	}
	out := []TurnRow{}
	for n, t := range facts.Turns {
		if abs(n-at) <= radius {
			seq := n + 1
			out = append(out, turnRowOf(t, &seq, omissionCountsOf(kinds.Available, countsByKind(facts.Omissions[t.Ref])), book))
		}
	}
	return out
}

func abs(n int) int {
	if n < 0 {
		return -n
	}
	return n
}
