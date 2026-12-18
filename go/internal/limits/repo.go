package limits

import (
	"context"
	"fmt"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/db"
)

// readMonthSpans is the spans an organization ingested in the UTC month of at.
func readMonthSpans(ctx context.Context, tx db.TenantTx, tenantID string, at time.Time) (int64, error) {
	total, err := New(db.Q(tx)).SumMonthSpans(ctx, SumMonthSpansParams{
		TenantID: tenantID, MonthStart: dateText(UTCMonthStart(at)), NextMonthStart: dateText(NextUTCMonthStart(at)),
	})
	if err != nil {
		return 0, fmt.Errorf("sum month spans: %w", err)
	}
	return total, nil
}

// readDailyUsed is the units of the named per-day limit used on the UTC day of at.
func readDailyUsed(ctx context.Context, tx db.TenantTx, tenantID string, name Name, at time.Time) (int64, error) {
	used, err := New(db.Q(tx)).UsedOnDay(ctx, UsedOnDayParams{TenantID: tenantID, Name: string(name), Period: dateText(at)})
	if err != nil {
		return 0, fmt.Errorf("read daily usage: %w", err)
	}
	return used, nil
}

// takeUnit takes one unit of the named per-day limit; false, and nothing taken, when it is used up.
func takeUnit(ctx context.Context, tx db.TenantTx, tenantID string, name Name, at time.Time, limit int64) (bool, error) {
	n, err := New(db.Q(tx)).TakeDailyUnit(ctx, TakeDailyUnitParams{
		TenantID: tenantID, Name: string(name), Period: dateText(at), MaxUnits: limit,
	})
	if err != nil {
		return false, fmt.Errorf("take daily unit: %w", err)
	}
	return n > 0, nil
}

// CountSpans adds spans to the month counter of an environment. Call it in the append transaction, after the head
// row is locked.
func CountSpans(ctx context.Context, tx db.TenantTx, tenantID, projectID, environmentID string, at time.Time, spans int64) error {
	err := New(db.Q(tx)).CountSpans(ctx, CountSpansParams{
		TenantID: tenantID, ProjectID: projectID, EnvironmentID: environmentID, Month: dateText(UTCMonthStart(at)), Spans: spans,
	})
	if err != nil {
		return fmt.Errorf("count spans: %w", err)
	}
	return nil
}

// SerializeByLimit serializes, per organization, the writers that count a limit before they insert: it takes a
// transaction-scoped advisory lock keyed by organization and limit name. Call it before the count, so concurrent
// requests cannot all read the same count and pass together. The caller skips it for a limit with no value.
func SerializeByLimit(ctx context.Context, tx db.TenantTx, tenantID string, name Name) error {
	if err := New(db.Q(tx)).SerializeByLimit(ctx, string(name)+":"+tenantID); err != nil {
		return fmt.Errorf("serialize by limit: %w", err)
	}
	return nil
}

// dateText is the UTC calendar day of at as `YYYY-MM-DD`, the text the queries turn into a date.
func dateText(at time.Time) string { return at.UTC().Format(time.DateOnly) }
