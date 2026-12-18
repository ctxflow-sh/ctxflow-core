package analytics

import (
	"context"
	"fmt"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/db"
)

func countIssueConversations(ctx context.Context, tx db.TenantTx, env db.Environment, q ConversationQuery) (int, error) {
	return countIssueConversationsOf(ctx, tx, env, q, nil)
}

// countIssueConversationsOf counts the conversations the filters match; with stale traces, only those that hold one.
func countIssueConversationsOf(ctx context.Context, tx db.TenantTx, env db.Environment, q ConversationQuery, stale []string) (int, error) {
	n, err := New(db.Q(tx)).IssueCountConversations(ctx, IssueCountConversationsParams{
		HasStale: stale != nil, StaleTraces: stale,
		Active: q.Active, TenantID: env.TenantID, ProjectID: env.ProjectID, EnvironmentID: env.EnvironmentID, ReceivedFloor: env.ReceivedFrom(),
		HasAgent: q.Agent != "", Agent: q.Agent, HasUser: q.User != "", EndUser: q.User, HasDocument: q.Document != "", Document: q.Document,
		FromAt: env.RaiseToFloor(q.From), ToAt: q.To,
	})
	if err != nil {
		return 0, fmt.Errorf("issue count conversations: %w", err)
	}
	return int(n), nil
}

// countIssueKinds fills counts with the conversations that have an omission of each kind in have.
func countIssueKinds(ctx context.Context, tx db.TenantTx, env db.Environment, q ConversationQuery, have map[string]bool, counts map[string]int) error {
	rows, err := New(db.Q(tx)).IssueCountKinds(ctx, IssueCountKindsParams{
		Active: q.Active, TenantID: env.TenantID, ProjectID: env.ProjectID, EnvironmentID: env.EnvironmentID, ReceivedFloor: env.ReceivedFrom(),
		HasAgent: q.Agent != "", Agent: q.Agent, HasUser: q.User != "", EndUser: q.User, HasDocument: q.Document != "", Document: q.Document,
		FromAt: env.RaiseToFloor(q.From), ToAt: q.To, RangeFrom: env.RaiseToFloor(q.From), RangeTo: q.To,
	})
	if err != nil {
		return fmt.Errorf("issue count kinds: %w", err)
	}
	for _, r := range rows {
		if have[r.Kind] {
			counts[r.Kind] = int(r.N)
		}
	}
	return nil
}
