package analytics

import (
	"context"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/db"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/tenant"
)

// ConversationTraceIDs returns the traces of the turns of the conversations that match q, newest conversation first and
// each conversation in time order, at most limit of them; more is true when the filters match further ones. The window
// and its default are those of the list; the page fields of q are not used.
func (s *Service) ConversationTraceIDs(ctx context.Context, c tenant.Context, environmentID string, q ConversationQuery, limit int) ([]string, bool, error) {
	window := RangeQuery{From: q.From, To: q.To}
	if err := s.orderedRange(&window, nil); err != nil {
		return nil, false, err
	}
	q.From, q.To, q.Limit, q.Cursor = window.From, window.To, 50, ""
	found := traceSet{seen: map[string]bool{}, limit: limit}
	// A conversation has at least one turn, so limit conversations are enough; the list may also answer short pages.
	for range 2 * limit / q.Limit {
		page, err := s.ListConversations(ctx, c, environmentID, q)
		if err != nil {
			return nil, false, err
		}
		turns, err := s.turnTraces(ctx, c, environmentID, page.Items)
		if err != nil {
			return nil, false, err
		}
		if !found.add(turns) {
			return found.ids, true, nil
		}
		if page.NextCursor == nil {
			return found.ids, false, nil
		}
		q.Cursor = *page.NextCursor
	}
	return found.ids, true, nil
}

// traceSet is distinct trace ids in the order they were added, at most limit of them.
type traceSet struct {
	ids   []string
	seen  map[string]bool
	limit int
}

// add puts the ids in the set; false when one did not fit.
func (s *traceSet) add(ids []string) bool {
	for _, id := range ids {
		if s.seen[id] {
			continue
		}
		if len(s.ids) == s.limit {
			return false
		}
		s.seen[id] = true
		s.ids = append(s.ids, id)
	}
	return true
}

// turnTraces is the trace of every turn of the conversations, in their order.
func (s *Service) turnTraces(ctx context.Context, c tenant.Context, environmentID string, conversations []ConversationSummary) ([]string, error) {
	keys := make([]string, len(conversations))
	for i, conversation := range conversations {
		keys[i] = conversation.Key
	}
	var ids []string
	err := s.read(ctx, c, environmentID, func(ctx context.Context, tx db.TenantTx, env db.Environment) error {
		kinds, err := loadKindSet(ctx, tx, env)
		if err != nil {
			return err
		}
		facts, err := loadConversationFacts(ctx, tx, env, keys, kinds)
		if err != nil {
			return err
		}
		for _, key := range keys {
			for _, turn := range facts[key].Turns {
				ids = append(ids, turn.TraceID)
			}
		}
		return nil
	})
	return ids, err
}
