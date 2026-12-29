// Package wire formats values the way clients of the API already read them (JavaScript dates and strings).
package wire

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"math"
	"strings"
	"time"
	"unicode/utf8"
)

// isoMillis is the layout of Date.prototype.toISOString: UTC with exactly three fractional digits.
const isoMillis = "2006-01-02T15:04:05.000Z"

// ISO formats t like Date.toISOString: UTC, milliseconds, truncated and not rounded.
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

// StableRef is an opaque stable id of scope and parts: base64url(sha256(scope 0x00 part1 0x00 part2 ...))[0:16 bytes],
// no padding and no salt. The formula is a contract: changing it breaks every saved link.
func StableRef(scope string, parts ...string) string {
	h := sha256.New()
	h.Write([]byte(scope))
	for _, p := range parts {
		h.Write([]byte{0})
		h.Write([]byte(p))
	}
	return base64.RawURLEncoding.EncodeToString(h.Sum(nil)[:16])
}

// UTF16Len is the `.length` of a JavaScript string: its length in UTF-16 code units. A lone surrogate (WTF-8 bytes)
// counts as one unit.
func UTF16Len(s string) int {
	n := 0
	for _, r := range s {
		if r >= 0x10000 {
			n += 2
		} else {
			n++
		}
	}
	return n
}

// CompareUTF16 orders two strings by UTF-16 code units, as JavaScript's default sort does. It
// differs from the UTF-8 byte order only for a character above U+FFFF against one in
// U+E000..U+FFFF.
func CompareUTF16(a, b string) int {
	for a != "" && b != "" {
		ra, na := utf8.DecodeRuneInString(a)
		rb, nb := utf8.DecodeRuneInString(b)
		if ra != rb {
			if ua, ub := firstUnit(ra), firstUnit(rb); ua != ub {
				return int(ua) - int(ub)
			}
			return int(ra) - int(rb) // same high surrogate: the low surrogate decides
		}
		a, b = a[na:], b[nb:]
	}
	return len(a) - len(b)
}

// firstUnit is the first UTF-16 code unit of a rune.
func firstUnit(r rune) rune {
	if r >= 0x10000 {
		return 0xD800 + (r-0x10000)>>10
	}
	return r
}

// UTF16Prefix is the longest prefix of s that has at most units UTF-16 code units, never splitting a character.
func UTF16Prefix(s string, units int) string {
	n := 0
	for i, r := range s {
		w := 1
		if r >= 0x10000 {
			w = 2
		}
		if n+w > units {
			return s[:i]
		}
		n += w
	}
	return s
}

// MaxKeyLength is the longest natural key stored as is, in UTF-16 code units.
const MaxKeyLength = 256

const hashedKeyPrefix = "sha256:"

// BoundKey bounds a natural key: a longer value, or any value that starts with `sha256:`, is stored as `sha256:<hex of
// its UTF-8>`, deterministic, so the unique indexes stay far below the btree row limit.
func BoundKey(value string) string {
	if UTF16Len(value) <= MaxKeyLength && !strings.HasPrefix(value, hashedKeyPrefix) {
		return value
	}
	sum := sha256.Sum256([]byte(value))
	return hashedKeyPrefix + hex.EncodeToString(sum[:])
}
