package llmconnections

import (
	"context"
	"fmt"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/apierr"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/db"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/lookup"
)

// requireProject is a NOT_FOUND domain error when the tenant has no live project of that id.
func requireProject(ctx context.Context, tx db.TenantTx, tenantID, projectID string) error {
	id, err := New(db.Q(tx)).LiveProject(ctx, LiveProjectParams{TenantID: tenantID, ID: projectID})
	_, err = lookup.Or(id, err, "find project", apierr.NewNotFound(projectNotFoundMessage))
	return err
}

// list returns the connections of a project, oldest first.
func list(ctx context.Context, tx db.TenantTx, tenantID, projectID string) ([]LlmConnection, error) {
	rows, err := New(db.Q(tx)).ListConnections(ctx, ListConnectionsParams{TenantID: tenantID, ProjectID: projectID})
	if err != nil {
		return nil, fmt.Errorf("list model connections: %w", err)
	}
	return rows, nil
}

// find returns one connection of the project, or a NOT_FOUND domain error. With forUpdate the row is held until the
// transaction ends.
func find(ctx context.Context, tx db.TenantTx, key GetConnectionParams, forUpdate bool) (LlmConnection, error) {
	queries := New(db.Q(tx))
	read := queries.GetConnection
	if forUpdate {
		read = func(ctx context.Context, p GetConnectionParams) (LlmConnection, error) {
			return queries.GetConnectionForUpdate(ctx, GetConnectionForUpdateParams(p))
		}
	}
	row, err := read(ctx, key)
	return lookup.Or(row, err, "get model connection", apierr.NewNotFound(connectionNotFoundMessage))
}

// insert inserts a connection; a name the project has is a CONFLICT.
func insert(ctx context.Context, tx db.TenantTx, p InsertConnectionParams) (LlmConnection, error) {
	row, err := New(db.Q(tx)).InsertConnection(ctx, p)
	return written(row, err, "insert model connection")
}

// update writes the changed connection; a name the project has is a CONFLICT.
func update(ctx context.Context, tx db.TenantTx, p UpdateConnectionParams) (LlmConnection, error) {
	row, err := New(db.Q(tx)).UpdateConnection(ctx, p)
	return written(row, err, "update model connection")
}

// written maps the result of a write of one connection.
func written(row LlmConnection, err error, what string) (LlmConnection, error) {
	if constraint, ok := db.UniqueViolation(err); ok && constraint == "llm_connection_name_uq" {
		return LlmConnection{}, apierr.NewConflict(nameTakenMessage)
	}
	return lookup.Or(row, err, what, apierr.NewNotFound(connectionNotFoundMessage))
}

// touch records that the connection was used now.
func touch(ctx context.Context, tx db.TenantTx, tenantID, projectID, id string) error {
	if err := New(db.Q(tx)).TouchConnection(ctx, TouchConnectionParams{TenantID: tenantID, ProjectID: projectID, ID: id}); err != nil {
		return fmt.Errorf("touch model connection: %w", err)
	}
	return nil
}

// remove deletes a connection; NOT_FOUND when the project has no such connection.
func remove(ctx context.Context, tx db.TenantTx, tenantID, projectID, id string) error {
	n, err := New(db.Q(tx)).DeleteConnection(ctx, DeleteConnectionParams{TenantID: tenantID, ProjectID: projectID, ID: id})
	if err != nil {
		return fmt.Errorf("delete model connection: %w", err)
	}
	if n == 0 {
		return apierr.NewNotFound(connectionNotFoundMessage)
	}
	return nil
}
