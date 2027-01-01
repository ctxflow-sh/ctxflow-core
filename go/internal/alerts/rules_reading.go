package alerts

import (
	"math"
	"slices"
	"time"
)

// measure is one figure of a reading with the units it was computed over.
type measure struct {
	value   float64
	samples int
}

type measureKey struct{ metric, stat string }

// reading is what one read of a family over a window gave: the figures it could measure.
type reading struct {
	figures map[measureKey]measure
	// lastReceived is for the silence: when the newest span was received, nil when none was.
	lastReceived *time.Time
}

func newReading() reading { return reading{figures: map[measureKey]measure{}} }

func (r reading) set(metric, stat string, value float64, samples int) {
	r.figures[measureKey{metric, stat}] = measure{value: value, samples: samples}
}

// Condition is what a rule checks.
type Condition struct {
	Metric, Stat, Comparator string
	Threshold                float64
	Window                   time.Duration
	MinSamples               int
}

// verdict is one evaluation of a condition: the value when it was measured, and the outcome.
type verdict struct {
	value   *float64
	outcome string
	// few is set for a value over fewer samples than the condition asks for.
	few bool
}

// judge evaluates a condition over a reading. A silence is measured from the last span received, or from since when
// none ever was: there, nothing arriving is the breach.
func judge(c Condition, r reading, since, now time.Time) verdict {
	if c.Metric == metricIngestSilence {
		if r.lastReceived != nil {
			since = *r.lastReceived
		}
		return verdictOf(c, math.Max(0, now.Sub(since).Minutes()))
	}
	m, ok := r.figures[measureKey{c.Metric, c.Stat}]
	if !ok {
		return verdict{outcome: OutcomeNoData}
	}
	if isSampled(c.Stat) && m.samples < c.MinSamples {
		return verdict{value: &m.value, outcome: OutcomeNoData, few: true}
	}
	return verdictOf(c, m.value)
}

func verdictOf(c Condition, value float64) verdict {
	outcome := OutcomeOK
	if breaches(value, c.Comparator, c.Threshold) {
		outcome = OutcomeBreach
	}
	return verdict{value: &value, outcome: outcome}
}

func isSampled(stat string) bool { return slices.Contains(sampled, stat) }
