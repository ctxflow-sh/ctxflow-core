package spantext

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"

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

// insertContents stores the contents the rows of this request point to: those already there are marked as seen, the
// others are inserted. contents are in hash order. All are touched before any is inserted: with a touch and an insert
// per batch, two appends that share contents could each wait for the other across a batch boundary.
func insertContents(ctx context.Context, tx db.TenantTx, c ledger.Context, contents []Content) error {
	q := New(db.Q(tx))
	for batch := range slices.Chunk(contents, ledger.InsertBatch) {
		hashes := make([][]byte, len(batch))
		for i, content := range batch {
			hashes[i] = content.Hash
		}
		if err := q.TouchSpanTextContents(ctx, TouchSpanTextContentsParams{
			TenantID: c.TenantID, ProjectID: c.ProjectID, EnvironmentID: c.EnvironmentID, Hashes: hashes,
		}); err != nil {
			return fmt.Errorf("touch text contents: %w", err)
		}
	}
	for batch := range slices.Chunk(contents, ledger.InsertBatch) {
		text, err := json.Marshal(batch)
		if err != nil {
			return fmt.Errorf("encode text contents: %w", err)
		}
		if err := q.InsertSpanTextContents(ctx, InsertSpanTextContentsParams{
			TenantID: c.TenantID, ProjectID: c.ProjectID, EnvironmentID: c.EnvironmentID, Rows: text,
		}); err != nil {
			return fmt.Errorf("insert text contents: %w", err)
		}
	}
	return nil
}

// insertRows inserts the rows, in batches.
func insertRows(ctx context.Context, tx db.TenantTx, c ledger.Context, rows []Row) error {
	for batch := range slices.Chunk(rows, ledger.InsertBatch) {
		text, err := json.Marshal(batch)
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
