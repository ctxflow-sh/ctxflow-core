package analytics

import (
	"context"
	"slices"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/db"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/scoring"
)

// selectiveScores is the most scores a filter may pass for the conversation list to start from their conversations.
const selectiveScores = 2000

// conversationScope is how a score filter narrows the conversations: to the ones of keys when it is not nil, else by
// the turns of each candidate (perTurn), when too many scores pass it to start from them.
type conversationScope struct {
	keys    []string
	perTurn scoring.Filter
}

// empty reports that the filter leaves no conversation.
func (s conversationScope) empty() bool { return s.keys != nil && len(s.keys) == 0 }

// scopeOfScores resolves the score filter of a conversation read; limit 0 always gives the conversations.
func (s *Service) scopeOfScores(ctx context.Context, tx db.TenantTx, env db.Environment, f scoring.Filter, limit int) (conversationScope, error) {
	if !f.Set() {
		return conversationScope{}, nil
	}
	ids, complete, err := s.scores.MatchingTraces(ctx, tx, env, f, nil, limit)
	if err != nil {
		return conversationScope{}, err
	}
	if !complete {
		return conversationScope{perTurn: f}, nil
	}
	out := conversationScope{keys: []string{}}
	if len(ids) > 0 {
		keys, err := loadKeysOfTraces(ctx, tx, env, ids)
		if err != nil {
			return conversationScope{}, err
		}
		out.keys = append(out.keys, keys...)
	}
	return out, nil
}

// turnsMatching keeps the turns whose trace holds a score of the filter; all of them without a filter.
func (s *Service) turnsMatching(ctx context.Context, tx db.TenantTx, env db.Environment, f scoring.Filter, turns []TurnView) (func(TurnView) bool, error) {
	if !f.Set() {
		return func(TurnView) bool { return true }, nil
	}
	among := make([]string, 0, len(turns))
	for _, t := range turns {
		among = append(among, t.TraceID)
	}
	slices.Sort(among)
	ids, _, err := s.scores.MatchingTraces(ctx, tx, env, f, slices.Compact(among), 0)
	if err != nil {
		return nil, err
	}
	matched := make(map[string]bool, len(ids))
	for _, id := range ids {
		matched[id] = true
	}
	return func(t TurnView) bool { return matched[t.TraceID] }, nil
}
