package harness

import (
	"reflect"
	"slices"
	"strconv"
	"strings"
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

// AssertRetryAfter fails unless the Retry-After header of r is a whole number of seconds between lo and hi.
func AssertRetryAfter(t testing.TB, r Resp, lo, hi int) {
	t.Helper()
	n, err := strconv.Atoi(r.Header.Get("Retry-After"))
	if err != nil || n < lo || n > hi {
		t.Errorf("Retry-After %q, want a number from %d to %d", r.Header.Get("Retry-After"), lo, hi)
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

// AssertSubstring fails unless the text got, which may be null, holds want.
func AssertSubstring(t testing.TB, what string, got *string, want string) {
	t.Helper()
	if got == nil || !strings.Contains(*got, want) {
		t.Errorf("%s: %v does not hold %q", what, got, want)
	}
}

// AssertNoSubstring fails when the text got, which may be null, holds unwanted.
func AssertNoSubstring(t testing.TB, what string, got *string, unwanted string) {
	t.Helper()
	if got != nil && strings.Contains(*got, unwanted) {
		t.Errorf("%s: %q holds %q", what, *got, unwanted)
	}
}

// AssertErrorHas fails unless err is an error whose text contains want.
func AssertErrorHas(t testing.TB, what string, err error, want string) {
	t.Helper()
	if err == nil || !strings.Contains(err.Error(), want) {
		t.Errorf("%s: error %v, want one that says %q", what, err, want)
	}
}

// AssertHas fails unless got holds every item of want, in any order (and may hold more).
func AssertHas[T comparable](t testing.TB, what string, got []T, want ...T) {
	t.Helper()
	for _, w := range want {
		if !slices.Contains(got, w) {
			t.Errorf("%s: %v is missing from %v", what, w, got)
		}
	}
}

// AssertLacks fails when got holds any item of unwanted.
func AssertLacks[T comparable](t testing.TB, what string, got []T, unwanted ...T) {
	t.Helper()
	for _, u := range unwanted {
		if slices.Contains(got, u) {
			t.Errorf("%s: %v must not be in %v", what, u, got)
		}
	}
}
