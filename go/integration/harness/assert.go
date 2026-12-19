package harness

import (
	"reflect"
	"strconv"
	"testing"
	"time"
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

// CredentialNamed returns the credential of org with the name AllCredentials gives it ("cookie:admin",
// "service-key:viewer", "personal-token:owner", "ingest-key").
func CredentialNamed(t testing.TB, org WorldOrg, name string) Credential {
	t.Helper()
	for _, c := range AllCredentials(org) {
		if c.Name == name {
			return c.Credential
		}
	}
	t.Fatalf("unknown credential %q", name)
	return Credential{}
}

// RecentSpan is an OTLP request with one span that ended now, named name, with the attributes.
func RecentSpan(name string, attrs ...KeyValue) map[string]any {
	return RequestBody("it", NewSpan(SpanOptions{
		Name: name, Trace: 1, Span: 1, At: time.Now().Add(-time.Second).UTC().Format(time.RFC3339), Attributes: attrs,
	}))
}

// OK requires status 200, checks the body against go/openapi.json and decodes it into a T.
func OK[T any](t testing.TB, r Resp) T {
	t.Helper()
	if r.Status != 200 {
		t.Fatalf("%s %s -> %d: %s", r.method, r.target, r.Status, r.Body)
	}
	r.ValidateContract(t)
	return Decode[T](t, r)
}

// Ptr returns a pointer to a copy of v, to write the expected value of a nullable field.
func Ptr[T any](v T) *T { return &v }

// Deref returns *p and fails the test when p is nil (a null field the test needs).
func Deref[T any](t testing.TB, p *T, what string) T {
	t.Helper()
	if p == nil {
		t.Fatalf("%s is null", what)
	}
	return *p
}

// Find returns the first item of items that match accepts, and fails the test when there is none. Assert on the item
// it returns: a lookup that finds nothing must fail, never pass.
func Find[T any](t testing.TB, items []T, what string, match func(T) bool) T {
	t.Helper()
	for _, item := range items {
		if match(item) {
			return item
		}
	}
	t.Fatalf("%s not found in %d items: %+v", what, len(items), items)
	var none T
	return none
}

// First returns the first item of items and fails the test when there is none.
func First[T any](t testing.TB, items []T, what string) T {
	t.Helper()
	if len(items) == 0 {
		t.Fatalf("%s: the list is empty", what)
	}
	return items[0]
}

// AssertISO fails unless got is exactly the ISO 8601 text of want that an API writes (UTC, milliseconds, "Z": the
// format of JavaScript's toISOString).
func AssertISO(t testing.TB, what, got string, want time.Time) {
	t.Helper()
	if text := want.UTC().Truncate(time.Millisecond).Format("2006-01-02T15:04:05.000Z"); got != text {
		t.Errorf("%s: %q, want %q", what, got, text)
	}
}

// AssertRetryAfter fails unless the Retry-After header of r is a whole number of seconds between min and max.
func AssertRetryAfter(t testing.TB, r Resp, min, max int) {
	t.Helper()
	n, err := strconv.Atoi(r.Header.Get("Retry-After"))
	if err != nil || n < min || n > max {
		t.Errorf("Retry-After %q, want a number from %d to %d", r.Header.Get("Retry-After"), min, max)
	}
}

// IngestOK posts an OTLP body to /v1/traces with the ingest key secret and requires 200.
func IngestOK(t testing.TB, s *Server, secret string, body any) {
	t.Helper()
	if r := PostTraces(t, s, secret, body); r.Status != 200 {
		t.Fatalf("POST /v1/traces -> %d: %s", r.Status, r.Body)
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

// AssertSameTime fails the test unless the two optional database times are both nil or the same instant.
func AssertSameTime(t testing.TB, what string, got, want *time.Time) {
	t.Helper()
	if (got == nil) != (want == nil) || (got != nil && !got.Equal(*want)) {
		t.Errorf("%s: got %v, want %v", what, got, want)
	}
}
