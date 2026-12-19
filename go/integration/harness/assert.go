package harness

import (
	"reflect"
	"strconv"
	"testing"
)

// Equal fails the test unless got and want are deeply equal (reflect.DeepEqual).
func Equal[T any](t testing.TB, what string, got, want T) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		t.Errorf("%s:\n got  %+v\n want %+v", what, got, want)
	}
}

// AssertCode asserts the error envelope of r with the status and the error code.
func AssertCode(t testing.TB, r Resp, status int, code string) Envelope {
	t.Helper()
	e := AssertEnvelope(t, r, status)
	if e.Code != code {
		t.Errorf("%s %s: error code %s, want %s", r.method, r.target, e.Code, code)
	}
	return e
}

// AssertInvalid asserts a 400 VALIDATION envelope with an issue whose path holds field.
func AssertInvalid(t testing.TB, r Resp, field string) {
	t.Helper()
	e := AssertCode(t, r, 400, "VALIDATION")
	issues, _ := e.Data["issues"].([]any)
	for _, issue := range issues {
		path, _ := issue.(map[string]any)["path"].([]any)
		for _, part := range path {
			if part == field {
				return
			}
		}
	}
	t.Errorf("%s %s: no validation issue on %q: %s", r.method, r.target, field, r.Body)
}

// AssertRetryAfter fails unless the Retry-After header of r is a whole number of seconds between min and max.
func AssertRetryAfter(t testing.TB, r Resp, min, max int) {
	t.Helper()
	n, err := strconv.Atoi(r.Header.Get("Retry-After"))
	if err != nil || n < min || n > max {
		t.Errorf("Retry-After %q, want a number from %d to %d", r.Header.Get("Retry-After"), min, max)
	}
}

// RequireStatus fails the test, with the body, when the status of r is not want. It returns r to chain a decode.
func (r Resp) RequireStatus(t testing.TB, want int) Resp {
	t.Helper()
	if r.Status != want {
		t.Fatalf("%s %s -> %d, want %d: %s", r.method, r.target, r.Status, want, r.Body)
	}
	return r
}
