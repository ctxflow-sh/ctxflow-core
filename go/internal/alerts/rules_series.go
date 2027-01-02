package alerts

import (
	"slices"
	"time"
)

// The series of a condition: its value per bucket of time, over the last hours or days.

// seriesRanges are the spans a series can cover, by their API name.
var seriesRanges = map[string]time.Duration{"6h": 6 * time.Hour, "24h": 24 * time.Hour, "7d": 7 * 24 * time.Hour}

// seriesPeriods are the sizes a bucket can have, in seconds, smallest first.
var seriesPeriods = []int{60, 300, 600, 1800, 3600, 21600, 86400}

// maxBuckets is the most periods a range can hold.
const maxBuckets = 500

// SeriesRequest asks for the series of a condition over Range, in buckets of Period seconds. An empty Range asks for no
// series; a nil Period takes the one nearest to the window of the condition.
type SeriesRequest struct {
	Range  string
	Period *int
}

// seriesPlan is a series to read: how far back it goes and the size of its buckets.
type seriesPlan struct{ span, period time.Duration }

// plan is the series a request asks for, over a condition of windowSeconds; nil when it asks for none, VALIDATION when
// the period does not fit the range.
func (q SeriesRequest) plan(windowSeconds int) (*seriesPlan, error) {
	if q.Range == "" {
		return nil, nil
	}
	span, ok := seriesRanges[q.Range]
	if !ok {
		return nil, invalid("range", "expected 6h, 24h or 7d")
	}
	fits := func(seconds int) bool {
		p := time.Duration(seconds) * time.Second
		return p < span && span <= maxBuckets*p
	}
	var period int
	if q.Period != nil {
		period = *q.Period
		if !slices.Contains(seriesPeriods, period) || !fits(period) {
			return nil, invalid("period", "the period must be shorter than the range, with at most 500 periods in it")
		}
	} else {
		for _, p := range seriesPeriods {
			if fits(p) && (period == 0 || distance(p, windowSeconds) < distance(period, windowSeconds)) {
				period = p
			}
		}
	}
	return &seriesPlan{span: span, period: time.Duration(period) * time.Second}, nil
}

func distance(a, b int) int { return max(a-b, b-a) }

// buckets are the starts of the buckets that cover the span before to, oldest first. They are aligned with the epoch.
func (p seriesPlan) buckets(to time.Time) []time.Time {
	seconds := int64(p.period / time.Second)
	var out []time.Time
	for at := to.Add(-p.span).Unix() / seconds * seconds; at < to.Unix(); at += seconds {
		out = append(out, time.Unix(at, 0).UTC())
	}
	return out
}

// Point is the value of a series in the bucket that starts at At; nil when the bucket cannot be judged.
type Point struct {
	At    time.Time
	Value *float64
}

// pointOf is the value a reading of one bucket gives to a condition: none when it was not measured, or was measured over
// fewer samples than the condition asks for.
func pointOf(c Condition, r reading) *float64 {
	m, ok := r.figures[measureKey{c.Metric, c.Stat}]
	if !ok || (isSampled(c.Stat) && m.samples < c.MinSamples) {
		return nil
	}
	return &m.value
}
