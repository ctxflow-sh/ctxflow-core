package analytics

import (
	"context"
	"math"
	"slices"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/db"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/scoring"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/trace"
)

// selectiveScores is the most scores a filter may pass for a conversation read to start from their conversations.
const selectiveScores = 2000

const (
	// scoreScanConversations is the candidate conversations a page of the list with a score filter passes over once it
	// has something to show, and maxScoreScanConversations the most it passes over to find something.
	scoreScanConversations    = 200
	maxScoreScanConversations = 2000
	// scoreCheckBatch is the conversations the counts check against the scores at once.
	scoreCheckBatch = 200
)

// conversationScope is the conversations a score filter narrows a read to: the ones of keys when it is not nil.
type conversationScope struct{ keys []string }

// empty reports that the filter leaves no conversation.
func (s conversationScope) empty() bool { return s.keys != nil && len(s.keys) == 0 }

// scopeOfScores is the superset of the conversations a score filter keeps, when few scores pass it: the ones with a span
// in a trace of those scores. Their own turns decide.
func (s *Service) scopeOfScores(ctx context.Context, tx db.TenantTx, env db.Environment, f scoring.Filter) (conversationScope, error) {
	if !f.Set() {
		return conversationScope{}, nil
	}
	// The planner prices these reads high enough to compile them, which takes longer than running them.
	if err := tx.SetLocal(ctx, db.JIT(false)); err != nil {
		return conversationScope{}, err
	}
	ids, complete, err := s.scores.MatchingTraces(ctx, tx, env, f, nil, selectiveScores)
	if err != nil || !complete {
		return conversationScope{}, err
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

// countScope is the conversations the counts of q are over: with a score filter, the ones of its window and filters that
// have a turn of their own whose trace holds a score of it.
func (s *Service) countScope(ctx context.Context, tx db.TenantTx, env db.Environment, q ConversationQuery) (conversationScope, error) {
	scope, err := s.scopeOfScores(ctx, tx, env, q.Score)
	if err != nil || !q.Score.Set() || scope.empty() {
		return scope, err
	}
	filters := candidateFilters{From: q.From, To: q.To, Active: q.Active, Agent: q.Agent, User: q.User, Document: q.Document, Keys: scope.keys}
	cands, err := loadCandidates(ctx, tx, env, filters, nil, math.MaxInt32)
	if err != nil {
		return conversationScope{}, err
	}
	out := conversationScope{keys: []string{}}
	for batch := range slices.Chunk(keysOf(cands), scoreCheckBatch) {
		traces, err := s.scoredTracesOfKeys(ctx, tx, env, q.Score, batch)
		if err != nil {
			return conversationScope{}, err
		}
		owned, err := withOwnTurn(ctx, tx, env, traces)
		if err != nil {
			return conversationScope{}, err
		}
		out.keys = append(out.keys, owned...)
	}
	return out, nil
}

// withOwnTurn is the keys that have a turn of their own in one of their traces. Each round labels one more trace of the
// keys still undecided.
func withOwnTurn(ctx context.Context, tx db.TenantTx, env db.Environment, traces map[string][]string) ([]string, error) {
	var out []string
	for len(traces) > 0 {
		ids := make([]string, 0, len(traces))
		for _, of := range traces {
			ids = append(ids, of[0])
		}
		slices.Sort(ids)
		labels, err := trace.LabelTraces(ctx, tx, env, slices.Compact(ids))
		if err != nil {
			return nil, err
		}
		for key, of := range traces {
			owns := slices.ContainsFunc(labels[of[0]].Turns, func(t trace.Turn) bool {
				return t.Conversation.Value != nil && *t.Conversation.Value == key
			})
			switch {
			case owns:
				out = append(out, key)
				delete(traces, key)
			case len(of) == 1:
				delete(traces, key)
			default:
				traces[key] = of[1:]
			}
		}
	}
	return out, nil
}

// scoredTracesOfKeys is, for each of the conversations that has one, its traces that hold a score of the filter.
func (s *Service) scoredTracesOfKeys(ctx context.Context, tx db.TenantTx, env db.Environment, f scoring.Filter, keys []string) (map[string][]string, error) {
	traces, err := loadTracesOfKeys(ctx, tx, env, keys)
	if err != nil {
		return nil, err
	}
	var all []string
	for _, ids := range traces {
		all = append(all, ids...)
	}
	match, err := s.turnsOfScores(ctx, tx, env, f, all)
	if err != nil {
		return nil, err
	}
	out := map[string][]string{}
	for key, ids := range traces {
		for _, id := range ids {
			if match(TurnView{TraceID: id}) {
				out[key] = append(out[key], id)
			}
		}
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
		traces, err := s.scoredTracesOfKeys(ctx, tx, env, f, keys)
		if err != nil {
			return nil, nil, err
		}
		matched := map[string]bool{}
		for _, ids := range traces {
			for _, id := range ids {
				matched[id] = true
			}
		}
		kept := slices.DeleteFunc(slices.Clone(keys), func(k string) bool { return len(traces[k]) == 0 })
		return kept, func(t TurnView) bool { return matched[t.TraceID] }, nil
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
