package evals

import (
	"context"
	"errors"
	"fmt"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/apierr"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/db"
)

// requireProject is a NOT_FOUND domain error when the tenant has no live project of that id.
func requireProject(ctx context.Context, tx db.TenantTx, tenantID, projectID string) error {
	found, err := New(db.Q(tx)).ProjectExists(ctx, ProjectExistsParams{TenantID: tenantID, ID: projectID})
	if err != nil {
		return fmt.Errorf("project exists: %w", err)
	}
	if !found {
		return apierr.NewNotFound(projectNotFoundMessage)
	}
	return nil
}

// list returns the fields of a project in their order.
func list(ctx context.Context, tx db.TenantTx, tenantID, projectID string, includeArchived bool) ([]ScoreConfig, error) {
	rows, err := New(db.Q(tx)).ListScoreConfigs(ctx, ListScoreConfigsParams{
		TenantID: tenantID, ProjectID: projectID, IncludeArchived: includeArchived,
	})
	if err != nil {
		return nil, fmt.Errorf("list score fields: %w", err)
	}
	return rows, nil
}

// lockActive serializes, until the transaction ends, the writers that add an active field to the project.
func lockActive(ctx context.Context, tx db.TenantTx, projectID string) error {
	if err := New(db.Q(tx)).LockScoreConfigs(ctx, "score_fields:"+projectID); err != nil {
		return fmt.Errorf("lock score fields: %w", err)
	}
	return nil
}

// totals gives the active fields of the project and the position after its last field.
func totals(ctx context.Context, tx db.TenantTx, tenantID, projectID string) (ScoreConfigTotalsRow, error) {
	row, err := New(db.Q(tx)).ScoreConfigTotals(ctx, ScoreConfigTotalsParams{TenantID: tenantID, ProjectID: projectID})
	if err != nil {
		return ScoreConfigTotalsRow{}, fmt.Errorf("score field totals: %w", err)
	}
	return row, nil
}

// insert inserts a field; a name the project has is a CONFLICT.
func insert(ctx context.Context, tx db.TenantTx, p InsertScoreConfigParams) (ScoreConfig, error) {
	row, err := New(db.Q(tx)).InsertScoreConfig(ctx, p)
	if constraint, ok := db.UniqueViolation(err); ok && constraint == "score_config_name_uq" {
		return ScoreConfig{}, apierr.NewConflict(nameTakenMessage)
	}
	if err != nil {
		return ScoreConfig{}, fmt.Errorf("insert score field: %w", err)
	}
	return row, nil
}

// find returns one field of the project, or a NOT_FOUND domain error.
func find(ctx context.Context, tx db.TenantTx, tenantID, projectID, configID string) (ScoreConfig, error) {
	row, err := New(db.Q(tx)).GetScoreConfig(ctx, GetScoreConfigParams{TenantID: tenantID, ProjectID: projectID, ID: configID})
	return one(row, err, "get score field")
}

// update applies a patch to a field; NOT_FOUND when the project has no such field.
func update(ctx context.Context, tx db.TenantTx, p UpdateScoreConfigParams) (ScoreConfig, error) {
	row, err := New(db.Q(tx)).UpdateScoreConfig(ctx, p)
	return one(row, err, "update score field")
}

// setArchived archives or restores a field; NOT_FOUND when the project has no such field.
func setArchived(ctx context.Context, tx db.TenantTx, p SetScoreConfigArchivedParams) (ScoreConfig, error) {
	row, err := New(db.Q(tx)).SetScoreConfigArchived(ctx, p)
	return one(row, err, "archive score field")
}

// one maps the result of a query on one field: no row is NOT_FOUND.
func one(row ScoreConfig, err error, what string) (ScoreConfig, error) {
	if errors.Is(err, db.ErrNoRows) {
		return ScoreConfig{}, apierr.NewNotFound(fieldNotFoundMessage)
	}
	if err != nil {
		return ScoreConfig{}, fmt.Errorf("%s: %w", what, err)
	}
	return row, nil
}
