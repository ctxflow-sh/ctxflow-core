package projectscope

import (
	"context"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/apierr"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/db"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/lookup"
)

// require is a NOT_FOUND domain error when the tenant has no live project of that id.
func require(ctx context.Context, tx db.TenantTx, tenantID, projectID string) error {
	id, err := New(db.Q(tx)).LiveProject(ctx, LiveProjectParams{TenantID: tenantID, ID: projectID})
	_, err = lookup.Or(id, err, "find project", apierr.NewNotFound("Project not found"))
	return err
}
