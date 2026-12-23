package main

import (
	"context"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/analytics"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/evals"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/tenant"
)

// conversationTurns gives the annotation queues the turns of the conversations list: analytics depends on the modules
// that write scores, so evals cannot import it.
type conversationTurns struct{ views *analytics.Service }

// ConversationTraceIDs implements evals.ConversationTurns.
func (t conversationTurns) ConversationTraceIDs(ctx context.Context, c tenant.Context, environmentID string,
	f evals.ConversationFilter, limit int,
) ([]string, bool, error) {
	return t.views.ConversationTraceIDs(ctx, c, environmentID, analytics.ConversationQuery{
		From: f.From, To: f.To, Agent: f.Agent, User: f.User, Document: f.Document, Active: f.Active, Kind: f.Kind,
	}, limit)
}
