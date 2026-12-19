//go:build integration

package ingest

import (
	"encoding/hex"
	"fmt"
	"net/http"
	"strings"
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

// wireKey is what the key row records about its use and its rejections; the times are text with microseconds, so two
// reads of an unchanged row are equal and a later time can be told from an earlier one.
type wireKey struct {
	LastUsedAt          *string `db:"last_used_at"`
	LastRejectedAt      *string `db:"last_rejected_at"`
	LastRejectionReason *string `db:"last_rejection_reason"`
}

const wireTimeText = `to_char(%s at time zone 'utc', 'YYYY-MM-DD"T"HH24:MI:SS.US"Z"')`

// wireKeyOf reads the key state of the ingest key of tenant.
func wireKeyOf(t testing.TB, tenant harness.Tenant) wireKey {
	t.Helper()
	return harness.One[wireKey](t, fmt.Sprintf(`select `+wireTimeText+` as last_used_at, `+wireTimeText+` as last_rejected_at,
		last_rejection_reason from api_key where id = $1`, "last_used_at", "last_rejected_at"), tenant.KeyID)
}

// wireUsed is the time the key was last used, and fails the test when it never was.
func wireUsed(t testing.TB, tenant harness.Tenant) string {
	t.Helper()
	return harness.Deref(t, wireKeyOf(t, tenant).LastUsedAt, "api_key.last_used_at")
}

// wireSpanCount is the span counter of the month for the environment.
func wireSpanCount(t testing.TB, tenant harness.Tenant) []int {
	t.Helper()
	return harness.Rows[int](t, `select spans::int from usage_counter where environment_id = $1`, tenant.EnvironmentID)
}

// wireAssertPartialSuccess checks the answer of an accepted export: 200 and the empty partial success.
func wireAssertPartialSuccess(t testing.TB, r harness.Resp, format harness.WireFormat) {
	t.Helper()
	if r.Status != http.StatusOK {
		t.Fatalf("POST /v1/traces -> %d: %s", r.Status, r.Body)
	}
	if got := r.Header.Get("Content-Type"); !strings.Contains(got, format.ContentType()) {
		t.Errorf("Content-Type %q, want %s", got, format.ContentType())
	}
	want := `{"partialSuccess":{}}`
	got := string(r.Body)
	if format == harness.WireProtobuf {
		want, got = "0a00", hex.EncodeToString(r.Body)
	}
	if got != want {
		t.Errorf("body %q, want %q", got, want)
	}
}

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
