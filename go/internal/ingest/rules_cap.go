package ingest

import (
	"math"
	"strconv"
	"strings"
	"time"
)

// HardCap is the number of spans per month at which ingestion stops (CTXFLOW_LIMITS_SPANS_PER_MONTH times
// CTXFLOW_LIMITS_SPANS_HARD_CAP_FACTOR), or false when either is unset or invalid. Ingest fails open: a configuration
// error never drops data.
func HardCap(getenv func(string) string) (int64, bool) {
	quota, err := strconv.ParseInt(strings.TrimSpace(getenv("CTXFLOW_LIMITS_SPANS_PER_MONTH")), 10, 64)
	if err != nil || quota < 1 {
		return 0, false
	}
	factor, err := strconv.ParseFloat(strings.TrimSpace(getenv("CTXFLOW_LIMITS_SPANS_HARD_CAP_FACTOR")), 64)
	if err != nil || math.IsNaN(factor) || math.IsInf(factor, 0) || factor < 1 {
		return 0, false
	}
	return int64(math.Ceil(float64(quota) * factor)), true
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
