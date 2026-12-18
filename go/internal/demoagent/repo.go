// Package demoagent is the integration with the demo agent: an external service that chats over the data of a sample
// project. The core creates that project with sample spans, and opens an embed session for the iframe of the `/demo`
// page: it registers the project and its keys with the service, and signs a short token. The protocol (the service API
// and the embed token) is owned by the core.
package demoagent

import (
	"context"
	"errors"
	"fmt"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/db"
)

// loadDemo is the id of the live demo project of the tenant; false when there is none.
func loadDemo(ctx context.Context, tx db.TenantTx, tenantID string) (string, bool, error) {
	id, err := New(db.Q(tx)).FindLiveDemo(ctx, tenantID)
	if errors.Is(err, db.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, fmt.Errorf("find demo project: %w", err)
	}
	return id, true, nil
}

// findEnvironment is the id of the live environment of a project with that slug; false when there is none.
func findEnvironment(ctx context.Context, tx db.TenantTx, tenantID, projectID, slug string) (string, bool, error) {
	id, err := New(db.Q(tx)).FindLiveEnvironmentBySlug(ctx, FindLiveEnvironmentBySlugParams{TenantID: tenantID, ProjectID: projectID, Slug: slug})
	if errors.Is(err, db.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, fmt.Errorf("find environment: %w", err)
	}
	return id, true, nil
}
