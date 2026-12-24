package notifications

import (
	"context"
	"slices"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/apierr"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/db"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/ptrx"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/txmode"
)

// Patch changes the marks of a notification; a nil field stays as it is.
type Patch struct {
	Read     *bool
	Archived *bool
	// Restore undoes a delete: the notification comes back with the other marks it had.
	Restore bool
}

// receiptChange is what a user does with notifications.
type receiptChange struct {
	Patch
	// deleted sets (true) or undoes (false) the delete; nil leaves it.
	deleted *bool
}

// Update marks a notification read or unread, archives or unarchives it, and undoes its delete, for v only.
func (s *Service) Update(ctx context.Context, v Viewer, ref string, patch Patch) (Notification, error) {
	if patch.Restore {
		if err := s.restore(ctx, v, ref); err != nil {
			return Notification{}, err
		}
	}
	n, err := s.find(ctx, v, ref)
	if err != nil {
		return Notification{}, err
	}
	if n.Blocking && ptrx.Or(patch.Archived) {
		return Notification{}, apierr.NewConflict(blockingMessage)
	}
	if n.Blocking {
		patch.Archived = nil // it is never archived, so unarchiving it changes nothing
	}
	if patch.Read == nil && patch.Archived == nil {
		return n, nil
	}
	if err := s.mark(ctx, v, []Notification{n}, receiptChange{Patch: patch}); err != nil {
		return Notification{}, err
	}
	if patch.Read != nil {
		n.Read = *patch.Read
	}
	if patch.Archived != nil {
		n.Archived = *patch.Archived
	}
	return n, nil
}

// restore undoes the delete of ref by v. It changes nothing for a ref that v would not see without the delete; the
// read of the notification that follows answers NOT_FOUND for it.
func (s *Service) restore(ctx context.Context, v Viewer, ref string) error {
	id, kind, ok := parseRef(ref)
	switch {
	case !ok:
		return nil
	case kind == TypeCondition:
		return s.restoreCondition(ctx, v, id)
	}
	return s.restoreEvent(ctx, v, id)
}

func (s *Service) restoreCondition(ctx context.Context, v Viewer, key string) error {
	found, err := s.trueConditions(ctx, v)
	if err != nil {
		return err
	}
	// A blocking condition cannot be deleted, so there is nothing to undo.
	i := slices.IndexFunc(found, func(n Notification) bool { return n.ID == key && !n.Blocking })
	if i < 0 {
		return nil
	}
	return s.within(ctx, found[i].Scope.TenantID, txmode.ReadWrite, func(ctx context.Context, tx db.Handle) error {
		_, err := undelete(ctx, tx, v.UserID, []string{}, []string{key})
		return err
	})
}

// undelete clears the delete of the receipts of the user for ids and keys, and returns how many held one. It creates
// no receipt: only one that is there can hold a delete.
func undelete(ctx context.Context, tx db.Handle, userID string, ids, keys []string) (int64, error) {
	restored := false
	return writeReceipts(ctx, tx,
		EnsureReceiptsParams{ViewerID: userID, NotificationIds: []string{}, ConditionKeys: []string{}},
		UpdateReceiptsParams{ViewerID: userID, NotificationIds: ids, ConditionKeys: keys, IsDeleted: &restored})
}

// restoreEvent clears the delete in the scope that holds the receipt and keeps that only when the event shows up
// again: an expired one, or one of a scope v no longer sees, rolls back.
func (s *Service) restoreEvent(ctx context.Context, v Viewer, id string) error {
	return s.eachScope(ctx, v, txmode.ReadWrite, func(ctx context.Context, tx db.Handle, scope eventScope) error {
		n, err := undelete(ctx, tx, v.UserID, []string{id}, []string{})
		if err != nil || n == 0 {
			return err
		}
		found, err := readEvents(ctx, tx, ListEventsParams{
			ViewerID: v.UserID, TenantID: scope.tenantID, IncludeInstance: scope.includeInstance, ID: &id, RowLimit: 1,
		})
		if err == nil && len(found) == 0 {
			err = apierr.NewNotFound(notFoundMessage)
		}
		return err
	})
}

// Delete hides a notification from v until it is restored.
func (s *Service) Delete(ctx context.Context, v Viewer, ref string) error {
	n, err := s.find(ctx, v, ref)
	if err != nil {
		return err
	}
	if n.Blocking {
		return apierr.NewConflict(blockingMessage)
	}
	deleted := true
	return s.mark(ctx, v, []Notification{n}, receiptChange{deleted: &deleted})
}

// ReadAll marks read every unread notification of the inbox of v and returns how many there were.
func (s *Service) ReadAll(ctx context.Context, v Viewer) (int, error) {
	conditions, err := s.conditions(ctx, v)
	if err != nil {
		return 0, err
	}
	unread := unreadConditions(conditions)
	read := true
	if err := s.mark(ctx, v, unread, receiptChange{Read: &read}); err != nil {
		return 0, err
	}
	updated := len(unread)
	err = s.eachScope(ctx, v, txmode.ReadWrite, func(ctx context.Context, tx db.Handle, scope eventScope) error {
		return markEventsRead(ctx, tx, ReadAllEventsParams{
			ViewerID: v.UserID, TenantID: scope.tenantID, IncludeInstance: scope.includeInstance,
		}, &updated)
	})
	if err != nil {
		return 0, err
	}
	return updated, nil
}

// mark writes change to the receipts of v for items, one transaction for each scope.
func (s *Service) mark(ctx context.Context, v Viewer, items []Notification, change receiptChange) error {
	for _, tenantID := range v.scopes() {
		ids, keys := []string{}, []string{}
		for _, n := range items {
			switch {
			case n.Scope.TenantID != tenantID:
			case n.Type == TypeCondition:
				keys = append(keys, n.ID)
			default:
				ids = append(ids, n.ID)
			}
		}
		if len(ids)+len(keys) == 0 {
			continue
		}
		err := s.within(ctx, tenantID, txmode.ReadWrite, func(ctx context.Context, tx db.Handle) error {
			_, err := writeReceipts(ctx, tx,
				EnsureReceiptsParams{ViewerID: v.UserID, TenantID: ptrx.NilIfZero(tenantID), NotificationIds: ids, ConditionKeys: keys},
				UpdateReceiptsParams{
					ViewerID: v.UserID, NotificationIds: ids, ConditionKeys: keys,
					IsRead: change.Read, IsArchived: change.Archived, IsDeleted: change.deleted,
				})
			return err
		})
		if err != nil {
			return err
		}
	}
	return nil
}
