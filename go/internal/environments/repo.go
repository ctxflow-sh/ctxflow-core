// Package environments is the environments of a project: where a deployment of the customer's agent sends its data.
// An environment has its ingest status, its settings, and a life cycle (soft delete, restore, "delete now") that the
// purge module carries out.
package environments

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/apierr"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/db"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/wire"
)

const (
	projectNotFound     = "Project not found"
	environmentNotFound = "Environment not found"
)

// assertProjectLive is NOT_FOUND unless the project is a live project of the tenant. With lock the row is also locked
// FOR SHARE until the end of the transaction (see LockProjectShared).
func assertProjectLive(ctx context.Context, tx db.TenantTx, tenantID, projectID string, lock bool) error {
	q := New(db.Q(tx))
	var err error
	if lock {
		_, err = q.LockProjectShared(ctx, LockProjectSharedParams{TenantID: tenantID, ID: projectID})
	} else {
		_, err = q.ListProjectLive(ctx, ListProjectLiveParams{TenantID: tenantID, ID: projectID})
	}
	if errors.Is(err, db.ErrNoRows) {
		return apierr.NewNotFound(projectNotFound)
	}
	if err != nil {
		return fmt.Errorf("find project: %w", err)
	}
	return nil
}

// insert inserts an environment; a name (slug) in use in the project is a CONFLICT.
func insert(ctx context.Context, tx db.TenantTx, p InsertEnvironmentParams) (Environment, error) {
	row, err := New(db.Q(tx)).InsertEnvironment(ctx, p)
	if _, ok := db.UniqueViolation(err); ok {
		return Environment{}, apierr.NewConflict("An environment with this name already exists")
	}
	if err != nil {
		return Environment{}, fmt.Errorf("insert environment: %w", err)
	}
	return row, nil
}

// rename renames an environment; NOT_FOUND when the project has none with that id.
func rename(ctx context.Context, tx db.TenantTx, p RenameEnvironmentParams) (Environment, error) {
	row, err := New(db.Q(tx)).RenameEnvironment(ctx, p)
	if errors.Is(err, db.ErrNoRows) {
		return Environment{}, apierr.NewNotFound(environmentNotFound)
	}
	if err != nil {
		return Environment{}, fmt.Errorf("rename environment: %w", err)
	}
	return row, nil
}

// exists says whether the project has a live environment with that id.
func exists(ctx context.Context, tx db.TenantTx, tenantID, projectID, environmentID string) (bool, error) {
	_, err := New(db.Q(tx)).FindEnvironmentID(ctx, FindEnvironmentIDParams{TenantID: tenantID, ProjectID: projectID, ID: environmentID})
	if errors.Is(err, db.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("find environment: %w", err)
	}
	return true, nil
}

// readSettings returns the ledger retention of an environment; NOT_FOUND when there is none.
func readSettings(ctx context.Context, tx db.TenantTx, tenantID, projectID, environmentID string) (*int32, error) {
	days, err := New(db.Q(tx)).ReadEnvironmentSettings(ctx, ReadEnvironmentSettingsParams{TenantID: tenantID, ProjectID: projectID, ID: environmentID})
	if errors.Is(err, db.ErrNoRows) {
		return nil, apierr.NewNotFound(environmentNotFound)
	}
	if err != nil {
		return nil, fmt.Errorf("read environment settings: %w", err)
	}
	return days, nil
}

// updateSettings sets the ledger retention of an environment; NOT_FOUND when there is none.
func updateSettings(ctx context.Context, tx db.TenantTx, tenantID, projectID, environmentID string, days *int) (*int32, error) {
	out, err := New(db.Q(tx)).UpdateEnvironmentSettings(ctx, UpdateEnvironmentSettingsParams{
		TenantID: tenantID, ProjectID: projectID, ID: environmentID, LedgerRetentionDays: wire.Int32Ptr(days),
	})
	if errors.Is(err, db.ErrNoRows) {
		return nil, apierr.NewNotFound(environmentNotFound)
	}
	if err != nil {
		return nil, fmt.Errorf("update environment settings: %w", err)
	}
	return out, nil
}

// StatusRow is an environment with its ingest status.
type StatusRow struct {
	ID        string
	ProjectID string
	Name      string
	Slug      string
	CreatedAt time.Time
	status    status
}

// readStatuses reads the environments of a project with their ingest status. The keys come in one query for the whole
// project, and the signals in one per environment.
// readStatuses is the status of every environment of a project, or only of the environment `only` (nil: all).
func readStatuses(ctx context.Context, tx db.TenantTx, tenantID, projectID string, only *string, role string, now time.Time) ([]StatusRow, error) {
	q := New(db.Q(tx))
	envs, err := q.ListEnvironments(ctx, ListEnvironmentsParams{TenantID: tenantID, ProjectID: projectID, Only: only})
	if err != nil {
		return nil, fmt.Errorf("list environments: %w", err)
	}
	keyRows, err := q.ListProjectKeys(ctx, ListProjectKeysParams{TenantID: tenantID, ProjectID: projectID, Only: only})
	if err != nil {
		return nil, fmt.Errorf("list keys: %w", err)
	}
	keys := map[string][]keySummary{}
	for _, k := range keyRows {
		keys[k.EnvironmentID] = append(keys[k.EnvironmentID], keySummary{
			id: k.ID, name: k.Name, lastUsedAt: k.LastUsedAt, revokedAt: k.RevokedAt, lastRejectedAt: k.LastRejectedAt,
			rejectionWhy: k.LastRejectionReason,
		})
	}
	out := make([]StatusRow, len(envs))
	for i, e := range envs {
		seen, err := signalsSeen(ctx, q, tenantID, projectID, e.ID)
		if err != nil {
			return nil, err
		}
		out[i] = StatusRow{
			ID: e.ID, ProjectID: e.ProjectID, Name: e.Name, Slug: e.Slug, CreatedAt: e.CreatedAt,
			status: statusOf(e.Slug, keys[e.ID], seen, canReadKeys(role), now),
		}
	}
	return out, nil
}

// signalsSeen is the newest time each signal was seen in the environment.
func signalsSeen(ctx context.Context, q *Queries, tenantID, projectID, environmentID string) (map[string]time.Time, error) {
	rows, err := q.ReadSignals(ctx, ReadSignalsParams{TenantID: tenantID, ProjectID: projectID, EnvironmentID: environmentID})
	if err != nil {
		return nil, fmt.Errorf("read signals: %w", err)
	}
	seen := map[string]time.Time{}
	for _, r := range rows {
		if r.LastSeen.Valid {
			seen[r.Signal] = r.LastSeen.Time
		}
	}
	return seen, nil
}
