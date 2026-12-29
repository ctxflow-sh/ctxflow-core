// Package jsnum holds the limits of JavaScript numbers, which stored formats and the wire contract still follow.
package jsnum

import "math"

// MaxSafeInteger is 2^53-1, the largest integer a JavaScript number holds exactly (Number.MAX_SAFE_INTEGER).
const MaxSafeInteger = 1<<53 - 1

// IsSafeInteger is Number.isSafeInteger.
func IsSafeInteger(f float64) bool { return f == math.Trunc(f) && math.Abs(f) <= MaxSafeInteger }
