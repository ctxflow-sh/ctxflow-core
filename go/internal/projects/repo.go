// Package projects is the projects module: the isolation boundary inside a tenant.
package projects

import (
	"context"
	"fmt"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/apierr"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/db"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/lookup"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/wire"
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
	return lookup.Or(p, err, "get project", apierr.NewNotFound(notFoundMessage))
}

// hold is find with the row locked until the transaction ends, so that what a change starts from stays true.
func hold(ctx context.Context, tx db.TenantTx, tenantID, projectID string) (Project, error) {
	if err := New(db.Q(tx)).LockProject(ctx, LockProjectParams{TenantID: tenantID, ID: projectID}); err != nil {
		return Project{}, db.Wrap(err, "lock project")
	}
	return find(ctx, tx, tenantID, projectID)
}

// notFoundMessage is the message of the 404 of a project.
const notFoundMessage = "Project not found"

// organizationDeleted share-locks the organization row and says whether it is marked deleted.
func organizationDeleted(ctx context.Context, tx db.TenantTx, tenantID string) (bool, error) {
	q := New(db.Q(tx))
	if err := q.LockOrganizationShared(ctx, tenantID); err != nil {
		return false, fmt.Errorf("lock organization: %w", err)
	}
	deleted, err := q.IsOrganizationDeleted(ctx, tenantID)
	if err != nil {
		return false, fmt.Errorf("organization deleted: %w", err)
	}
	return deleted, nil
}

// serializeByLimit serializes the concurrent creators of a limit of the tenant until the transaction ends.
func serializeByLimit(ctx context.Context, tx db.TenantTx, limit, tenantID string) error {
	if err := New(db.Q(tx)).LockByLimit(ctx, limit+":"+tenantID); err != nil {
		return fmt.Errorf("lock by limit: %w", err)
	}
	return nil
}

// countProjects counts the projects of the tenant that are live or in their grace period.
func countProjects(ctx context.Context, tx db.TenantTx, tenantID string) (int, error) {
	n, err := New(db.Q(tx)).CountLiveAndPending(ctx, tenantID)
	if err != nil {
		return 0, fmt.Errorf("count projects: %w", err)
	}
	return int(n), nil
}

// The messages of the two conflicts of insert, by the constraint that failed. NameTakenMessage is exported so that a
// caller that picks a free name can tell this conflict from the others.
const (
	NameTakenMessage  = "A project with this name already exists"
	demoExistsMessage = "The demo project already exists"
)

// insert inserts a project; a name (slug) that exists in the tenant, or a second demo, is a CONFLICT.
func insert(ctx context.Context, tx db.TenantTx, p InsertProjectParams) (Project, error) {
	row, err := New(db.Q(tx)).InsertProject(ctx, p)
	if constraint, ok := db.UniqueViolation(err); ok {
		switch constraint {
		case "project_tenant_demo_uq":
			return Project{}, apierr.NewConflict(demoExistsMessage)
		case "project_tenant_slug_uq":
			return Project{}, apierr.NewConflict(NameTakenMessage)
		}
	}
	if err != nil {
		return Project{}, fmt.Errorf("insert project: %w", err)
	}
	return row, nil
}

// insertEnvironments inserts the environments of a new project.
func insertEnvironments(ctx context.Context, tx db.TenantTx, tenantID, projectID string, retentionDays *int, envs []newEnvironment, newID func() string) error {
	q := New(db.Q(tx))
	days := wire.Int32Ptr(retentionDays)
	for _, e := range envs {
		err := q.InsertEnvironment(ctx, InsertEnvironmentParams{
			ID: newID(), TenantID: tenantID, ProjectID: projectID, Name: e.name, Slug: e.slug,
			CreatedAt: e.createdAt, LedgerRetentionDays: days,
		})
		if err != nil {
			return fmt.Errorf("insert environment: %w", err)
		}
	}
	return nil
}

// rename renames a project; NOT_FOUND when it does not exist.
func rename(ctx context.Context, tx db.TenantTx, tenantID, projectID, name string) (Project, error) {
	p, err := New(db.Q(tx)).RenameProject(ctx, RenameProjectParams{TenantID: tenantID, ID: projectID, Name: name})
	return lookup.Or(p, err, "rename project", apierr.NewNotFound(notFoundMessage))
}

// updateSettings applies a patch of the text settings; NOT_FOUND when the project does not exist.
func updateSettings(ctx context.Context, tx db.TenantTx, tenantID, projectID string, patch SettingsPatch) (UpdateProjectSettingsRow, error) {
	row, err := New(db.Q(tx)).UpdateProjectSettings(ctx, UpdateProjectSettingsParams{
		TenantID: tenantID, ID: projectID, StoreText: patch.StoreText, TextRetentionDays: wire.Int32Ptr(patch.TextRetentionDays),
	})
	return lookup.Or(row, err, "update project settings", apierr.NewNotFound(notFoundMessage))
}
