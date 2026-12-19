package harness

import (
	"reflect"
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
