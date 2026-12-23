package analytics

import (
	"context"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/db"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/tenant"
)

// ConversationTraceIDs returns the traces of the turns of the conversations that match q, newest conversation first and
// each conversation in time order: at most limit of them from q.Cursor, and the cursor of the rest, empty at the end.
// The window, its default and how the cursor carries it are those of the list; q.Limit is not used.
func (s *Service) ConversationTraceIDs(ctx context.Context, c tenant.Context, environmentID string, q ConversationQuery, limit int) ([]string, string, error) {
	window := RangeQuery{From: q.From, To: q.To}
	cursor := q.Cursor
	if err := s.orderedRange(&window, &cursor); err != nil {
		return nil, "", err
	}
	at, err := parseTurnPosition(cursor)
	if err != nil {
		return nil, "", err
	}
	q.From, q.To, q.Limit, q.Cursor = window.From, window.To, 50, at.List
	walk := turnWalk{at: at, limit: limit}
	// A conversation has at least one turn, so limit conversations are enough; the list may also answer short pages.
	for range 2 * limit / q.Limit {
		page, err := s.ListConversations(ctx, c, environmentID, q)
		if err != nil {
			return nil, "", err
		}
		turns, err := s.turnTraces(ctx, c, environmentID, page.Items)
		if err != nil {
			return nil, "", err
		}
		if walk.take(page, turns) {
			break
		}
		if page.NextCursor == nil {
			return walk.ids, "", nil
		}
		q.Cursor, walk.at.List = *page.NextCursor, *page.NextCursor
	}
	return walk.ids, *window.nextCursor(new(walk.at.String())), nil
}

// turnPosition is where a walk of the turns of the conversations goes on: the list cursor after the last conversation
// taken whole, and how many turns of the next one, Key, are already taken.
type turnPosition struct {
	List, Key string
	Taken     int
}

func (p turnPosition) String() string { return encodeCursor(p.List, p.Key, p.Taken) }

// parseTurnPosition is the position of a cursor; the start for an empty one.
func parseTurnPosition(cursor string) (turnPosition, error) {
	if cursor == "" {
		return turnPosition{}, nil
	}
	parts := decodeCursor(cursor)
	if len(parts) != 3 {
		return turnPosition{}, invalidCursor()
	}
	list, listOK := parts[0].(string)
	key, keyOK := parts[1].(string)
	taken, takenOK := safeInt(parts[2])
	if !listOK || !keyOK || !takenOK || taken < 0 {
		return turnPosition{}, invalidCursor()
	}
	return turnPosition{List: list, Key: key, Taken: int(taken)}, nil
}

// turnWalk collects the turns of the conversations from a position, at most limit of them.
type turnWalk struct {
	at    turnPosition
	ids   []string
	limit int
}

// take adds the turns of the conversations of a page, moving the position; true when the walk is full.
func (w *turnWalk) take(page ConversationPage, turns [][]string) bool {
	for i, conversation := range page.Items {
		from := 0
		if conversation.Key == w.at.Key {
			from = min(w.at.Taken, len(turns[i]))
		}
		to := min(len(turns[i]), from+w.limit-len(w.ids))
		w.ids = append(w.ids, turns[i][from:to]...)
		if to < len(turns[i]) {
			w.at.Key, w.at.Taken = conversation.Key, to
			return true
		}
		w.at = turnPosition{List: page.after[i]}
		if len(w.ids) == w.limit && (i < len(page.Items)-1 || page.NextCursor != nil) {
			return true
		}
	}
	return false
}

// turnTraces is the traces of the turns of each of the conversations.
func (s *Service) turnTraces(ctx context.Context, c tenant.Context, environmentID string, conversations []ConversationSummary) ([][]string, error) {
	keys := make([]string, len(conversations))
	for i, conversation := range conversations {
		keys[i] = conversation.Key
	}
	ids := make([][]string, len(keys))
	err := s.read(ctx, c, environmentID, func(ctx context.Context, tx db.TenantTx, env db.Environment) error {
		kinds, err := loadKindSet(ctx, tx, env)
		if err != nil {
			return err
		}
		facts, err := loadConversationFacts(ctx, tx, env, keys, kinds)
		if err != nil {
			return err
		}
		for i, key := range keys {
			for _, turn := range facts[key].Turns {
				ids[i] = append(ids[i], turn.TraceID)
			}
		}
		return nil
	})
	return ids, err
}
