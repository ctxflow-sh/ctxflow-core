// Package entitlements says what a tenant may use: the count limits of its plan.
//
// Only the limits of the configuration (CTXFLOW_LIMITS_*) exist so far: a license grant, with its plan and paid
// features, arrives with the license module (see Service.For).
package entitlements

import (
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/apierr"
)

// The names of the limits. The code carries names, never figures: the value of each comes from the configuration, and
// no value means no limit.
const (
	ProjectsMax      = "projects.max"
	RetentionMaxDays = "retention.max_days"
)

// limitConfig is the environment variable and the accepted values of a limit.
type limitConfig struct {
	name    string
	env     string
	integer bool
	min     float64
	rule    string
}

var configured = []limitConfig{
	{"spans.per_month", "CTXFLOW_LIMITS_SPANS_PER_MONTH", true, 1, "a positive integer"},
	{"spans.hard_cap_factor", "CTXFLOW_LIMITS_SPANS_HARD_CAP_FACTOR", false, 1, "a number of at least 1"},
	{"export.per_day", "CTXFLOW_LIMITS_EXPORT_PER_DAY", true, 1, "a positive integer"},
	{"members.max", "CTXFLOW_LIMITS_MEMBERS_MAX", true, 1, "a positive integer"},
	{ProjectsMax, "CTXFLOW_LIMITS_PROJECTS_MAX", true, 1, "a positive integer"},
	{RetentionMaxDays, "CTXFLOW_LIMITS_RETENTION_MAX_DAYS", true, 1, "a positive integer"},
}

// Limits are the values of the limits that are set, by name. A name that is absent has no limit.
type Limits map[string]float64

// LimitsFromEnv reads the limits from the environment (getenv is os.Getenv). An empty or unset variable is no limit; a
// value that is set and invalid is an error naming every such variable.
func LimitsFromEnv(getenv func(string) string) (Limits, error) {
	limits := Limits{}
	var errs []error
	for _, c := range configured {
		raw := strings.TrimSpace(getenv(c.env))
		if raw == "" {
			continue
		}
		n, err := strconv.ParseFloat(raw, 64)
		if err != nil || math.IsInf(n, 0) || math.IsNaN(n) || n < c.min || (c.integer && n != math.Trunc(n)) {
			errs = append(errs, fmt.Errorf("%s must be %s (got %q)", c.env, c.rule, raw))
			continue
		}
		limits[c.name] = n
	}
	if len(errs) > 0 {
		return nil, fmt.Errorf("invalid limits configuration: %w", errors.Join(errs...))
	}
	return limits, nil
}

// Check is LIMIT_EXCEEDED when one more would pass the count limit; current is the count that exists. A limit
// below the current use only stops new items.
func (l Limits) Check(name string, current int) error {
	if max, ok := l[name]; ok && float64(current) >= max {
		return apierr.NewLimitExceeded(name, max)
	}
	return nil
}

// Cap is value capped at the limit; without a limit, value as it is.
func (l Limits) Cap(name string, value int) int {
	if max, ok := l[name]; ok {
		return int(math.Min(float64(value), max))
	}
	return value
}

// CapNullable is Cap for a setting where nil means "no end": the limit itself when there is one.
func (l Limits) CapNullable(name string, value *int) *int {
	max, ok := l[name]
	if !ok {
		return value
	}
	if value == nil {
		n := int(max)
		return &n
	}
	n := l.Cap(name, *value)
	return &n
}

// CheckCeiling is LIMIT_EXCEEDED when value is above the limit (equal passes); nil is "no end", above any limit.
func (l Limits) CheckCeiling(name string, value *int) error {
	max, ok := l[name]
	if ok && (value == nil || float64(*value) > max) {
		return apierr.NewLimitExceeded(name, max)
	}
	return nil
}

// maxLedgerRetentionDays is the longest ledger retention of an environment.
const maxLedgerRetentionDays = 3650

// LedgerRetentionFromEnv is the ledger retention of a new environment, in days: CTXFLOW_LEDGER_RETENTION_DAYS, nil
// (keep forever) when unset or empty. A value that is not an integer from 1 to 3650 is an error, so that data is not
// kept forever by mistake.
func LedgerRetentionFromEnv(getenv func(string) string) (*int, error) {
	raw := strings.TrimSpace(getenv("CTXFLOW_LEDGER_RETENTION_DAYS"))
	if raw == "" {
		return nil, nil
	}
	days, err := strconv.Atoi(raw)
	if err != nil || days < 1 || days > maxLedgerRetentionDays {
		return nil, fmt.Errorf("CTXFLOW_LEDGER_RETENTION_DAYS must be an integer from 1 to %d", maxLedgerRetentionDays)
	}
	return &days, nil
}
