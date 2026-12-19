//go:build integration

package ingest

import (
	"testing"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

const (
	wireTrace = harness.DefaultTrace
	wireMiB   = 1024 * 1024
	// wireUnknownKey is a well-formed ingest key that does not exist.
	wireUnknownKey = "Bearer ctx_00000000_AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"
	// wireRPCUnauthenticated and wireRPCInvalidArgument are the google.rpc codes the ingest answers with.
	wireRPCInvalidArgument = 3
	wireRPCUnauthenticated = 16
	wireRPCExhausted       = 8
)

// wireSpan is harness.WireSpan with the defaults of the wire tests: span id 1111111111111111, name "w".
func wireSpan(o harness.WireSpanOptions) harness.OTLPSpan {
	if o.SpanID == "" {
		o.SpanID = "1111111111111111"
	}
	if o.Name == "" {
		o.Name = "w"
	}
	return harness.WireSpan(o)
}

// wireExport is one export request with the spans (one default span when none is given).
func wireExport(o harness.ExportOptions) map[string]any {
	if o.Spans == nil {
		o.Spans = []harness.OTLPSpan{wireSpan(harness.WireSpanOptions{})}
	}
	return harness.ExportRequest(o)
}

// wireValid is the plain body of a valid request.
func wireValid(t testing.TB, format harness.WireFormat) []byte {
	t.Helper()
	return harness.EncodeExport(t, format, wireExport(harness.ExportOptions{}))
}

// wireZeros is n zero bytes.
func wireZeros(n int) []byte { return make([]byte, n) }

// wireSuite is the tests of POST /v1/traces on the wire: formats, rejections and the cap.
type wireSuite struct {
	s *harness.Server
	// stored holds the content hashes of the ledger rows per format/encoding, filled by the accepted-formats cases.
	stored map[string][]string
}

func (w *wireSuite) post(t testing.TB, tenant harness.Tenant, req harness.WireRequest) harness.Resp {
	t.Helper()
	return harness.PostWire(t, w.s, tenant.Secret, req)
}
