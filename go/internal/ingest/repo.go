package ingest

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/ledger"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/db"
)

// spansInMonth is the spans an organization ingested in the UTC month of at.
func spansInMonth(ctx context.Context, tx db.TenantTx, tenantID string, at time.Time) (int64, error) {
	start, next := MonthBounds(at)
	total, err := New(db.Q(tx)).SumMonthSpans(ctx, SumMonthSpansParams{TenantID: tenantID, MonthStart: start, NextMonth: next})
	if err != nil {
		return 0, fmt.Errorf("sum month spans: %w", err)
	}
	return total, nil
}

// mergeIgnored adds tally to the stored ignored attributes of the environment: the row is read FOR UPDATE and written
// back merged, so concurrent writes of several processes queue on the row lock and none is lost.
func mergeIgnored(ctx context.Context, tx db.TenantTx, c ledger.Context, tally *Tally, now time.Time) error {
	q := New(db.Q(tx))
	raw, err := q.LockIgnoredAttributes(ctx, LockIgnoredAttributesParams{TenantID: c.TenantID, EnvironmentID: c.EnvironmentID})
	if errors.Is(err, db.ErrNoRows) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("lock ignored attributes: %w", err)
	}
	var stored *Stored
	if json.Unmarshal(raw, &stored) != nil {
		stored = nil
	}
	merged, err := json.Marshal(MergeStored(stored, tally, now))
	if err != nil {
		return fmt.Errorf("encode ignored attributes: %w", err)
	}
	if err := q.SetIgnoredAttributes(ctx, SetIgnoredAttributesParams{IgnoredAttributes: merged, TenantID: c.TenantID, EnvironmentID: c.EnvironmentID}); err != nil {
		return fmt.Errorf("set ignored attributes: %w", err)
	}
	return nil
}

// refusedData reports whether the database refused the data itself (a data exception or a broken constraint): the same
// write would be refused again.
func refusedData(err error) bool {
	code := db.ErrorCode(err)
	return strings.HasPrefix(code, "22") || strings.HasPrefix(code, "23")
}
