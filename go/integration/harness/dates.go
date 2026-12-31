package harness

import (
	"strconv"
	"time"
)

// The dates of the test data are built from today. Each one is a number of days from the scenario day, forty days ago, so
// a date keeps its distance to the others and the latest of them is in the past. Computed once: a run that crosses
// midnight keeps its days.
var (
	today        = time.Now().UTC().Truncate(24 * time.Hour)
	scenarioDate = DateAgo(40)
)

// ScenarioDay is the date of the scenarios that give a bare wall-clock time.
var ScenarioDay = Day(0)

// Date is the midnight (UTC) that many days after the scenario day; negative is before.
func Date(days int) time.Time { return scenarioDate.AddDate(0, 0, days) }

// DateAgo is the midnight (UTC) that many days before today.
func DateAgo(days int) time.Time { return today.AddDate(0, 0, -days) }

// SpanStartMs is the instant (10:00 of the scenario day, in ms since the epoch) the spans with no time of their own start.
var SpanStartMs = Date(0).Add(10 * time.Hour).UnixMilli()

// SpanStartAt is SpanStartMs as an RFC 3339 text.
var SpanStartAt = time.UnixMilli(SpanStartMs).UTC().Format(time.RFC3339)

// SpanNanos is the OTLP nanosecond text of the instant ms milliseconds after SpanStartMs.
func SpanNanos(ms int64) string { return strconv.FormatInt((SpanStartMs+ms)*1_000_000, 10) }

// NoData is a window long before any data of the tests.
var NoData = DayRange{Day(-2000) + "T00:00:00Z", Day(-1969) + "T00:00:00Z"}

// Day is Date as text (YYYY-MM-DD).
func Day(days int) string { return Date(days).Format(time.DateOnly) }
