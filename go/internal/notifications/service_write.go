package notifications

import (
	"context"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/apierr"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/db"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/ptrx"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/txmode"
)

// Patch changes the marks of a notification; a nil field stays as it is.
type Patch struct {
	Read     *bool
	Archived *bool
}

// receiptChange is what a user does with notifications.
type receiptChange struct {
	Patch
	deleted bool
}

// Update marks a notification read or unread, and archives or unarchives it, for v only.
func (s *Service) Update(ctx context.Context, v Viewer, ref string, patch Patch) (Notification, error) {
	n, err := s.find(ctx, v, ref)
	if err != nil {
		return Notification{}, err
	}
	if n.Blocking && ptrx.Or(patch.Archived) {
		return Notification{}, apierr.NewConflict(blockingMessage)
	}
	if n.Blocking {
		patch.Archived = nil // it is never archived, so unarchiving it changes nothing
		if patch.Read == nil {
			return n, nil
		}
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

// Delete hides a notification from v for good.
func (s *Service) Delete(ctx context.Context, v Viewer, ref string) error {
	n, err := s.find(ctx, v, ref)
	if err != nil {
		return err
	}
	if n.Blocking {
		return apierr.NewConflict(blockingMessage)
	}
	return s.mark(ctx, v, []Notification{n}, receiptChange{deleted: true})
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
			return writeReceipts(ctx, tx,
				EnsureReceiptsParams{ViewerID: v.UserID, TenantID: ptrx.NilIfZero(tenantID), NotificationIds: ids, ConditionKeys: keys},
				UpdateReceiptsParams{
					ViewerID: v.UserID, NotificationIds: ids, ConditionKeys: keys,
					IsRead: change.Read, IsArchived: change.Archived, IsDeleted: change.deleted,
				})
		})
		if err != nil {
			return err
		}
	}
	return nil
}
