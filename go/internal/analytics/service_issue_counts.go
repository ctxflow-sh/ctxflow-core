package analytics

import (
	"context"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/db"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/tenant"
)

// PartialKind is a kind whose count covers only part of the range, with the reason.
type PartialKind struct {
	Kind   string `json:"kind" enum:"no_retrieval,tool_failed,retrieval_failed,stale_context"`
	Reason string `json:"reason"`
}

// IssueCounts is how many of the conversations a filter matches have at least one omission of each kind.
type IssueCounts struct {
	Conversations int                       `json:"conversations"`
	ByKind        OmissionCounts            `json:"byKind"`
	Unavailable   []UnavailableOmissionKind `json:"unavailable"`
	Partial       []PartialKind             `json:"partial"`
}

// ConversationIssueCounts counts the conversations that match q (its Kind and page are ignored) and, per kind, those
// with at least one omission of it. The counts of no_retrieval, tool_failed and retrieval_failed come from the turns of
// the window in SQL; stale_context comes from the lineage of the window (see staleConversations).
func (s *Service) ConversationIssueCounts(ctx context.Context, c tenant.Context, environmentID string, q ConversationQuery) (IssueCounts, error) {
	return readAgentScoped(ctx, s, c, environmentID, q.Agent, q.From, q.To, func(ctx context.Context, tx db.TenantTx, env db.Environment) (IssueCounts, error) {
		// The counts read every matching conversation, so the score filter gives them all.
		scores, err := s.scopeOfScores(ctx, tx, env, q.Score, 0)
		if err != nil {
			return IssueCounts{}, err
		}
		return issueCountsOf(ctx, tx, env, q, scores)
	})
}

func issueCountsOf(ctx context.Context, tx db.TenantTx, env db.Environment, q ConversationQuery, scores conversationScope) (IssueCounts, error) {
	kinds, err := loadKindSet(ctx, tx, env)
	if err != nil {
		return IssueCounts{}, err
	}
	out := IssueCounts{Partial: []PartialKind{}, Unavailable: kinds.Unavailable}
	counts := map[string]int{}
	have := map[string]bool{}
	for _, kind := range omissionKinds {
		if kind != staleContext && kinds.Available[kind] {
			have[kind] = true
		}
	}
	// A window aggregate has no use for a nested loop.
	if err := tx.SetLocal(ctx, db.NestedLoops(false), db.JIT(false)); err != nil {
		return IssueCounts{}, err
	}
	out.Conversations, err = countIssueConversations(ctx, tx, env, q, scores)
	if err != nil {
		return IssueCounts{}, err
	}
	if len(have) > 0 {
		if err := countIssueKinds(ctx, tx, env, q, scores, have, counts); err != nil {
			return IssueCounts{}, err
		}
	}
	if kinds.Available[staleContext] {
		stale, err := staleConversations(ctx, tx, env, q, scores)
		if err != nil {
			return IssueCounts{}, err
		}
		counts[staleContext], have[staleContext] = stale.conversations, true
		if stale.truncated {
			out.Partial = append(out.Partial, PartialKind{Kind: staleContext, Reason: lineageCappedReason})
		}
	}
	out.ByKind = omissionCountsOf(have, counts)
	return out, nil
}

// staleContext is the kind of an item whose chunk or source changed after it was retrieved.
const staleContext = "stale_context"

// lineageCappedReason is why a stale_context count is partial: the lineage of the window was cut.
const lineageCappedReason = staleContextCappedReason

// staleCount is the conversations with a stale item, and whether the lineage read of the window was cut.
type staleCount struct {
	conversations int
	truncated     bool
}

// staleConversations is the conversations of the filters with a stale item: the lineage of the window gives the stale
// traces, and those that hold one are counted among the conversations the filters match.
func staleConversations(ctx context.Context, tx db.TenantTx, env db.Environment, q ConversationQuery, scores conversationScope) (staleCount, error) {
	agg, err := staleContextAggregate(ctx, tx, env, StaleContextScope{From: &q.From, To: &q.To, Agent: nonEmpty(q.Agent)}, StaleContextOptions{StaleTurns: true})
	if err != nil {
		return staleCount{}, err
	}
	out := staleCount{truncated: agg.Coverage.Truncated}
	if len(agg.StaleTurns) == 0 {
		return out, nil
	}
	out.conversations, err = countStaleConversations(ctx, tx, env, q, scores, agg.StaleTurns)
	return out, err
}
