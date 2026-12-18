// Package projects is the projects module: the isolation boundary inside a tenant.
package projects

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/db"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/domainerr"
)

// list returns the projects of the tenant, newest first; only onlyProjectID when it is not empty.
func list(ctx context.Context, tx db.TenantTx, tenantID, onlyProjectID string) ([]Project, error) {
	var only *string
	if onlyProjectID != "" {
		only = &onlyProjectID
	}
	rows, err := New(db.Q(tx)).ListProjects(ctx, ListProjectsParams{TenantID: tenantID, OnlyProjectID: only})
	if err != nil {
		return nil, fmt.Errorf("list projects: %w", err)
	}
	return rows, nil
}

// find returns one project of the tenant, or a NOT_FOUND domain error.
func find(ctx context.Context, tx db.TenantTx, tenantID, projectID string) (Project, error) {
	p, err := New(db.Q(tx)).GetProject(ctx, GetProjectParams{TenantID: tenantID, ID: projectID})
	if errors.Is(err, pgx.ErrNoRows) {
		return Project{}, domainerr.NotFound("Project not found")
	}
	if err != nil {
		return Project{}, fmt.Errorf("get project: %w", err)
	}
	return p, nil
}
