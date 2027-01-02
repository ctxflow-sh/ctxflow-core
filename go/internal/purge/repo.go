// Package purge is the soft delete of environments and projects: mark, restore, "delete now" and the sweep that
// deletes for good once the grace period is over. The database functions (ctxflow_mark_deleted and its siblings) do the
// work in the caller's transaction; this package calls them and gives the refusals their errors.
package purge

import (
	"context"
	"fmt"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/apierr"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/db"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/ptrx"
)

// MarkedDeleted is when something was marked deleted and when the sweep may start on it.
type MarkedDeleted struct {
	DeletedAt  time.Time
	PurgeAfter time.Time
}

// Pending is an environment or a project in its grace period.
type Pending struct {
	ID         string
	Name       string
	DeletedAt  time.Time
	PurgeAfter time.Time
	// Purging is true when "delete now" was confirmed: it can no longer be restored.
	Purging bool
}

// Impact is what a delete takes with it. A nil count is one the scope cannot hold.
type Impact struct {
	Projects      *int64
	Environments  *int64
	Spans         int64
	ActiveAPIKeys int64
	LastIngestAt  *time.Time
}

// due is a target the database lists as past its grace period.
type due struct {
	scope         string
	tenantID      string
	projectID     string
	environmentID string
}

// readMark calls ctxflow_mark_deleted; false when the live target does not exist.
func readMark(ctx context.Context, tx db.TenantTx, scope Scope, t Target, requestedBy string) (MarkedDeleted, bool, error) {
	at, err := New(db.Q(tx)).MarkDeleted(ctx, MarkDeletedParams{
		Scope: string(scope), TenantID: t.TenantID, ProjectID: ptrx.NilIfZero(t.ProjectID), EnvironmentID: ptrx.NilIfZero(t.EnvironmentID),
		RequestedBy: requestedBy,
	})
	if err != nil {
		return MarkedDeleted{}, false, fmt.Errorf("mark deleted: %w", err)
	}
	if !at.Valid {
		return MarkedDeleted{}, false, nil
	}
	return MarkedDeleted{DeletedAt: at.Time, PurgeAfter: GraceEnd(at.Time)}, true, nil
}

// readCancel calls ctxflow_cancel_deletion and returns its status.
func readCancel(ctx context.Context, tx db.TenantTx, scope Scope, t Target, cancelledBy string) (string, error) {
	status, err := New(db.Q(tx)).CancelDeletion(ctx, CancelDeletionParams{
		Scope: string(scope), TenantID: t.TenantID, ProjectID: ptrx.NilIfZero(t.ProjectID), EnvironmentID: ptrx.NilIfZero(t.EnvironmentID),
		CancelledBy: cancelledBy,
	})
	if err != nil {
		return "", fmt.Errorf("cancel deletion: %w", err)
	}
	return status, nil
}

// readExpedite calls ctxflow_expedite_deletion and returns its status.
func readExpedite(ctx context.Context, tx db.TenantTx, scope Scope, t Target, expeditedBy string) (string, error) {
	status, err := New(db.Q(tx)).ExpediteDeletion(ctx, ExpediteDeletionParams{
		Scope: string(scope), TenantID: t.TenantID, ProjectID: ptrx.NilIfZero(t.ProjectID), EnvironmentID: ptrx.NilIfZero(t.EnvironmentID),
		ExpeditedBy: expeditedBy,
	})
	if err != nil {
		return "", fmt.Errorf("expedite deletion: %w", err)
	}
	return status, nil
}

// listPending lists the environments of a project, or the projects of the tenant, in their grace period.
func listPending(ctx context.Context, tx db.TenantTx, scope Scope, tenantID, projectID string) ([]Pending, error) {
	rows, err := New(db.Q(tx)).ListPendingDeletions(ctx, ListPendingDeletionsParams{
		Scope: string(scope), TenantID: tenantID, ProjectID: ptrx.NilIfZero(projectID),
	})
	if err != nil {
		return nil, fmt.Errorf("list pending deletions: %w", err)
	}
	out := make([]Pending, len(rows))
	for i, r := range rows {
		out[i] = Pending{ID: r.ID, Name: r.Name, DeletedAt: r.DeletedAt.Time, PurgeAfter: GraceEnd(r.DeletedAt.Time), Purging: r.Purging}
	}
	return out, nil
}

// readPendingImpact reads what a "delete now" takes, for something that is pending deletion.
func readPendingImpact(ctx context.Context, tx db.TenantTx, scope Scope, t Target, userID string) (Impact, error) {
	row, err := New(db.Q(tx)).PendingImpact(ctx, PendingImpactParams{
		Scope: string(scope), TenantID: t.TenantID, ProjectID: ptrx.NilIfZero(t.ProjectID), EnvironmentID: ptrx.NilIfZero(t.EnvironmentID),
		UserID: ptrx.NilIfZero(userID),
	})
	if err != nil {
		return Impact{}, fmt.Errorf("pending impact: %w", err)
	}
	switch row.Status {
	case "ok":
	case "forbidden":
		return Impact{}, apierr.NewForbidden("Forbidden")
	case "not_pending":
		return Impact{}, notFound(scope)
	default:
		return Impact{}, fmt.Errorf("pending impact: unknown status %q", row.Status)
	}
	out := Impact{Spans: row.Spans, ActiveAPIKeys: row.ActiveKeys}
	if row.HasProjects {
		out.Projects = &row.Projects
	}
	if row.HasEnvironments {
		out.Environments = &row.Environments
	}
	if row.LastIngest.Valid {
		out.LastIngestAt = &row.LastIngest.Time
	}
	return out, nil
}

// deleteImpact counts what deleting a live project or environment removes; NOT_FOUND when it is missing or deleted.
func deleteImpact(ctx context.Context, tx db.TenantTx, scope Scope, t Target) (Impact, error) {
	q := New(db.Q(tx))
	row, err := q.CountCovered(ctx, CountCoveredParams{
		TenantID: t.TenantID, ProjectID: ptrx.NilIfZero(t.ProjectID), EnvironmentID: ptrx.NilIfZero(t.EnvironmentID),
	})
	if err != nil {
		return Impact{}, fmt.Errorf("count covered: %w", err)
	}
	// A project with no live environment still exists; an environment that is not live does not.
	if scope == ScopeEnvironment && row.Environments == 0 {
		return Impact{}, notFound(scope)
	}
	if scope == ScopeProject {
		found, err := q.ProjectExists(ctx, ProjectExistsParams{ProjectID: t.ProjectID, TenantID: t.TenantID})
		if err != nil {
			return Impact{}, fmt.Errorf("project exists: %w", err)
		}
		if !found {
			return Impact{}, notFound(scope)
		}
	}
	out := Impact{Spans: row.Spans, ActiveAPIKeys: row.Keys}
	if scope == ScopeProject {
		out.Environments = &row.Environments
	}
	if row.LastIngest.Valid {
		out.LastIngestAt = &row.LastIngest.Time
	}
	return out, nil
}

// readDue lists what is past its grace period, environments first.
func readDue(ctx context.Context, tx db.Unscoped, limit int32) ([]due, error) {
	rows, err := New(db.Q(tx)).ListDue(ctx, limit)
	if err != nil {
		return nil, fmt.Errorf("list due: %w", err)
	}
	out := make([]due, len(rows))
	for i, r := range rows {
		out[i] = due{scope: r.Scope, tenantID: r.TenantID, projectID: r.ProjectID, environmentID: r.EnvironmentID}
	}
	return out, nil
}

// runStep does one bounded step on a target and reports the rows it deleted and whether the target is gone.
func runStep(ctx context.Context, tx db.Unscoped, d due, batch int32) (rows int64, finished bool, err error) {
	row, err := New(db.Q(tx)).PurgeStep(ctx, PurgeStepParams{
		Scope: d.scope, TenantID: d.tenantID, ProjectID: ptrx.NilIfZero(d.projectID), EnvironmentID: ptrx.NilIfZero(d.environmentID), Batch: batch,
	})
	if err != nil {
		return 0, false, fmt.Errorf("purge step: %w", err)
	}
	return row.RowsDeleted, row.Finished, nil
}

// readTargetName is the name of a live target, "" when there is none.
func readTargetName(ctx context.Context, tx db.TenantTx, scope Scope, t Target) (string, error) {
	name, err := New(db.Q(tx)).LiveTargetName(ctx, LiveTargetNameParams{
		Scope: string(scope), TenantID: t.TenantID, ProjectID: t.ProjectID, EnvironmentID: t.EnvironmentID,
	})
	if err != nil {
		return "", fmt.Errorf("read the name of the target: %w", err)
	}
	return name, nil
}
