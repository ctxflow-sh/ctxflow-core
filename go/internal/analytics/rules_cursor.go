package analytics

import (
	"encoding/base64"
	"encoding/json"
	"math"
	"regexp"
	"strings"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/jsnum"
)

// encodeCursor is a cursor of the parts of a position: a base64url JSON array.
func encodeCursor(parts ...any) string {
	b, err := json.Marshal(parts)
	if err != nil {
		return "" // the parts are numbers and strings: never reached
	}
	return base64.RawURLEncoding.EncodeToString(b)
}

// decodeCursor is the parts of a cursor that is a base64url JSON array; empty on anything else.
// It takes both base64 alphabets and skips characters outside them, as the cursors already issued need.
func decodeCursor(cursor string) []any {
	var clean strings.Builder
	for _, r := range cursor {
		switch {
		case r >= 'A' && r <= 'Z', r >= 'a' && r <= 'z', r >= '0' && r <= '9', r == '+', r == '/':
			clean.WriteRune(r)
		case r == '-':
			clean.WriteByte('+')
		case r == '_':
			clean.WriteByte('/')
		}
	}
	s := clean.String()
	if len(s)%4 == 1 {
		s = s[:len(s)-1]
	}
	raw, err := base64.RawStdEncoding.DecodeString(s)
	if err != nil {
		return nil
	}
	var parts []any
	if err := json.Unmarshal(raw, &parts); err != nil {
		return nil
	}
	return parts
}

// safeInt is the integer a decoded JSON number holds when it is a safe integer, as Number.isSafeInteger.
func safeInt(v any) (int64, bool) {
	f, ok := v.(float64)
	if !ok || f != math.Trunc(f) || math.Abs(f) > jsnum.MaxSafeInteger {
		return 0, false
	}
	return int64(f), true
}

// offsetCursor is the position of an offset-paged read: the offset and the instant (unix ms) the list is computed at.
type offsetCursor struct {
	Offset int
	AsOf   time.Time
}

// parseOffsetCursor decodes `[offset, asOfMs]`; ok is false on anything else.
func parseOffsetCursor(cursor string) (offsetCursor, bool) {
	parts := decodeCursor(cursor)
	if len(parts) < 2 {
		return offsetCursor{}, false
	}
	offset, ok := safeInt(parts[0])
	if !ok || offset < 0 {
		return offsetCursor{}, false
	}
	ms, ok := parts[1].(float64)
	if !ok || math.IsNaN(ms) || math.IsInf(ms, 0) || math.Abs(ms) > 8.64e15 {
		return offsetCursor{}, false
	}
	return offsetCursor{Offset: int(offset), AsOf: time.UnixMilli(int64(ms)).UTC()}, true
}

// cursorTime is a time in the form Postgres prints a timestamptz (`2026-11-18 18:24:05.729+00`).
var cursorTime = regexp.MustCompile(`^\d{4}-\d{2}-\d{2} \d{2}:\d{2}:\d{2}(\.\d{1,6})?[+-](0\d|1[0-5])(:[0-5]\d)?$`)

// validCursorTime is true for a time in the form we emit that is also a real instant (no 02-30, no hour 25).
func validCursorTime(s string) bool {
	if !cursorTime.MatchString(s) {
		return false
	}
	wall, err := time.Parse("2006-01-02T15:04:05", strings.Replace(s[:19], " ", "T", 1))
	return err == nil && wall.Format("2006-01-02T15:04:05") == strings.Replace(s[:19], " ", "T", 1)
}
