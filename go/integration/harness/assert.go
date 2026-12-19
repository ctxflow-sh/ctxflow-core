package harness

import (
	"reflect"
	"testing"
	"time"
)

// RequireStatus fails the test, with the body, when the status of r is not want. It returns r to chain a decode.
func (r Resp) RequireStatus(t testing.TB, want int) Resp {
	t.Helper()
	if r.Status != want {
		t.Fatalf("%s %s -> %d, want %d: %s", r.method, r.target, r.Status, want, r.Body)
	}
	return r
}

// AssertErrorCode is AssertEnvelope that also checks the error code of the envelope.
func AssertErrorCode(t testing.TB, r Resp, status int, code string) Envelope {
	t.Helper()
	e := AssertEnvelope(t, r, status)
	if e.Code != code {
		t.Fatalf("%s %s: error code %s, want %s: %s", r.method, r.target, e.Code, code, r.Body)
	}
	return e
}

// AssertEqual fails the test when got and want are not deeply equal. what names the value in the message.
func AssertEqual[T any](t testing.TB, got, want T, what string) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("%s:\n got  %+v\n want %+v", what, got, want)
	}
}

// ISOTime formats a time as the JSON of the API does: UTC, milliseconds (the format of JavaScript's toISOString).
func ISOTime(at time.Time) string { return at.UTC().Format("2006-01-02T15:04:05.000Z") }

// ParseISO parses a time of a JSON body of the API (RFC 3339) and fails the test when it is not one.
func ParseISO(t testing.TB, text string) time.Time {
	t.Helper()
	at, err := time.Parse(time.RFC3339Nano, text)
	if err != nil {
		t.Fatalf("%q is not a time: %v", text, err)
	}
	return at
}

// AssertSameInstant fails the test when the two optional times are not both nil or the same instant.
func AssertSameInstant(t testing.TB, got, want *time.Time, what string) {
	t.Helper()
	if (got == nil) != (want == nil) || (got != nil && !got.Equal(*want)) {
		t.Fatalf("%s: got %v, want %v", what, got, want)
	}
}
