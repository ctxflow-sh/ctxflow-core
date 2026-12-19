package harness

import (
	"testing"
	"time"
)

// ISOText is the ISO 8601 text of the instant that an API writes: UTC, milliseconds (truncated), "Z", the format of
// JavaScript's toISOString.
func ISOText(at time.Time) string {
	return at.UTC().Truncate(time.Millisecond).Format("2006-01-02T15:04:05.000Z")
}

// AssertISO fails unless got is exactly the ISO 8601 text of want that an API writes (UTC, milliseconds, "Z": the
// format of JavaScript's toISOString).
func AssertISO(t testing.TB, what, got string, want time.Time) {
	t.Helper()
	if text := ISOText(want); got != text {
		t.Errorf("%s: %q, want %q", what, got, text)
	}
}

// AssertSameNullableTime fails the test unless the two optional database times are both nil or the same instant.
func AssertSameNullableTime(t testing.TB, what string, got, want *time.Time) {
	t.Helper()
	if (got == nil) != (want == nil) || (got != nil && !got.Equal(*want)) {
		t.Errorf("%s: got %v, want %v", what, got, want)
	}
}

// ParseTime parses an RFC 3339 time, as the API writes it and as Postgres prints it in JSON.
func ParseTime(t testing.TB, s string) time.Time {
	t.Helper()
	at, err := time.Parse(time.RFC3339Nano, s)
	if err != nil {
		t.Fatalf("not a time: %q: %v", s, err)
	}
	return at
}

// AssertTimeText fails unless the API time text got and the database time want are the same instant to the
// millisecond (an API may round to milliseconds what Postgres keeps in microseconds). For two database times use
// AssertSameNullableTime; for the exact text format, AssertISO.
func AssertTimeText(t testing.TB, what, got string, want time.Time) {
	t.Helper()
	if at := ParseTime(t, got); !at.Truncate(time.Millisecond).Equal(want.Truncate(time.Millisecond)) {
		t.Errorf("%s: %s, want %s", what, got, want.Format(time.RFC3339Nano))
	}
}
