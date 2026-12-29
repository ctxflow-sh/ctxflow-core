package evals

import (
	"context"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/apierr"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/db"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/ptrx"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/slicesx"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/tenant"
)

// person is FORBIDDEN for a caller that is no person: a reservation and a score of a queue belong to a user.
func person(c tenant.Context) error {
	if c.UserID == "" {
		return apierr.NewForbidden(personOnlyMessage)
	}
	return nil
}

// lockedItem is an item of an open queue, locked in the transaction that changes it.
type lockedItem struct {
	tx    db.TenantTx
	env   db.Environment
	queue AnnotationQueue
	item  AnnotationQueueItem
	// held is true when the caller has the reservation now.
	held bool
}

// onItem runs fn on a locked item and returns the item fn leaves.
func (s *QueueService) onItem(ctx context.Context, c tenant.Context, ref QueueRef, itemID string,
	fn func(context.Context, lockedItem) (AnnotationQueueItem, error),
) (out ItemView, err error) {
	if !parseUUID(itemID) {
		return ItemView{}, apierr.NewNotFound(itemNotFoundMessage)
	}
	err = s.run(ctx, c, ref, false, func(ctx context.Context, tx db.TenantTx, env db.Environment) error {
		queue, err := findQueue(ctx, tx, env, ref.QueueID, false)
		if err != nil {
			return err
		}
		item, held, err := lockItem(ctx, tx, env, ref.QueueID, itemID, c.UserID)
		if err != nil {
			return err
		}
		row, err := fn(ctx, lockedItem{tx: tx, env: env, queue: queue, item: item, held: held})
		if err != nil {
			return err
		}
		out, err = slicesx.First(itemViews(ctx, tx, env, []AnnotationQueueItem{row}))
		return err
	})
	return out, err
}

// checkHeld is CONFLICT when the queue is archived or the reservation is not the caller's now.
func (l lockedItem) checkHeld() error {
	if err := open(l.queue, nil); err != nil {
		return err
	}
	if !l.held {
		return apierr.NewConflict(notHeldMessage)
	}
	return nil
}

// The changes the holder of turns makes without scoring them.
const (
	MoveRenew   = "renew"   // extend the reservation
	MoveRelease = "release" // give them back to the queue
	MoveSkip    = "skip"    // close them with no score
)

// Completion is a completed item with the scores written.
type Completion struct {
	Item    ItemView
	Written Written
}

// Complete writes the scores of the caller on the trace of the item and closes it, both or neither. On an item the
// caller has already completed it writes nothing and returns it, so that a request whose answer was lost can be repeated.
func (s *QueueService) Complete(ctx context.Context, c tenant.Context, ref QueueRef, itemID string, inputs []ScoreInput) (out Completion, err error) {
	if err := person(c); err != nil {
		return Completion{}, err
	}
	out.Item, err = s.onItem(ctx, c, ref, itemID, func(ctx context.Context, l lockedItem) (AnnotationQueueItem, error) {
		if l.item.Status == ItemDone && ptrx.Or(l.item.CompletedBy) == c.UserID {
			return l.item, nil
		}
		if err := l.checkHeld(); err != nil {
			return AnnotationQueueItem{}, err
		}
		var err error
		if out.Written, err = s.writeAnswers(ctx, c, l, inputs); err != nil {
			return AnnotationQueueItem{}, err
		}
		return closeItem(ctx, l.tx, l.item, ItemDone, c.UserID)
	})
	return out, err
}

// writeAnswers writes the scores of the fields the queue asks for on the trace of the item.
func (s *QueueService) writeAnswers(ctx context.Context, c tenant.Context, l lockedItem, inputs []ScoreInput) (Written, error) {
	fields, err := loadFields(ctx, l.tx, l.env.TenantID, l.env.ProjectID)
	if err != nil {
		return Written{}, err
	}
	settings, err := loadSettings(ctx, l.tx, l.env.TenantID, l.env.ProjectID)
	if err != nil {
		return Written{}, err
	}
	if err := checkAsked(inputs, askedFields(l.queue, fields, settings.StoreText)); err != nil {
		return Written{}, err
	}
	for i := range inputs {
		inputs[i].Target = Target{TraceID: l.item.TraceID}
	}
	writer := Writer{Source: SourceHuman, Author: c.UserID, CreatedBy: c.AuditRef()}
	return s.scores.Write(ctx, l.tx, l.env, writer, inputs)
}
