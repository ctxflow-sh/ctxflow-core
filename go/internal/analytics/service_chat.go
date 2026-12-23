package analytics

import (
	"context"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/apierr"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/tenant"
)

// ReadChat is one page of a conversation as a chat.
func (s *Service) ReadChat(_ context.Context, _ tenant.Context, _ string, _ ChatQuery) (Chat, error) {
	return Chat{}, apierr.New(apierr.NotFound, "Conversation not found")
}
