package ingest

import (
	"context"
	"fmt"
	"math"
	"strings"
	"time"
)

// limitConfig is the environment variable and the accepted values of a CTXFLOW_LIMITS_* limit.
type limitConfig struct {
	env     string
	integer bool
	rule    string
}

const (
	envSpansPerMonth = "CTXFLOW_LIMITS_SPANS_PER_MONTH"
	envHardCapFactor = "CTXFLOW_LIMITS_SPANS_HARD_CAP_FACTOR"
)

var limitConfigs = []limitConfig{
	{envSpansPerMonth, true, "a positive integer"},
	{envHardCapFactor, false, "a number of at least 1"},
	{"CTXFLOW_LIMITS_EXPORT_PER_DAY", true, "a positive integer"},
	{"CTXFLOW_LIMITS_VERIFY_PER_DAY", true, "a positive integer"},
	{"CTXFLOW_LIMITS_MEMBERS_MAX", true, "a positive integer"},
	{"CTXFLOW_LIMITS_PROJECTS_MAX", true, "a positive integer"},
	{"CTXFLOW_LIMITS_RETENTION_MAX_DAYS", true, "a positive integer"},
	{"CTXFLOW_LIMITS_SCORE_FIELDS_MAX", true, "a positive integer"},
	{"CTXFLOW_LIMITS_MODEL_TESTS_PER_DAY", true, "a positive integer"},
	{"CTXFLOW_LIMITS_MODEL_LISTS_PER_DAY", true, "a positive integer"},
	{"CTXFLOW_LIMITS_EVAL_RUN_TURNS_MAX", true, "a positive integer"},
}

// limitValue is the value of a limit read like Number() (minimum 1), false when unset, empty or invalid.
func limitValue(getenv func(string) string, c limitConfig) (float64, bool) {
	text := strings.TrimSpace(getenv(c.env))
	if text == "" {
		return 0, false
	}
	f, ok := jsNumber(text)
	if !ok || f < 1 || (c.integer && f != math.Trunc(f)) {
		return 0, false
	}
	return f, true
}

// ValidateLimits names every CTXFLOW_LIMITS_* variable that is set and invalid, so the process refuses to start.
func ValidateLimits(getenv func(string) string) error {
	var errs []string
	for _, c := range limitConfigs {
		if strings.TrimSpace(getenv(c.env)) == "" {
			continue
		}
		if _, ok := limitValue(getenv, c); !ok {
			errs = append(errs, fmt.Sprintf("%s must be %s (got %q)", c.env, c.rule, strings.TrimSpace(getenv(c.env))))
		}
	}
	if len(errs) > 0 {
		return fmt.Errorf("invalid limits configuration: %s", strings.Join(errs, "; "))
	}
	return nil
}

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
