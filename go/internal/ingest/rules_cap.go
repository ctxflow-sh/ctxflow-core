package ingest

import (
	"context"
	"math"
	"time"
)

// HardCapSource says at how many spans per month an organization stops ingesting. The effective limits (license or
// environment) provide it.
type HardCapSource interface {
	// HardCap is the cap of the organization, or false for none. An error means the limits could not be read.
	HardCap(ctx context.Context, tenantID string) (int64, bool, error)
}

// HardCapFunc adapts a function that cannot fail (one that fails open and logs itself) to a HardCapSource.
type HardCapFunc func(ctx context.Context, tenantID string) (int64, bool)

// HardCap implements HardCapSource.
func (f HardCapFunc) HardCap(ctx context.Context, tenantID string) (int64, bool, error) {
	n, ok := f(ctx, tenantID)
	return n, ok, nil
}

// MonthBounds are the first day of the UTC month of at and of the next one, as `YYYY-MM-DD`.
func MonthBounds(at time.Time) (start, next string) {
	u := at.UTC()
	first := time.Date(u.Year(), u.Month(), 1, 0, 0, 0, 0, time.UTC)
	return first.Format("2006-01-02"), first.AddDate(0, 1, 0).Format("2006-01-02")
}

// RetryAfterSeconds is the whole seconds from now to the start of the next UTC month, at least 1.
func RetryAfterSeconds(now time.Time) int {
	_, next := MonthBounds(now)
	until, _ := time.Parse("2006-01-02", next)
	return max(1, int(math.Ceil(until.Sub(now).Seconds())))
}
