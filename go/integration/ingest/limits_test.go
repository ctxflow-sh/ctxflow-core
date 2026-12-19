//go:build integration

package ingest

import (
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

// emptyExports are the exports with no span.
var (
	exportNoResourceSpans = map[string]any{"resourceSpans": []any{}}
	exportEmptyScopeSpans = map[string]any{"resourceSpans": []any{map[string]any{
		"resource":   map[string]any{"attributes": []any{}},
		"scopeSpans": []any{map[string]any{"scope": map[string]any{"name": "s"}, "spans": []any{}}},
	}}}
)

func (f *ingestSuite) emptyNoResourceSpans(t *testing.T) { f.emptyExport(t, exportNoResourceSpans) }

func (f *ingestSuite) emptyScopeSpans(t *testing.T) { f.emptyExport(t, exportEmptyScopeSpans) }

// emptyExport posts an export with no span and checks that it is accepted, that nothing is written and that the key is
// touched.
func (f *ingestSuite) emptyExport(t *testing.T, body map[string]any) {
	tenant := harness.SeedTenant(t, "empty")
	before := harness.SnapshotTenant(t, tenant.TenantID)
	beforeB := harness.SnapshotTenant(t, f.w.B.Tenant.TenantID)
	if used := keyLastUsed(t, tenant); used != nil {
		t.Fatalf("api_key.last_used_at is %s before any request", used)
	}

	assertAccepted(t, harness.PostTraces(t, f.s, tenant.Secret, body))

	harness.AssertUnchanged(t, tenant.TenantID, before)
	harness.Equal(t, "ledger rows", len(harness.Events(t, tenant)), 0)
	for _, table := range []string{"usage_counter", "span", "span_text", "end_user_trace", "span_rebuild_cursor"} {
		harness.Equal(t, "rows of "+table, countRows(t, table, tenant), 0)
	}
	// the key is touched before the response
	if keyLastUsed(t, tenant) == nil {
		t.Error("the key was not touched")
	}
	harness.AssertUnchanged(t, f.w.B.Tenant.TenantID, beforeB)
}

func (f *ingestSuite) emptyCountsLeftOut(t *testing.T) {
	tenant, cookie := harness.SeedOwnedTenant(t, "empty-ignored")
	body := map[string]any{"resourceSpans": []any{map[string]any{
		"resource":   map[string]any{"attributes": []harness.KeyValue{str("user.id", "someone")}},
		"scopeSpans": []any{},
	}}}
	assertAccepted(t, harness.PostTraces(t, f.s, tenant.Secret, body))
	harness.Equal(t, "ledger rows", len(harness.Events(t, tenant)), 0)
	f.awaitIgnoredTotal(t, cookie, tenant, func(total int) bool { return total == 1 })
}

// postBytes posts raw bytes to /v1/traces with the content type, the ingest key and an optional gzip encoding.
func (f *ingestSuite) postBytes(t *testing.T, secret, contentType string, gzipped bool, body []byte) harness.Resp {
	t.Helper()
	headers := map[string]string{"Content-Type": contentType, "Authorization": "Bearer " + secret}
	if gzipped {
		headers["Content-Encoding"] = "gzip"
		body = harness.Gzip(t, body)
	}
	return harness.Raw(t, f.s, http.MethodPost, "/v1/traces", headers, body)
}

func (f *ingestSuite) gzipBody(t *testing.T) {
	tenant, cookie := harness.SeedOwnedTenant(t, "gzip-basic")
	body := []byte(harness.JSON(t, ingRequest("99999999999999a1")))
	assertAccepted(t, f.postBytes(t, tenant.Secret, "application/json", true, body))
	requireKinds(t, harness.Events(t, tenant), "resource", "scope", "span")
	harness.Equal(t, "spans listed", spanIDs(f.spans(t, cookie, tenant)), []string{"99999999999999a1"})
}

func (f *ingestSuite) longNestedKey(t *testing.T) {
	tenant := harness.SeedTenant(t, "long-key")
	// The leaves are spliced in as text: a 150k-entry object tree is slow to encode.
	var leaves []string
	for size := 0; size < 1_800_000; {
		leaf := `{"key":"` + strconv.FormatInt(int64(len(leaves)), 36) + `"}`
		leaves = append(leaves, leaf)
		size += len(leaf) + 1
	}
	const marker = "__leaves__"
	wrapper := harness.KeyValue{"key": "wrapper", "value": map[string]any{"kvlistValue": map[string]any{"values": []any{map[string]any{
		"key":   strings.Repeat("x", 3_000_000),
		"value": map[string]any{"kvlistValue": map[string]any{"values": []any{map[string]any{"key": marker}}}},
	}}}}}
	body := strings.Replace(harness.JSON(t, ingRequest("00f067aa0ba902b7", wrapper)), `{"key":"`+marker+`"}`, strings.Join(leaves, ","), 1)

	started := time.Now()
	r := f.postBytes(t, tenant.Secret, "application/json", false, []byte(body))
	if took := time.Since(started); took >= time.Second {
		t.Errorf("the request took %s, want under 1 s", took)
	}
	r.RequireStatus(t, http.StatusOK)
	harness.Equal(t, "ledger rows that keep the attribute", harness.One[int](t,
		`select count(*)::int from evidence_event where tenant_id = $1 and payload::text like '%wrapper%'`, tenant.TenantID), 0)
}

func (f *ingestSuite) amplification(t *testing.T) {
	tenant := harness.SeedTenant(t, "amplify")
	before := harness.SnapshotTenant(t, tenant.TenantID)
	flood := []byte(`{"resourceSpans":[` + strings.Repeat("{},", 1_699_999) + `{}]}`)
	// Protobuf: 2.6 million empty resource_spans (field 1, length 0).
	empties := make([]byte, 5_200_000)
	for i := 0; i < len(empties); i += 2 {
		empties[i] = 0x0a
	}

	plainJSON := f.postBytes(t, tenant.Secret, "application/json", false, flood)
	plainJSON.RequireStatus(t, http.StatusRequestEntityTooLarge)
	harness.Equal(t, "OTLP status", ingStatus(t, plainJSON), rpcStatus{Code: 3, Message: "request has too many elements"})
	f.postBytes(t, tenant.Secret, "application/x-protobuf", false, empties).RequireStatus(t, http.StatusRequestEntityTooLarge)

	gzJSON := f.postBytes(t, tenant.Secret, "application/json", true, flood)
	gzJSON.RequireStatus(t, http.StatusRequestEntityTooLarge)
	harness.Equal(t, "OTLP status code", ingStatus(t, gzJSON).Code, 3)
	f.postBytes(t, tenant.Secret, "application/x-protobuf", true, empties).RequireStatus(t, http.StatusRequestEntityTooLarge)
	harness.AssertUnchanged(t, tenant.TenantID, before)
}
