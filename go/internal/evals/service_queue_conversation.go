package evals

import (
	"context"
	"slices"
	"strconv"

	"github.com/google/uuid"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/apierr"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/db"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/pagecursor"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/ptrx"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/slicesx"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/tenant"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/textx"
)

// The work on a queue by conversation: the turns of a queue that share a conversation are reserved and closed
// together. A turn without a conversation is a conversation of one turn.

// QueueConversation is the turns of a queue that belong to one conversation.
type QueueConversation struct {
	// ID is the ref of the conversation, or the trace id of a turn without one.
	ID                     string
	Ref                    *string
	Question               *string
	Pending, Done, Skipped int
	// HeldBy is who has a reservation on its turns: another user before the caller.
	HeldBy *string
	// Turns are in the order of the conversation.
	Turns []ItemView
}

// QueueConversationPage is a page of the conversations of a queue, with the totals of the queue.
type QueueConversationPage struct {
	Items       []QueueConversation
	NextCursor  *string
	Total, Done int64
}

// Taken is a conversation after a user asked for it; Reserved is false when nothing of it is theirs to work.
type Taken struct {
	Reserved     bool
	Conversation QueueConversation
}

// Next is the turn and the conversation a user works next.
type Next struct {
	Item         ItemView
	Conversation QueueConversation
}

// Conversations returns a page of the conversations of a queue, in the order their first turn was added.
func (s *QueueService) Conversations(ctx context.Context, c tenant.Context, ref QueueRef, cursor string, limit int,
) (out QueueConversationPage, err error) {
	q := ItemQuery{Status: "conversations", Cursor: cursor}
	after, err := q.after(ref.QueueID)
	if err != nil {
		return QueueConversationPage{}, err
	}
	err = s.readQueue(ctx, c, ref, func(ctx context.Context, tx db.TenantTx, env db.Environment) error {
		rows, err := conversationRows(ctx, tx, env, ref.QueueID, nil, after, limit+1)
		if err != nil || len(rows) == 0 {
			return err
		}
		out.Total, out.Done = rows[0].Total, rows[0].Done
		page := pagecursor.Cut(rows, limit, func(last ListQueueConversationsRow) string {
			return pagecursor.Encode(pageCursor{At: last.FirstAdded, ID: last.FirstID, Filters: q.filters(ref.QueueID)})
		})
		out.NextCursor = page.Next
		out.Items, err = s.conversationsOf(ctx, tx, env, c.UserID, ref.QueueID, page.Items)
		return err
	})
	return out, err
}

// conversationsOf is the conversations of the rows, with their turns and first questions.
func (s *QueueService) conversationsOf(ctx context.Context, tx db.TenantTx, env db.Environment, userID, queueID string,
	rows []ListQueueConversationsRow,
) ([]QueueConversation, error) {
	var ids []string
	for _, r := range rows {
		ids = append(ids, r.ItemIds...)
	}
	items, err := itemsByID(ctx, tx, env, queueID, ids)
	if err != nil {
		return nil, err
	}
	views, err := itemViews(ctx, tx, env, items)
	if err != nil {
		return nil, err
	}
	byID := make(map[string]ItemView, len(views))
	for _, v := range views {
		byID[v.Item.ID] = v
	}
	out := slicesx.Map(rows, func(r ListQueueConversationsRow) QueueConversation {
		conversation := QueueConversation{ID: r.ConversationID, Ref: ptrx.NilIfZero(r.ConversationRef)}
		for _, id := range r.ItemIds {
			conversation.add(byID[id], userID)
		}
		return conversation
	})
	return out, s.addQuestions(ctx, tx, env, out)
}

func (q *QueueConversation) add(v ItemView, userID string) {
	q.Turns = append(q.Turns, v)
	switch v.Item.Status {
	case ItemPending:
		q.Pending++
	case ItemDone:
		q.Done++
	default:
		q.Skipped++
	}
	if holder := v.Item.ClaimedBy; holder != nil && (q.HeldBy == nil || *holder != userID) {
		q.HeldBy = holder
	}
}

// addQuestions sets the question of the first turn of each conversation, where its text is live.
func (s *QueueService) addQuestions(ctx context.Context, tx db.TenantTx, env db.Environment, conversations []QueueConversation) error {
	if s.scores.turns == nil || len(conversations) == 0 {
		return nil
	}
	turns, err := s.scores.turns.TraceTurns(ctx, tx, env, slicesx.Map(conversations, func(q QueueConversation) string {
		return q.Turns[0].Item.TraceID
	}))
	if err != nil {
		return err
	}
	for i := range conversations {
		conversations[i].Question = ptrx.NilIfZero(turns[conversations[i].Turns[0].Item.TraceID].Question)
	}
	return nil
}

// conversationWork is a conversation of an open queue, its turns locked in the transaction that changes them.
type conversationWork struct {
	tx      db.TenantTx
	env     db.Environment
	queueID string
	userID  string
	turns   []LockQueueItemsRow
}

// idsWhere is the ids of the turns that match.
func (w conversationWork) idsWhere(match func(LockQueueItemsRow) bool) []string {
	out := []string{}
	for _, t := range w.turns {
		if match(t) {
			out = append(out, t.ID)
		}
	}
	return out
}

// conversationIn reads one conversation of the queue; NOT_FOUND when the queue has no turn of it.
func (s *QueueService) conversationIn(ctx context.Context, tx db.TenantTx, env db.Environment, userID, queueID, id string,
) (QueueConversation, []string, error) {
	traceIDs, err := conversationTraces(ctx, tx, env, id)
	if err != nil {
		return QueueConversation{}, nil, err
	}
	if len(traceIDs) == 0 {
		traceIDs = []string{id} // the id of a turn without a conversation
	}
	only := &conversationKey{id: &id, traceIDs: traceIDs}
	rows, err := conversationRows(ctx, tx, env, queueID, only, pageCursor{ID: uuid.Nil.String()}, 1)
	if err != nil {
		return QueueConversation{}, nil, err
	}
	if len(rows) == 0 {
		return QueueConversation{}, nil, apierr.NewNotFound(conversationNotQueuedMessage)
	}
	conversation, err := slicesx.First(s.conversationsOf(ctx, tx, env, userID, queueID, rows))
	return conversation, rows[0].ItemIds, err
}

// work runs fn on the locked turns of a conversation and returns the conversation fn leaves. The caller holds the
// queue.
func (s *QueueService) work(ctx context.Context, tx db.TenantTx, env db.Environment, userID, queueID, id string,
	fn func(context.Context, conversationWork) error,
) (QueueConversation, error) {
	_, ids, err := s.conversationIn(ctx, tx, env, userID, queueID, id)
	if err != nil {
		return QueueConversation{}, err
	}
	turns, err := lockItems(ctx, tx, env, queueID, userID, ids)
	if err != nil {
		return QueueConversation{}, err
	}
	if err := fn(ctx, conversationWork{tx: tx, env: env, queueID: queueID, userID: userID, turns: turns}); err != nil {
		return QueueConversation{}, err
	}
	out, _, err := s.conversationIn(ctx, tx, env, userID, queueID, id)
	return out, err
}

// onConversation is work in a transaction of its own, for a person on an open queue.
func (s *QueueService) onConversation(ctx context.Context, c tenant.Context, ref QueueRef, id string,
	fn func(context.Context, conversationWork) error,
) (out QueueConversation, err error) {
	if err := person(c); err != nil {
		return QueueConversation{}, err
	}
	if !textx.IsStorable(id) {
		return QueueConversation{}, apierr.NewNotFound(conversationNotQueuedMessage)
	}
	err = s.onOpenQueue(ctx, c, ref, func(ctx context.Context, tx db.TenantTx, env db.Environment) error {
		out, err = s.work(ctx, tx, env, c.UserID, ref.QueueID, id, fn)
		return err
	})
	return out, err
}

// reserve reserves every free pending turn of a conversation for the user, or none when another user holds one.
func reserve(reserved *bool) func(context.Context, conversationWork) error {
	return func(ctx context.Context, w conversationWork) error {
		if slices.ContainsFunc(w.turns, func(t LockQueueItemsRow) bool { return t.Status == ItemPending && t.Taken }) {
			return nil
		}
		mine := func(t LockQueueItemsRow) bool { return t.Status == ItemPending && (t.Held || t.Free) }
		ids := w.idsWhere(mine)
		if len(ids) == 0 {
			return nil
		}
		*reserved = true
		// A reservation in force is not extended.
		fresh := w.idsWhere(func(t LockQueueItemsRow) bool { return mine(t) && !t.Held })
		return reserveItems(ctx, w.tx, w.env, w.queueID, w.userID, ids, fresh)
	}
}

// Take reserves a conversation of a queue for the caller.
func (s *QueueService) Take(ctx context.Context, c tenant.Context, ref QueueRef, id string) (out Taken, err error) {
	out.Conversation, err = s.onConversation(ctx, c, ref, id, reserve(&out.Reserved))
	return out, err
}

// Next reserves the next conversation of the queue for the caller and returns it with its first turn to work, or nil
// when none is free for them. A caller who holds one gets it again.
func (s *QueueService) Next(ctx context.Context, c tenant.Context, ref QueueRef) (out *Next, err error) {
	if err := person(c); err != nil {
		return nil, err
	}
	err = s.onOpenQueue(ctx, c, ref, func(ctx context.Context, tx db.TenantTx, env db.Environment) error {
		traceID, err := pickTurn(ctx, tx, env, ref.QueueID, c.UserID)
		if err != nil || traceID == "" {
			return err
		}
		rows, err := conversationRows(ctx, tx, env, ref.QueueID, &conversationKey{traceIDs: []string{traceID}},
			pageCursor{ID: uuid.Nil.String()}, 1)
		if err != nil || len(rows) == 0 {
			return err
		}
		var reserved bool
		conversation, err := s.work(ctx, tx, env, c.UserID, ref.QueueID, rows[0].ConversationID, reserve(&reserved))
		if err != nil {
			return err
		}
		i := slices.IndexFunc(conversation.Turns, func(v ItemView) bool { return ptrx.Or(v.Item.ClaimedBy) == c.UserID })
		if i >= 0 {
			out = &Next{Item: conversation.Turns[i], Conversation: conversation}
		}
		return nil
	})
	return out, err
}

// MoveComplete closes the turns of a conversation: done with a score of the caller, else skipped.
const MoveComplete = "complete"

// MoveConversation applies one of the Move changes, or MoveComplete, to the turns of a conversation the caller holds.
// Repeating complete or skip on a conversation the caller has closed changes nothing.
func (s *QueueService) MoveConversation(ctx context.Context, c tenant.Context, ref QueueRef, id, move string) (QueueConversation, error) {
	return s.onConversation(ctx, c, ref, id, func(ctx context.Context, w conversationWork) error {
		held := w.idsWhere(func(t LockQueueItemsRow) bool { return t.Status == ItemPending && t.Held })
		if len(held) == 0 {
			return w.checkRepeated(move)
		}
		switch move {
		case MoveComplete:
			return w.complete(ctx)
		case MoveSkip:
			return closeItems(ctx, w.tx, w.env, w.userID, ItemSkipped, held)
		case MoveRelease:
			return releaseItems(ctx, w.tx, w.env, held)
		default:
			return renewItems(ctx, w.tx, w.env, w.userID, held)
		}
	})
}

// checkRepeated is CONFLICT unless move closes and the caller has closed the conversation already.
func (w conversationWork) checkRepeated(move string) error {
	closes := move == MoveComplete || move == MoveSkip
	pending := slices.ContainsFunc(w.turns, func(t LockQueueItemsRow) bool { return t.Status == ItemPending })
	mine := slices.ContainsFunc(w.turns, func(t LockQueueItemsRow) bool { return ptrx.Or(t.CompletedBy) == w.userID })
	if closes && !pending && mine {
		return nil
	}
	return apierr.NewConflict(notHeldMessage)
}

// complete closes the held turns: done when the caller has a score of the trace, else skipped.
func (w conversationWork) complete(ctx context.Context) error {
	var traceIDs []string
	for _, t := range w.turns {
		traceIDs = append(traceIDs, t.TraceID)
	}
	scored, err := scoredTraces(ctx, w.tx, w.env, w.userID, traceIDs)
	if err != nil {
		return err
	}
	for _, status := range []string{ItemDone, ItemSkipped} {
		ids := w.idsWhere(func(t LockQueueItemsRow) bool {
			return t.Status == ItemPending && t.Held && slices.Contains(scored, t.TraceID) == (status == ItemDone)
		})
		if err := closeItems(ctx, w.tx, w.env, w.userID, status, ids); err != nil {
			return err
		}
	}
	return nil
}

// queuedConversation is at most maxTurnsPerAdd traces of a conversation from the cursor, and the cursor of the rest.
func (s *QueueService) queuedConversation(ctx context.Context, c tenant.Context, ref QueueRef, conversationRef, cursor string,
) (ids []string, next string, err error) {
	from := 0
	if cursor != "" {
		if from, err = strconv.Atoi(cursor); err != nil || from < 0 {
			return nil, "", invalidCursor()
		}
	}
	err = s.run(ctx, c, ref, true, func(ctx context.Context, tx db.TenantTx, env db.Environment) error {
		if textx.IsStorable(conversationRef) {
			if ids, err = conversationTraces(ctx, tx, env, conversationRef); err != nil {
				return err
			}
		}
		if len(ids) == 0 {
			return apierr.NewNotFound(conversationNotFoundMessage)
		}
		return nil
	})
	if err != nil {
		return nil, "", err
	}
	from = min(from, len(ids))
	to := min(from+maxTurnsPerAdd, len(ids))
	if to < len(ids) {
		next = strconv.Itoa(to)
	}
	return ids[from:to], next, nil
}
