package analytics

import (
	"fmt"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/wire"
)

// Figure is a number of a data view: the value only when it is known, the cause and the unlock when not. A missing
// signal is `unavailable` with a null value, never 0.
type Figure[T any] struct {
	Status string `json:"status" enum:"available,partial,unavailable"`
	// Value is the figure; null when unavailable.
	Value *T `json:"value"`
	// Reason is why the value is partial or missing; null for an available figure.
	Reason *string `json:"reason" nullable:"true"`
	// UnlockedBy is the integration that unlocks it; null when nothing does.
	UnlockedBy *string `json:"unlockedBy" nullable:"true"`
	DocsPath   *string `json:"docsPath" nullable:"true"`
}

// Ratio is a numerator over a denominator with the ratio, all computed by the API.
type Ratio struct {
	Numerator   int     `json:"numerator"`
	Denominator int     `json:"denominator"`
	Ratio       float64 `json:"ratio"`
}

// AppliedRange is the range the API applied, echoed back.
type AppliedRange struct {
	From      *string `json:"from" nullable:"true"`
	To        *string `json:"to" nullable:"true"`
	Defaulted bool    `json:"defaulted"`
	Label     string  `json:"label"`
}

// AppliedWindow is the window of a read with a required range, echoed back.
type AppliedWindow struct {
	From string `json:"from" format:"date-time"`
	To   string `json:"to" format:"date-time"`
}

func available[T any](value T) Figure[T] {
	return Figure[T]{Status: "available", Value: &value}
}

func partial[T any](value T, reason string, unlockedBy, docsPath *string) Figure[T] {
	return Figure[T]{Status: "partial", Value: &value, Reason: &reason, UnlockedBy: unlockedBy, DocsPath: docsPath}
}

func unavailable[T any](reason string, unlockedBy, docsPath *string) Figure[T] {
	return Figure[T]{Status: "unavailable", Reason: &reason, UnlockedBy: unlockedBy, DocsPath: docsPath}
}

//go:fix inline
func strp(s string) *string { return new(s) }

// ratioOf is a numerator over a denominator above 0.
func ratioOf(numerator, denominator int) Ratio {
	return Ratio{Numerator: numerator, Denominator: denominator, Ratio: float64(numerator) / float64(denominator)}
}

// boundLabel is `2026-11-17` for a midnight UTC, else `2026-11-17 09:30 UTC`.
func boundLabel(t time.Time) string {
	iso := wire.ISO(t)
	if iso[10:] == "T00:00:00.000Z" {
		return iso[:10]
	}
	return fmt.Sprintf("%s %s UTC", iso[:10], iso[11:16])
}

// windowRange is the range of a query as the caller sent it: no default applied, the generated label.
func windowRange(from, to *time.Time) AppliedRange {
	return appliedRange(from, to, false, "")
}

// appliedRange is the range of a query: the bounds as ISO 8601 and the label the page shows. A nil bound is open.
func appliedRange(from, to *time.Time, defaulted bool, label string) AppliedRange {
	start, end := "start", "now"
	var fromISO, toISO *string
	if from != nil {
		start = boundLabel(*from)
		fromISO = new(wire.ISO(*from))
	}
	if to != nil {
		end = boundLabel(*to)
		toISO = new(wire.ISO(*to))
	}
	if label == "" {
		label = start + " to " + end
		if from == nil && to == nil {
			label = "All time"
		}
	}
	return AppliedRange{From: fromISO, To: toISO, Defaulted: defaulted, Label: label}
}
