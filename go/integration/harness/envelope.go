package harness

import (
	"testing"
)

// errorStatus is the catalogue of the API's error codes with their HTTP status, written by hand from the spec: the
// oracle for AssertEnvelope.
var errorStatus = map[string]int{
	"ALREADY_SET_UP":             409,
	"BAD_REQUEST":                400,
	"CONFLICT":                   409,
	"DEGRADED":                   503,
	"FORBIDDEN":                  403,
	"INGEST_STALE":               503,
	"INTERNAL_SERVER_ERROR":      500,
	"LICENSE_CANCELLED":          410,
	"LICENSE_CONFLICT":           409,
	"LICENSE_NOT_FOUND":          404,
	"LICENSE_REJECTED":           400,
	"LICENSE_REQUIRED":           403,
	"LICENSE_SERVER_UNREACHABLE": 502,
	"LIMIT_EXCEEDED":             409,
	"METHOD_NOT_ALLOWED":         405,
	"NOT_FOUND":                  404,
	"NOT_INSTANCE_ADMIN":         403,
	"NO_ACTIVE_ORGANIZATION":     409,
	"PAYLOAD_TOO_LARGE":          413,
	"RATE_LIMITED":               429,
	"REQUEST_TIMEOUT":            408,
	"SIGNUP_CLOSED":              403,
	"SORT_WINDOW_TOO_LONG":       400,
	"SSO_DISCOVERY_FAILED":       422,
	"SSO_DOMAIN_NOT_ALLOWED":     422,
	"SSO_DOMAIN_NOT_VERIFIED":    409,
	"SSO_DOMAIN_TAKEN":           409,
	"UNAUTHORIZED":               401,
	"UNAVAILABLE":                503,
	"UNSUPPORTED_MEDIA_TYPE":     415,
	"VALIDATION":                 400,
}

// Envelope is the error envelope of every error under /api/v1.
type Envelope struct {
	// Defined is true when the operation declares the error in the spec.
	Defined bool           `json:"defined"`
	Code    string         `json:"code"`
	Status  int            `json:"status"`
	Message string         `json:"message"`
	Data    map[string]any `json:"data"`
}

// AssertEnvelope decodes the error envelope of r and checks that the code is one of the API's, that the status is the
// one of the code and equals status, and that the HTTP status of r is status too.
func AssertEnvelope(t testing.TB, r Resp, status int) Envelope {
	t.Helper()
	if r.Status != status {
		t.Fatalf("%s %s: status %d, want %d: %s", r.method, r.target, r.Status, status, r.Body)
	}
	// Every field but data is required: a missing one is a contract break, not a zero value.
	fields := r.Map(t)
	for _, name := range []string{"defined", "code", "status", "message"} {
		if _, present := fields[name]; !present {
			t.Fatalf("envelope without %q: %s", name, r.Body)
		}
	}
	e := Decode[Envelope](t, r)
	want, known := errorStatus[e.Code]
	switch {
	case !known:
		t.Fatalf("envelope code %q is not a code of the API: %s", e.Code, r.Body)
	case want != e.Status:
		t.Fatalf("envelope code %s has status %d, the catalogue says %d", e.Code, e.Status, want)
	case e.Status != status:
		t.Fatalf("envelope status %d, want %d", e.Status, status)
	case e.Message == "":
		t.Fatalf("envelope without message: %s", r.Body)
	}
	return e
}

// AssertDefined is AssertCode for an error the operation declares in the spec: the envelope must say defined true.
func AssertDefined(t testing.TB, r Resp, status int, code string) Envelope {
	t.Helper()
	e := AssertCode(t, r, status, code)
	if !e.Defined {
		t.Errorf("%s %s: the %s error is not declared in the spec: %s", r.method, r.target, code, r.Body)
	}
	return e
}
