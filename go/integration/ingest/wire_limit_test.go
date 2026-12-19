//go:build integration

package ingest

import (
	"math"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

// wireFourSpans is the plain body of four spans, one more than the cap of the limited server.
func wireFourSpans(t testing.TB, format harness.WireFormat) []byte {
	t.Helper()
	spans := make([]harness.OTLPSpan, 0, 4)
	for _, id := range []string{"a1", "a2", "a3", "a4"} {
		spans = append(spans, wireSpan(harness.WireSpanOptions{SpanID: strings.Repeat(id, 8)}))
	}
	return harness.EncodeExport(t, format, wireExport(harness.ExportOptions{Spans: spans}))
}

// assertRetryAfterNextMonth checks that Retry-After is the whole seconds left until the first of next month (UTC), to 5 s.
func assertRetryAfterNextMonth(t testing.TB, r harness.Resp) {
	t.Helper()
	now := time.Now().UTC()
	next := time.Date(now.Year(), now.Month()+1, 1, 0, 0, 0, 0, time.UTC)
	left := int(math.Ceil(next.Sub(now).Seconds()))
	harness.AssertRetryAfter(t, r, max(1, left-5), left+5)
}

// overCap checks that a request below the cap is accepted whole, and the next one is refused with 429 and Retry-After.
func (w *wireSuite) overCap(format harness.WireFormat, encoding harness.WireEncoding) func(*testing.T) {
	return func(t *testing.T) {
		tenant, _ := harness.SeedOwnedTenant(t, "wire-cap")
		send := func(body []byte) harness.Resp {
			return w.post(t, tenant, harness.WireRequest{Format: format, Encoding: encoding, Body: body})
		}
		// used 0 is below the cap (3): the request is accepted in full although it takes the count over it
		if first := send(wireFourSpans(t, format)); first.Status != http.StatusOK {
			t.Fatalf("first request -> %d: %s", first.Status, first.Body)
		}
		harness.Equal(t, "usage_counter", harness.UsageSpans(t, tenant), 4)
		harness.IngestKeyUsed(t, tenant)

		before := harness.SnapshotTenant(t, tenant.TenantID)
		beforeKey := harness.IngestKeyOf(t, tenant)
		res := send(wireValid(t, format))
		if res.Status != http.StatusTooManyRequests {
			t.Fatalf("request over the cap -> %d, want 429: %s", res.Status, res.Body)
		}
		harness.Equal(t, "error body", harness.DecodeRPCStatus(t, res, format), harness.RPCStatus{
			Code: wireRPCExhausted, Message: "monthly span limit reached: ingest resumes at the start of next month (UTC)",
		})
		assertRetryAfterNextMonth(t, res)
		harness.AssertUnchanged(t, tenant.TenantID, before)
		harness.Equal(t, "key state", harness.IngestKeyOf(t, tenant), beforeKey)

		// an export with no span is not checked against the cap
		empty := send(harness.EncodeExport(t, format, map[string]any{"resourceSpans": []any{}}))
		if empty.Status != http.StatusOK {
			t.Errorf("export with no span -> %d, want 200", empty.Status)
		}
		harness.AssertUnchanged(t, tenant.TenantID, before)
	}
}

// capAfterBody checks the body before the cap: an invalid request at the cap is 400, not 429.
func (w *wireSuite) capAfterBody(t *testing.T) {
	tenant, _ := harness.SeedOwnedTenant(t, "wire-cap-order")
	post := func(body []byte) int {
		return w.post(t, tenant, harness.WireRequest{Format: harness.WireJSON, Body: body}).Status
	}
	if status := post(wireFourSpans(t, harness.WireJSON)); status != http.StatusOK {
		t.Fatalf("request below the cap -> %d", status)
	}
	before := harness.SnapshotTenant(t, tenant.TenantID)
	invalid := harness.EncodeExport(t, harness.WireJSON, wireExport(harness.ExportOptions{
		Spans: []harness.OTLPSpan{wireSpan(harness.WireSpanOptions{TraceID: strings.Repeat("0", 32)})},
	}))
	if status := post(invalid); status != http.StatusBadRequest {
		t.Errorf("invalid request at the cap -> %d, want 400", status)
	}
	harness.AssertUnchanged(t, tenant.TenantID, before)
}

// capPerOrganization checks that the count is per organization: another organization at 0 is accepted.
func (w *wireSuite) capPerOrganization(t *testing.T) {
	tenant, _ := harness.SeedOwnedTenant(t, "wire-cap-other")
	r := w.post(t, tenant, harness.WireRequest{Format: harness.WireJSON, Body: wireValid(t, harness.WireJSON)})
	if r.Status != http.StatusOK {
		t.Errorf("organization at 0 -> %d, want 200: %s", r.Status, r.Body)
	}
}

func TestWireMonthlyLimit(t *testing.T) {
	w := &wireSuite{s: harness.StartServer(t, harness.WithEnvMap(map[string]string{
		"CTXFLOW_LIMITS_SPANS_PER_MONTH":       "3",
		"CTXFLOW_LIMITS_SPANS_HARD_CAP_FACTOR": "1",
		"CTXFLOW_ENTITLEMENTS_CACHE_SECONDS":   "0",
	}))}
	for _, format := range harness.WireFormats {
		for _, encoding := range harness.WireEncodings {
			name := string(format) + " " + string(encoding) + ": a request below the cap is accepted whole, the next one is refused with 429 and retry-after, nothing is written"
			t.Run(name, w.overCap(format, encoding))
		}
	}
	t.Run("checks the body before the cap: an invalid request at the cap is 400, not 429", w.capAfterBody)
	t.Run("counts per organization: another organization at 0 is accepted", w.capPerOrganization)
}
