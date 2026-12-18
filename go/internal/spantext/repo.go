package spantext

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/ledger"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/db"
)

// readStoresText is the "Store text" setting of the project (false when the project is gone). One short read.
func readStoresText(ctx context.Context, tx db.TenantTx, tenantID, projectID string) (bool, error) {
	on, err := New(db.Q(tx)).StoresText(ctx, StoresTextParams{TenantID: tenantID, ProjectID: projectID})
	if errors.Is(err, db.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("read store text: %w", err)
	}
	return on, nil
}

// readStoresTextLocked reads the "Store text" setting FOR SHARE inside the append transaction.
func readStoresTextLocked(ctx context.Context, tx db.TenantTx, c ledger.Context) (bool, error) {
	on, err := New(db.Q(tx)).LockStoresText(ctx, LockStoresTextParams{TenantID: c.TenantID, ProjectID: c.ProjectID})
	if errors.Is(err, db.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("lock store text: %w", err)
	}
	return on, nil
}

// insertRows inserts the rows, in batches.
func insertRows(ctx context.Context, tx db.TenantTx, c ledger.Context, rows []Row) error {
	for start := 0; start < len(rows); start += ledger.InsertBatch {
		text, err := json.Marshal(rows[start:min(start+ledger.InsertBatch, len(rows))])
		if err != nil {
			return fmt.Errorf("encode texts: %w", err)
		}
		if err := New(db.Q(tx)).InsertSpanTexts(ctx, InsertSpanTextsParams{
			TenantID: c.TenantID, ProjectID: c.ProjectID, EnvironmentID: c.EnvironmentID, Rows: text,
		}); err != nil {
			return fmt.Errorf("insert texts: %w", err)
		}
	}
	return nil
}
