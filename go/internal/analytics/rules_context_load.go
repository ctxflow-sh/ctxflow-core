package analytics

import (
	"cmp"
	"slices"
	"time"
)

// The context figures of a range: stale context, missing retrieval, failed tool calls and failed retrieval calls, each
// in total and per day.

// RatioDay is the numerator and the denominator of one UTC day.
type RatioDay struct {
	Day                    string
	Numerator, Denominator int
}

// ContextFigure is a ratio of the range. StartedOutside is the denominator units that no day lists because of their
// start.
type ContextFigure struct {
	Total          Figure[Ratio]
	StartedOutside int
	Days           []RatioDay
}

// StaleContextFigure is the stale context of the range. EvaluatedFrom is the first day that is evaluated in full when
// the range holds more items than are evaluated, else nil.
type StaleContextFigure struct {
	ContextFigure
	EvaluatedFrom *string
}

// ContextLoad is the context figures of a range.
type ContextLoad struct {
	Stale                                           StaleContextFigure
	MissingRetrieval, FailedTools, FailedRetrievals ContextFigure
}

// unitFigure is the figure of the units of one kind: the bad ones over all of them, in total as Health gives it and per
// day. A figure that cannot be shown lists no day.
func unitFigure(why *unavailability, readings []unitReading, unit, empty string) ContextFigure {
	out := ContextFigure{Days: []RatioDay{}}
	var total unitReading
	for _, r := range readings {
		switch {
		case r.unit != unit || r.byName:
		case !r.byDay:
			total = r
		case r.day == "":
			out.StartedOutside = r.calls
		default:
			out.Days = append(out.Days, RatioDay{Day: r.day, Numerator: r.bad, Denominator: r.calls})
		}
	}
	if why != nil {
		return ContextFigure{Total: unavailable[Ratio](why.reason, why.unlockedBy, nil), Days: []RatioDay{}}
	}
	out.Total = ratioFigure(total.bad, total.calls, empty)
	slices.SortFunc(out.Days, func(a, b RatioDay) int { return cmp.Compare(a.Day, b.Day) })
	return out
}

// staleContextLoadOf is the stale context per day of a range whose days go from first to last. The total is the one of
// the stale context metric; agg is nil when the metric cannot be computed.
func staleContextLoadOf(total Figure[Ratio], agg *StaleContextAggregate, first, last string) StaleContextFigure {
	out := StaleContextFigure{Total: total, Days: []RatioDay{}}
	if total.Value == nil || agg == nil {
		return out
	}
	if at := agg.UnevaluatedUntil; agg.Coverage.Truncated && at != nil {
		out.EvaluatedFrom = new(dayStart(*at).Add(dayDuration).Format(time.DateOnly))
	}
	for _, d := range agg.ItemDays {
		switch {
		case d.Day < first || d.Day > last:
			out.StartedOutside += d.Known
		case out.EvaluatedFrom == nil || d.Day >= *out.EvaluatedFrom:
			out.Days = append(out.Days, RatioDay{Day: d.Day, Numerator: d.Stale, Denominator: d.Known})
		}
	}
	return out
}
