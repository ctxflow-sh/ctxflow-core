// Package limits holds the named limits of an organization: their configured values, the counters that
// meter them and the pure rules around them. The effective value of a limit (license first, then the
// configuration) comes from the license module; this package asks for it through a small interface.
package limits

import (
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/apierr"
)

// Name is the stable name of a limit. The code carries names, never figures: the value of each comes
// from the configuration or a license, and no value means no limit.
type Name string

// The limits.
const (
	// SpansPerMonth is the spans an organization may ingest per UTC month before the quota warning.
	SpansPerMonth Name = "spans.per_month"
	// SpansHardCapFactor multiplies SpansPerMonth to give the hard cap at which ingest answers 429.
	SpansHardCapFactor Name = "spans.hard_cap_factor"
	// SpansWarnPercent is the percent of SpansPerMonth at which the early warning starts (see WarnAtOf).
	SpansWarnPercent Name = "spans.warn_percent"
	// ExportPerDay is the manual project exports an organization may start per UTC day.
	ExportPerDay Name = "export.per_day"
	// VerifyPerDay is the evidence chain verifications an organization may start per UTC day.
	VerifyPerDay Name = "verify.per_day"
	// MembersMax is the members plus pending invitations an organization may hold.
	MembersMax Name = "members.max"
	// ProjectsMax is the projects an organization may hold, with those in their grace period after a delete.
	ProjectsMax Name = "projects.max"
	// RetentionMaxDays is the most days a ledger retention may be set to.
	RetentionMaxDays Name = "retention.max_days"
	// ScoreFieldsMax is the active score fields a project may hold.
	ScoreFieldsMax Name = "score_fields.max"
	// ModelTestsPerDay is the model connection tests an organization may run per UTC day.
	ModelTestsPerDay Name = "model_tests.per_day"
	// ModelListsPerDay is the reads of the models of a connection an organization may make per UTC day.
	ModelListsPerDay Name = "model_lists.per_day"
	// AnnotationQueuesMax is the annotation queues, archived ones aside, a project may hold.
	AnnotationQueuesMax Name = "annotation_queues.max"
	// AnnotationQueuesTotalMax is the annotation queues a project may hold, archived ones included.
	AnnotationQueuesTotalMax Name = "annotation_queues_total.max"
	// AnnotationQueueItemsMax is the turns one annotation queue may hold.
	AnnotationQueueItemsMax Name = "annotation_queue_items.max"
	// EvalRunTurnsMax is the turns one evaluator run may judge.
	EvalRunTurnsMax Name = "eval_run_turns.max"
	// ModelPricesMax is the model prices a project may hold.
	ModelPricesMax Name = "model_prices.max"
	// AlertRulesMax is the alert rules an organization may hold, in every project.
	AlertRulesMax Name = "alert_rules.max"
	// AlertTestsPerDay is the test messages of alert channels an organization may send per UTC day.
	AlertTestsPerDay Name = "alert_tests.per_day"
	// AlertDeliveriesPerDay is the alert messages an organization may have sent per UTC day.
	AlertDeliveriesPerDay Name = "alert_deliveries.per_day"
	// AuditRetentionDays is the days the audit trail of an organization is kept.
	AuditRetentionDays Name = "audit.retention_days"
)

// spec says where a limit is configured and which values it accepts.
type spec struct {
	env     string
	integer bool
	min     float64
	rule    string
	// def is the value when the variable is unset or empty; zero means no value (no limit).
	def float64
}

const (
	positiveInteger = "a positive integer"
	atLeastOne      = "a number of at least 1"
	percent         = "an integer from 1 to 100"
)

// defaultVerifyPerDay is verify.per_day when it is not configured: a verification reads the whole chain, so it is never unlimited by default.
const defaultVerifyPerDay = 20

// defaultSpansWarnPercent is spans.warn_percent when it is not configured: a UX default for the early warning.
const defaultSpansWarnPercent = 80

// defaultScoreFieldsMax is score_fields.max when it is not configured: every field of a project is offered at once.
const defaultScoreFieldsMax = 50

// defaultModelTestsPerDay is model_tests.per_day when it is not configured: a test calls another server, so it is never
// unlimited by default.
const defaultModelTestsPerDay = 100

// defaultModelListsPerDay is model_lists.per_day when it is not configured: a read of the models calls another server,
// so it is never unlimited by default.
const defaultModelListsPerDay = 500

// defaultAnnotationQueuesMax, defaultAnnotationQueuesTotalMax and defaultAnnotationQueueItemsMax bound the queues when they are not configured: a list of
// queues counts the items of every one of them.
const (
	defaultAnnotationQueuesMax      = 50
	defaultAnnotationQueuesTotalMax = 500
	defaultAnnotationQueueItemsMax  = 5000
)

// defaultEvalRunTurnsMax is eval_run_turns.max when it is not configured: a run keeps the only background worker busy
// and spends the model key of the organization, so it is never unlimited by default.
const defaultEvalRunTurnsMax = 1000

// defaultModelPricesMax is model_prices.max when it is not configured: every read of a cost loads all the prices of the
// project.
const defaultModelPricesMax = 500

// defaultAlertTestsPerDay and defaultAlertDeliveriesPerDay are the limits of the alert messages when they are not
// configured: each one calls another server or sends email, so they are never unlimited by default.
const (
	defaultAlertTestsPerDay      = 100
	defaultAlertDeliveriesPerDay = 1000
)

// defaultAuditRetentionDays is audit.retention_days when it is not configured: the trail is never kept forever by default.
const defaultAuditRetentionDays = 90

// specs lists every limit, in the order the effective limits are reported.
var specs = []struct {
	name Name
	spec spec
}{
	{SpansPerMonth, spec{"CTXFLOW_LIMITS_SPANS_PER_MONTH", true, 1, positiveInteger, 0}},
	{SpansHardCapFactor, spec{"CTXFLOW_LIMITS_SPANS_HARD_CAP_FACTOR", false, 1, atLeastOne, 0}},
	{SpansWarnPercent, spec{"CTXFLOW_LIMITS_SPANS_WARN_PERCENT", true, 1, percent, defaultSpansWarnPercent}},
	{ExportPerDay, spec{"CTXFLOW_LIMITS_EXPORT_PER_DAY", true, 1, positiveInteger, 0}},
	{VerifyPerDay, spec{"CTXFLOW_LIMITS_VERIFY_PER_DAY", true, 1, positiveInteger, defaultVerifyPerDay}},
	{MembersMax, spec{"CTXFLOW_LIMITS_MEMBERS_MAX", true, 1, positiveInteger, 0}},
	{ProjectsMax, spec{"CTXFLOW_LIMITS_PROJECTS_MAX", true, 1, positiveInteger, 0}},
	{RetentionMaxDays, spec{"CTXFLOW_LIMITS_RETENTION_MAX_DAYS", true, 1, positiveInteger, 0}},
	{ScoreFieldsMax, spec{"CTXFLOW_LIMITS_SCORE_FIELDS_MAX", true, 1, positiveInteger, defaultScoreFieldsMax}},
	{ModelTestsPerDay, spec{"CTXFLOW_LIMITS_MODEL_TESTS_PER_DAY", true, 1, positiveInteger, defaultModelTestsPerDay}},
	{ModelListsPerDay, spec{"CTXFLOW_LIMITS_MODEL_LISTS_PER_DAY", true, 1, positiveInteger, defaultModelListsPerDay}},
	{AnnotationQueuesMax, spec{"CTXFLOW_LIMITS_ANNOTATION_QUEUES_MAX", true, 1, positiveInteger, defaultAnnotationQueuesMax}},
	{AnnotationQueuesTotalMax, spec{"CTXFLOW_LIMITS_ANNOTATION_QUEUES_TOTAL_MAX", true, 1, positiveInteger, defaultAnnotationQueuesTotalMax}},
	{AnnotationQueueItemsMax, spec{"CTXFLOW_LIMITS_ANNOTATION_QUEUE_ITEMS_MAX", true, 1, positiveInteger, defaultAnnotationQueueItemsMax}},
	{EvalRunTurnsMax, spec{"CTXFLOW_LIMITS_EVAL_RUN_TURNS_MAX", true, 1, positiveInteger, defaultEvalRunTurnsMax}},
	{ModelPricesMax, spec{"CTXFLOW_LIMITS_MODEL_PRICES_MAX", true, 1, positiveInteger, defaultModelPricesMax}},
	{AlertRulesMax, spec{"CTXFLOW_LIMITS_ALERT_RULES_MAX", true, 1, positiveInteger, 0}},
	{AlertTestsPerDay, spec{"CTXFLOW_LIMITS_ALERT_TESTS_PER_DAY", true, 1, positiveInteger, defaultAlertTestsPerDay}},
	{AlertDeliveriesPerDay, spec{"CTXFLOW_LIMITS_ALERT_DELIVERIES_PER_DAY", true, 1, positiveInteger, defaultAlertDeliveriesPerDay}},
	{AuditRetentionDays, spec{"CTXFLOW_LIMITS_AUDIT_RETENTION_DAYS", true, 1, positiveInteger, defaultAuditRetentionDays}},
}

// maxOf is the highest value of the limits that have a maximum.
var maxOf = map[Name]float64{SpansWarnPercent: 100}

// maxFor is the highest value of a limit; +Inf when it has no maximum.
func maxFor(name Name) float64 {
	if m, ok := maxOf[name]; ok {
		return m
	}
	return math.Inf(1)
}

// Names lists the limit names.
func Names() []Name {
	out := make([]Name, len(specs))
	for i, s := range specs {
		out[i] = s.name
	}
	return out
}

// ParseName returns the limit called s, if there is one.
func ParseName(s string) (Name, bool) {
	for _, known := range specs {
		if string(known.name) == s {
			return known.name, true
		}
	}
	return "", false
}

// Configured is the value of each limit that the configuration sets; a limit that is absent has no value.
type Configured map[Name]float64

// Parse reads the configured limits through getenv. An unset or empty variable means no value, or the default of the limit when it has one. Every invalid
// value is reported, in one error.
func Parse(getenv func(string) string) (Configured, error) {
	out := Configured{}
	var problems []string
	for _, s := range specs {
		raw := strings.TrimSpace(getenv(s.spec.env))
		if raw == "" {
			if s.spec.def > 0 {
				out[s.name] = s.spec.def
			}
			continue
		}
		n, err := strconv.ParseFloat(raw, 64)
		if err != nil || math.IsNaN(n) || math.IsInf(n, 0) || n < s.spec.min || n > maxFor(s.name) || (s.spec.integer && n != math.Trunc(n)) {
			problems = append(problems, fmt.Sprintf("%s must be %s (got %q)", s.spec.env, s.spec.rule, raw))
			continue
		}
		out[s.name] = n
	}
	if len(problems) > 0 {
		return nil, fmt.Errorf("invalid limits configuration: %s", strings.Join(problems, "; "))
	}
	return out, nil
}

// Defaults is the limits with nothing configured.
func Defaults() Effective {
	out := Effective{}
	for _, s := range specs {
		if s.spec.def > 0 {
			out[string(s.name)] = s.spec.def
		}
	}
	return out
}

// HardCapOf is the spans at which ingest stops (SpansPerMonth times SpansHardCapFactor, rounded up) for the
// effective limits, or false when either is unset (no cap).
func HardCapOf(limits map[string]float64) (int64, bool) {
	quota, okQuota := limits[string(SpansPerMonth)]
	factor, okFactor := limits[string(SpansHardCapFactor)]
	if !okQuota || !okFactor {
		return 0, false
	}
	return int64(math.Ceil(quota * factor)), true
}

// WarnAtOf is the spans at which the early warning of the quota starts (SpansPerMonth times SpansWarnPercent over
// 100, rounded up), or false when there is no quota or the warning is off (no percent).
func WarnAtOf(limits map[string]float64) (int64, bool) {
	quota, okQuota := limits[string(SpansPerMonth)]
	pct, okPct := limits[string(SpansWarnPercent)]
	if !okQuota || !okPct {
		return 0, false
	}
	return int64(math.Ceil(quota * math.Min(pct, 100) / 100)), true
}

// UTCMonthStart is the start of the UTC month of at.
func UTCMonthStart(at time.Time) time.Time {
	y, m, _ := at.UTC().Date()
	return time.Date(y, m, 1, 0, 0, 0, 0, time.UTC)
}

// NextUTCMonthStart is the start of the UTC month after the one of at.
func NextUTCMonthStart(at time.Time) time.Time {
	return UTCMonthStart(at).AddDate(0, 1, 0)
}

// NextUTCDayStart is the start of the UTC day after the one of at.
func NextUTCDayStart(at time.Time) time.Time {
	y, m, d := at.UTC().Date()
	return time.Date(y, m, d+1, 0, 0, 0, 0, time.UTC)
}

// Effective is the effective value of each limit that has one, by name (see license.Entitlements): a limit that is
// absent has no limit. It holds the rules that apply a limit to a request.
type Effective map[string]float64

// Check is LIMIT_EXCEEDED when one more would pass a count limit; current is the count that exists. A limit below the
// current use only stops new items.
func (e Effective) Check(name Name, current int64) error {
	if ceiling, ok := e[string(name)]; ok && float64(current) >= ceiling {
		return apierr.NewLimitExceeded(string(name), ceiling)
	}
	return nil
}

// CheckCeiling is LIMIT_EXCEEDED when value is above the limit (equal passes).
func (e Effective) CheckCeiling(name Name, value float64) error {
	if ceiling, ok := e[string(name)]; ok && value > ceiling {
		return apierr.NewLimitExceeded(string(name), ceiling)
	}
	return nil
}

// CheckCeilingOrForever is CheckCeiling for a setting where nil means "no end": nil is above any limit.
func (e Effective) CheckCeilingOrForever(name Name, value *int) error {
	if value == nil {
		if ceiling, ok := e[string(name)]; ok {
			return apierr.NewLimitExceeded(string(name), ceiling)
		}
		return nil
	}
	return e.CheckCeiling(name, float64(*value))
}

// Cap is value capped at the limit; without a limit, value as it is.
func (e Effective) Cap(name Name, value int) int {
	if ceiling, ok := e[string(name)]; ok {
		return int(math.Min(float64(value), ceiling))
	}
	return value
}

// CapNullable is Cap for a setting where nil means "no end": the limit itself when there is one.
func (e Effective) CapNullable(name Name, value *int) *int {
	if value == nil {
		if ceiling, ok := e[string(name)]; ok {
			n := int(ceiling)
			return &n
		}
		return nil
	}
	n := e.Cap(name, *value)
	return &n
}
