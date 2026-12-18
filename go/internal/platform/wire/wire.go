// Package wire formats values the way the TypeScript core writes them on the wire.
package wire

import (
	"encoding/json"
	"math"
	"time"
)

// isoMillis is the layout of Date.prototype.toISOString: UTC with exactly three fractional digits.
const isoMillis = "2006-01-02T15:04:05.000Z"

// ISO formats t as the TypeScript core does (Date.toISOString): UTC, milliseconds, truncated and not rounded.
func ISO(t time.Time) string { return t.UTC().Format(isoMillis) }

// ISOPtr is ISO for a nullable time: nil stays nil.
func ISOPtr(t *time.Time) *string {
	if t == nil {
		return nil
	}
	s := ISO(*t)
	return &s
}

// Int32 converts n to an int32 for a database column, clamped to the range of int32. The values it carries are bounded
// far below that by the contract (days of retention); the clamp is only the guard of the conversion.
func Int32(n int) int32 {
	switch {
	case n > math.MaxInt32:
		return math.MaxInt32
	case n < math.MinInt32:
		return math.MinInt32
	}
	return int32(n)
}

// Int32Ptr is Int32 for an optional value.
func Int32Ptr(n *int) *int32 {
	if n == nil {
		return nil
	}
	v := Int32(*n)
	return &v
}

// Time is a time.Time that marshals as a JavaScript date: ISO 8601 with milliseconds (see ISO).
type Time time.Time

// MarshalJSON implements json.Marshaler.
func (t Time) MarshalJSON() ([]byte, error) { return json.Marshal(ISO(time.Time(t))) }
