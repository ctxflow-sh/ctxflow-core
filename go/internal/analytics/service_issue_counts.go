package analytics

import (
	"context"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/db"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/tenant"
)

const (
	// issueCountPages is the most pages of conversations a count reads: past it the counts are an undercount.
	issueCountPages = 10
	issueCountPage  = 100
	issueCountCap   = "The count covers the newest 1000 conversations of the range"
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
// with at least one omission of it. The candidates are narrowed first (the list readers), then their turns are read in
// pages; past issueCountPages pages the counts are partial.
func (s *Service) ConversationIssueCounts(ctx context.Context, c tenant.Context, environmentID string, q ConversationQuery) (out IssueCounts, err error) {
	err = s.read(ctx, c, environmentID, func(ctx context.Context, tx db.TenantTx, env db.Environment) error {
		if err := s.requireAgent(ctx, tx, env, q.Agent, q.From, q.To); err != nil {
			return err
		}
		q.Kind, q.Limit, q.Cursor = "", issueCountPage, ""
		out, err = issueCountsOf(ctx, tx, env, q)
		return err
	})
	return out, err
}

func issueCountsOf(ctx context.Context, tx db.TenantTx, env db.Environment, q ConversationQuery) (IssueCounts, error) {
	out := IssueCounts{Partial: []PartialKind{}}
	counts := map[string]int{}
	var unavailable []UnavailableOmissionKind
	truncated := false
	for page := 0; ; page++ {
		got, err := listConversations(ctx, tx, env, q)
		if err != nil {
			return IssueCounts{}, err
		}
		unavailable = got.OmissionKindsUnavailable
		out.Conversations += len(got.Items)
		tallyKinds(counts, got.Items)
		if got.NextCursor == nil {
			break
		}
		if page+1 >= issueCountPages {
			truncated = true
			break
		}
		q.Cursor = *got.NextCursor
	}
	kinds := kindsOfUnavailable(unavailable)
	out.Unavailable = unavailable
	out.ByKind = omissionCountsOf(kinds, counts)
	if truncated {
		for _, k := range omissionKinds {
			if kinds[k] {
				out.Partial = append(out.Partial, PartialKind{Kind: k, Reason: issueCountCap})
			}
		}
	}
	return out, nil
}

// tallyKinds adds, per kind, the conversations with at least one omission of it.
func tallyKinds(counts map[string]int, items []ConversationSummary) {
	for _, c := range items {
		for kind, n := range countsOfOmissions(c.OmissionsByKind) {
			if n > 0 {
				counts[kind]++
			}
		}
	}
}

// kindsOfUnavailable is the kinds the environment can compute: every kind except the unavailable ones.
func kindsOfUnavailable(unavailable []UnavailableOmissionKind) map[string]bool {
	out := map[string]bool{}
	for _, k := range omissionKinds {
		out[k] = true
	}
	for _, u := range unavailable {
		delete(out, u.Kind)
	}
	return out
}

// countsOfOmissions is the counts of an OmissionCounts by kind; a kind that is nil is left out.
func countsOfOmissions(c OmissionCounts) map[string]int {
	out := map[string]int{}
	for kind, v := range map[string]*int{"no_retrieval": c.NoRetrieval, "tool_failed": c.ToolFailed, "retrieval_failed": c.RetrievalFailed, "stale_context": c.StaleContext} {
		if v != nil {
			out[kind] = *v
		}
	}
	return out
}
