package analytics

import (
	"context"
	"slices"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/db"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/scoring"
)

// selectiveScores is the most scores a filter may pass for the conversation list to start from their conversations.
const selectiveScores = 2000

// scoreScanConversations is the most candidate conversations one page of the list passes over when it has to check them
// against the scores one batch at a time.
const scoreScanConversations = 200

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
	// The planner prices these reads high enough to compile them, which takes longer than running them.
	if err := tx.SetLocal(ctx, db.JIT(false)); err != nil {
		return conversationScope{}, err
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

// scoredMatcher gives, for a batch of candidate keys, the ones with a trace that holds a score of the filter, and the
// test of which turns are of such a trace.
type scoredMatcher func(ctx context.Context, keys []string) ([]string, func(TurnView) bool, error)

// everyTurn is the turn test without a score filter.
func everyTurn(TurnView) bool { return true }

// scoredKeys is the scoredMatcher of f; nil without a filter.
func (s *Service) scoredKeys(tx db.TenantTx, env db.Environment, f scoring.Filter) scoredMatcher {
	if !f.Set() {
		return nil
	}
	return func(ctx context.Context, keys []string) ([]string, func(TurnView) bool, error) {
		traces, err := loadTracesOfKeys(ctx, tx, env, keys)
		if err != nil {
			return nil, nil, err
		}
		var all []string
		for _, ids := range traces {
			all = append(all, ids...)
		}
		match, err := s.turnsOfScores(ctx, tx, env, f, all)
		if err != nil {
			return nil, nil, err
		}
		var kept []string
		for _, k := range keys {
			if slices.ContainsFunc(traces[k], func(id string) bool { return match(TurnView{TraceID: id}) }) {
				kept = append(kept, k)
			}
		}
		return kept, match, nil
	}
}

// turnsMatching keeps the turns whose trace holds a score of the filter; all of them without a filter.
func (s *Service) turnsMatching(ctx context.Context, tx db.TenantTx, env db.Environment, f scoring.Filter, turns []TurnView) (func(TurnView) bool, error) {
	if !f.Set() {
		return everyTurn, nil
	}
	among := make([]string, 0, len(turns))
	for _, t := range turns {
		among = append(among, t.TraceID)
	}
	return s.turnsOfScores(ctx, tx, env, f, among)
}

// turnsOfScores is the test of which turns are of a trace, among the given ones, that holds a score of the filter.
func (s *Service) turnsOfScores(ctx context.Context, tx db.TenantTx, env db.Environment, f scoring.Filter, among []string) (func(TurnView) bool, error) {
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
