package notifications

import (
	"context"
	"fmt"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/db"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/ptrx"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/slicesx"
)

// readEvents returns the events that params asks for, newest first.
func readEvents(ctx context.Context, tx db.Handle, params ListEventsParams) ([]Notification, error) {
	rows, err := New(db.Q(tx)).ListEvents(ctx, params)
	if err != nil {
		return nil, fmt.Errorf("list notifications: %w", err)
	}
	out := make([]Notification, len(rows))
	for i, r := range rows {
		out[i] = eventOf(r)
	}
	return out, nil
}

func eventOf(r ListEventsRow) Notification {
	return Notification{
		ID: r.ID, Kind: r.Kind, Type: TypeEvent, Severity: Severity(r.Severity), Blocking: catalogue[r.Kind].Blocking,
		Scope: Scope{
			TenantID: ptrx.Or(r.TenantID), ProjectID: ptrx.Or(r.ProjectID), EnvironmentID: ptrx.Or(r.EnvironmentID),
			UserID: ptrx.Or(r.UserID),
		},
		Title: r.Title, Body: r.Body, Actions: actionsOf(r.ActionLabel, r.Link), Occurrences: int(r.Occurrences),
		CreatedAt: r.CreatedAt, LastAt: r.LastAt, ExpiresAt: r.ExpiresAt, ResolvedAt: r.ResolvedAt,
		Read: r.IsRead, Archived: r.IsArchived,
	}
}

// conditionReceipts returns what the user did with the conditions of keys, by key.
func conditionReceipts(ctx context.Context, tx db.Handle, userID string, keys []string) (map[string]ReadConditionReceiptsRow, error) {
	rows, err := New(db.Q(tx)).ReadConditionReceipts(ctx, ReadConditionReceiptsParams{ViewerID: userID, ConditionKeys: keys})
	if err != nil {
		return nil, fmt.Errorf("read notification receipts: %w", err)
	}
	return slicesx.KeyBy(rows, func(r ReadConditionReceiptsRow) string { return r.ConditionKey }), nil
}

// countUnread counts the unread events of one scope, and the critical ones among them.
func countUnread(ctx context.Context, tx db.Handle, params CountUnreadEventsParams) (unread, critical int, err error) {
	row, err := New(db.Q(tx)).CountUnreadEvents(ctx, params)
	if err != nil {
		return 0, 0, fmt.Errorf("count notifications: %w", err)
	}
	return int(row.Unread), int(row.Critical), nil
}

// markEventsRead marks the unread events of one scope read and adds how many there were to marked.
func markEventsRead(ctx context.Context, tx db.Handle, params ReadAllEventsParams, marked *int) error {
	n, err := New(db.Q(tx)).ReadAllEvents(ctx, params)
	if err != nil {
		return fmt.Errorf("mark notifications read: %w", err)
	}
	*marked += int(n)
	return nil
}

// writeReceipts applies change to the receipts of the user, after it creates those that ensure names, and returns how
// many it changed.
func writeReceipts(ctx context.Context, tx db.Handle, ensure EnsureReceiptsParams, change UpdateReceiptsParams) (int64, error) {
	queries := New(db.Q(tx))
	if err := queries.EnsureReceipts(ctx, ensure); err != nil {
		return 0, fmt.Errorf("create notification receipts: %w", err)
	}
	n, err := queries.UpdateReceipts(ctx, change)
	if err != nil {
		return 0, fmt.Errorf("update notification receipts: %w", err)
	}
	return n, nil
}

// storeEvent stores an event and returns the id of its row.
func storeEvent(ctx context.Context, tx db.Handle, params UpsertEventParams) (id string, err error) {
	if id, err = New(db.Q(tx)).UpsertEvent(ctx, params); err != nil {
		err = fmt.Errorf("record notification: %w", err)
	}
	return id, err
}

// endEvent ends the live event that params names.
func endEvent(ctx context.Context, tx db.Handle, params ResolveEventParams) error {
	if err := New(db.Q(tx)).ResolveEvent(ctx, params); err != nil {
		return fmt.Errorf("resolve notification: %w", err)
	}
	return nil
}

// environmentNames returns the names of the project and of the environment env.
func environmentNames(ctx context.Context, tx db.Handle, env db.Environment) (project, environment string, err error) {
	row, err := New(db.Q(tx)).ReadEnvironmentNames(ctx, ReadEnvironmentNamesParams{
		TenantID: env.TenantID, ProjectID: env.ProjectID, EnvironmentID: env.EnvironmentID,
	})
	if err != nil {
		return "", "", fmt.Errorf("read environment names: %w", err)
	}
	return row.Project, row.Environment, nil
}

// accountExists says whether the account is there, and keeps it until the transaction ends.
func accountExists(ctx context.Context, tx db.Handle, userID string) (bool, error) {
	n, err := New(db.Q(tx)).UserExists(ctx, userID)
	if err != nil {
		return false, fmt.Errorf("read user: %w", err)
	}
	return n > 0, nil
}
