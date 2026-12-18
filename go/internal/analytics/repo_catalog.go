package analytics

import (
	"context"
	"fmt"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/db"
)

// catalogScope is what a catalog read looks at: the project of the tenant, one environment of it or every live one,
// the window of the retrieval time (received time of the span) and the bound of a later page.
type catalogScope struct {
	TenantID    string
	ProjectID   string
	Environment *db.Environment
	From, To    *time.Time
	AsOf        *int64
	After       *countCursor
}

func (c catalogScope) environmentID() *string {
	if c.Environment == nil {
		return nil
	}
	return &c.Environment.EnvironmentID
}

// floor is the retention floor of the environment asked for; nil project-wide, where the statement applies the floor of
// each environment.
func (c catalogScope) floor() *time.Time {
	if c.Environment == nil {
		return nil
	}
	f := c.Environment.ReceivedFrom()
	return &f
}

func (c catalogScope) cursor() (has bool, count int64, key string) {
	if c.After == nil {
		return false, 0, ""
	}
	return true, int64(c.After.Count), c.After.Key
}

// loadCatalogProjectVisible is whether the project belongs to the tenant.
func loadCatalogProjectVisible(ctx context.Context, tx db.TenantTx, tenantID, projectID string) (bool, error) {
	visible, err := New(db.Q(tx)).CatalogProjectVisible(ctx, CatalogProjectVisibleParams{TenantID: tenantID, ProjectID: projectID})
	if err != nil {
		return false, fmt.Errorf("catalog project: %w", err)
	}
	return visible, nil
}

// loadCatalogDocuments is up to limit rows of the documents page.
func loadCatalogDocuments(ctx context.Context, tx db.TenantTx, c catalogScope, limit int) ([]CatalogDocumentsRow, error) {
	has, count, key := c.cursor()
	rows, err := New(db.Q(tx)).CatalogDocuments(ctx, CatalogDocumentsParams{
		EnvFloor: c.floor(), TenantID: c.TenantID, ProjectID: c.ProjectID, EnvironmentID: c.environmentID(),
		FromAt: c.From, ToAt: c.To, AsOf: c.AsOf, HasCursor: has, AfterCount: count, AfterKey: key, RowLimit: int64(limit),
	})
	if err != nil {
		return nil, fmt.Errorf("catalog documents: %w", err)
	}
	return rows, nil
}

// loadCatalogChunks is up to limit rows of the chunks page of the document source ("" is the unknown source).
func loadCatalogChunks(ctx context.Context, tx db.TenantTx, c catalogScope, source string, limit int) ([]CatalogChunksRow, error) {
	has, count, key := c.cursor()
	rows, err := New(db.Q(tx)).CatalogChunks(ctx, CatalogChunksParams{
		EnvFloor: c.floor(), TenantID: c.TenantID, ProjectID: c.ProjectID, EnvironmentID: c.environmentID(),
		FromAt: c.From, ToAt: c.To, AsOf: c.AsOf, Source: source, HasCursor: has, AfterCount: count, AfterKey: key, RowLimit: int64(limit),
	})
	if err != nil {
		return nil, fmt.Errorf("catalog chunks: %w", err)
	}
	return rows, nil
}
