//go:build integration

package ingest

import (
	"maps"
	"net/http"
	"testing"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

const wireContentTypeMessage = "Content-Type must be application/x-protobuf or application/json"

// rawPost posts body with exactly the headers given plus the Bearer key of tenant (unless Authorization is set).
func (w *wireSuite) rawPost(t testing.TB, tenant harness.Tenant, headers map[string]string, body []byte) harness.Resp {
	t.Helper()
	h := map[string]string{"Authorization": "Bearer " + tenant.Secret}
	maps.Copy(h, headers)
	return harness.Raw(t, w.s, http.MethodPost, "/v1/traces", h, body)
}

// contentType answers 415 with a JSON body for an unsupported Content-Type and writes nothing.
func (w *wireSuite) contentType(contentType string) func(*testing.T) {
	return func(t *testing.T) {
		tenant, _ := harness.SeedOwnedTenant(t, "wire-ct")
		before := harness.SnapshotTenant(t, tenant.TenantID)
		beforeKey := harness.IngestKeyOf(t, tenant)
		headers := map[string]string{}
		if contentType != "" {
			headers["Content-Type"] = contentType
		}
		r := w.rawPost(t, tenant, headers, wireValid(t, harness.WireJSON))
		if r.Status != http.StatusUnsupportedMediaType {
			t.Fatalf("status %d, want 415: %s", r.Status, r.Body)
		}
		harness.Equal(t, "error body", harness.DecodeRPCStatus(t, r, harness.WireJSON),
			harness.RPCStatus{Code: wireRPCInvalidArgument, Message: wireContentTypeMessage})
		harness.AssertUnchanged(t, tenant.TenantID, before)
		harness.Equal(t, "key state", harness.IngestKeyOf(t, tenant), beforeKey)
	}
}

// protobufLooking answers 415 with a JSON body also to a protobuf body with an unsupported type.
func (w *wireSuite) protobufLooking(t *testing.T) {
	tenant, _ := harness.SeedOwnedTenant(t, "wire-ct-proto")
	r := w.rawPost(t, tenant, map[string]string{"Content-Type": "application/octet-stream"}, wireValid(t, harness.WireProtobuf))
	if r.Status != http.StatusUnsupportedMediaType {
		t.Fatalf("status %d, want 415: %s", r.Status, r.Body)
	}
	harness.Equal(t, "error body", harness.DecodeRPCStatus(t, r, harness.WireJSON),
		harness.RPCStatus{Code: wireRPCInvalidArgument, Message: wireContentTypeMessage})
}

// wireOrderCase is a request with two faults: the first check in the order must answer.
type wireOrderCase struct {
	name          string
	headers       map[string]string
	authorization string
	body          func(testing.TB) []byte
	status        int
	message       string
}

func wireOrderCases() []wireOrderCase {
	valid := func(t testing.TB) []byte { return wireValid(t, harness.WireJSON) }
	oversized := func(testing.TB) []byte { return wireZeros(5*wireMiB + 1) }
	return []wireOrderCase{
		{
			"a bad key wins over a bad Content-Type (check 1 before 2)",
			map[string]string{"Content-Type": "text/plain"},
			wireUnknownKey, valid, 401, "unauthenticated",
		},
		{
			"a bad key wins over a bad Content-Encoding (check 1 before 3)",
			map[string]string{"Content-Type": "application/json", "Content-Encoding": "br"},
			"Bearer nope", valid, 401, "unauthenticated",
		},
		{
			"a bad Content-Type wins over a bad Content-Encoding (check 2 before 3)",
			map[string]string{"Content-Type": "text/plain", "Content-Encoding": "br"},
			"", valid, 415, wireContentTypeMessage,
		},
		{
			"a bad Content-Encoding wins over an oversized body (check 3 before 4)",
			map[string]string{"Content-Type": "application/json", "Content-Encoding": "br"},
			"", oversized, 415, "Content-Encoding must be gzip or identity",
		},
		{
			"an oversized body wins over a malformed one (check 4 before 5)",
			map[string]string{"Content-Type": "application/json"},
			"", oversized, 413, "request body too large",
		},
	}
}

func (w *wireSuite) order(c wireOrderCase) func(*testing.T) {
	return func(t *testing.T) {
		tenant, _ := harness.SeedOwnedTenant(t, "wire-order")
		before := harness.SnapshotTenant(t, tenant.TenantID)
		headers := c.headers
		if c.authorization != "" {
			headers["Authorization"] = c.authorization
		}
		r := w.rawPost(t, tenant, headers, c.body(t))
		if r.Status != c.status {
			t.Fatalf("status %d, want %d: %s", r.Status, c.status, r.Body)
		}
		wantCode := wireRPCInvalidArgument
		if c.status == 401 {
			wantCode = wireRPCUnauthenticated
		}
		harness.Equal(t, "error body", harness.DecodeRPCStatus(t, r, harness.WireJSON), harness.RPCStatus{Code: wantCode, Message: c.message})
		harness.AssertUnchanged(t, tenant.TenantID, before)
	}
}

func TestWireContentType(t *testing.T) {
	w := &wireSuite{s: harness.StartServer(t)}
	for _, contentType := range []string{"text/plain", "application/xml", "multipart/form-data", ""} {
		name := contentType
		if name == "" {
			name = "none"
		}
		t.Run("answers 415 with a JSON body for Content-Type "+name+", and writes nothing", w.contentType(contentType))
	}
	t.Run("answers 415 with a JSON body also to a protobuf-looking body with an unsupported type", w.protobufLooking)
	for _, c := range wireOrderCases() {
		t.Run(c.name, w.order(c))
	}
}
