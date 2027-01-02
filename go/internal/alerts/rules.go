package alerts

import (
	"slices"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/ptrx"
)

// The states of a rule as a caller sees it. They are derived, never stored.
const (
	StateFiring   = "firing"
	StateSilenced = "silenced"
	StateDisabled = "disabled"
	StateNoData   = "no_data"
	StateSlow     = "slow"
	StateOK       = "ok"
)

// The outcomes of an evaluation, as the rule stores the last one. Slow is a rule whose reading did not finish in the
// budget of the pass.
const (
	OutcomeOK     = "ok"
	OutcomeBreach = "breach"
	OutcomeNoData = "no_data"
	OutcomeSlow   = "slow"
)

// Why an episode ended.
const (
	EndResolved = "resolved"
	EndDisabled = "disabled"
	EndEdited   = "edited"
	EndDeleted  = "deleted"
)

const (
	// resolveAfter is the clean evaluations in a row that resolve an open episode.
	resolveAfter = 2
	// defaultMinSamples is the fewest samples of a rule that does not say.
	defaultMinSamples = 10
	// maxMinSamples is the most samples a rule can ask for.
	maxMinSamples = 1_000_000
	// maxNameLength is the longest name of a rule.
	maxNameLength = 120
)

// endOfTime is after every time a rule or an episode can have.
var endOfTime = time.Date(9999, 1, 1, 0, 0, 0, 0, time.UTC)

// silenceForever is the end of a silence that lasts until it is removed.
var silenceForever = endOfTime

// repeats are the seconds between two notices of an episode, by their API name; "off" writes one.
var repeats = map[string]int32{"off": 0, "1h": 3600, "4h": 4 * 3600, "24h": 24 * 3600}

// silences are how long a silence lasts, by its API name.
var silences = map[string]time.Duration{"1h": time.Hour, "8h": 8 * time.Hour, "24h": 24 * time.Hour, "7d": 7 * 24 * time.Hour}

// The values of a silence that are not a duration.
const (
	silenceOff        = "off"
	silenceIndefinite = "indefinite"
)

// repeatName is the API name of a stored repeat.
func repeatName(seconds *int32) string {
	if seconds != nil {
		for name, s := range repeats {
			if s == *seconds {
				return name
			}
		}
	}
	return "off"
}

// repeatSeconds is what a rule stores for a repeat, nil for none.
func repeatSeconds(name string) *int32 {
	return ptrx.NilIfZero(repeats[name])
}

// silenceEnd is what a rule stores for a silence asked at now; nil removes it.
func silenceEnd(name string, now time.Time) *time.Time {
	switch name {
	case silenceOff:
		return nil
	case silenceIndefinite:
		return &silenceForever
	}
	end := now.Add(silences[name])
	return &end
}

func silenced(until *time.Time, now time.Time) bool { return until != nil && until.After(now) }

// cadence is how often a rule of a window is evaluated.
func cadence(window time.Duration) time.Duration {
	switch {
	case window <= time.Hour:
		return time.Minute
	case window <= 6*time.Hour:
		return 5 * time.Minute
	}
	return 30 * time.Minute
}

// stateOf is the state of a rule: open says that it has an open episode.
func stateOf(enabled, open, isSilenced bool, lastOutcome *string) string {
	switch {
	case !enabled:
		return StateDisabled
	case isSilenced:
		return StateSilenced
	case open:
		return StateFiring
	case lastOutcome != nil && slices.Contains([]string{OutcomeNoData, OutcomeSlow}, *lastOutcome):
		return *lastOutcome
	}
	return StateOK
}

// breaches is whether value is on the wrong side of the threshold.
func breaches(value float64, comparator string, threshold float64) bool {
	switch comparator {
	case ">":
		return value > threshold
	case ">=":
		return value >= threshold
	case "<":
		return value < threshold
	}
	return value <= threshold
}

// worse is the value of the two that is further past the threshold of the comparator.
func worse(a, b float64, comparator string) float64 {
	if comparator == "<" || comparator == "<=" {
		return min(a, b)
	}
	return max(a, b)
}
