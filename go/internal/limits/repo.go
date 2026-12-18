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

// dateText is the UTC calendar day of at as `YYYY-MM-DD`, the text the queries turn into a date.
func dateText(at time.Time) string { return at.UTC().Format(time.DateOnly) }
