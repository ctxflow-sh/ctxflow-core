//go:build integration

package ingest

import (
	"fmt"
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
	if used := harness.IngestKeyOf(t, tenant).LastUsedAt; used != nil {
		t.Fatalf("api_key.last_used_at is %s before any request", *used)
	}

	harness.AssertPartialSuccess(t, harness.PostTraces(t, f.s, tenant.Secret, body), harness.WireJSON)

	harness.AssertUnchanged(t, tenant.TenantID, before)
	harness.Equal(t, "ledger rows", len(harness.Events(t, tenant)), 0)
	for _, table := range []string{"usage_counter", "span", "span_text", "end_user_trace", "span_rebuild_cursor"} {
		harness.Equal(t, "rows of "+table, countRows(t, table, tenant), 0)
	}
	// the key is touched before the response
	if harness.IngestKeyOf(t, tenant).LastUsedAt == nil {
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
	harness.AssertLeftOut(t, harness.PostTraces(t, f.s, tenant.Secret, body), "1 attribute left out: a user id is not accepted on a resource")
	harness.Equal(t, "ledger rows", len(harness.Events(t, tenant)), 0)
	f.awaitIgnoredTotal(t, cookie, tenant, func(total int) bool { return total == 1 })
}

// postBody posts a plain or gzipped body of the format to /v1/traces with the ingest key.
func (f *ingestSuite) postBody(t *testing.T, secret string, format harness.WireFormat, gzipped bool, body []byte) harness.Resp {
	t.Helper()
	encoding := harness.WireIdentity
	if gzipped {
		encoding = harness.WireGzip
	}
	return harness.PostWire(t, f.s, secret, harness.WireRequest{Format: format, Encoding: encoding, Body: body})
}

func (f *ingestSuite) gzipBody(t *testing.T) {
	tenant, cookie := harness.SeedOwnedTenant(t, "gzip-basic")
	body := []byte(harness.JSON(t, ingRequest("99999999999999a1")))
	harness.AssertPartialSuccess(t, f.postBody(t, tenant.Secret, harness.WireJSON, true, body), harness.WireJSON)
	requireKinds(t, harness.Events(t, tenant), "resource", "scope", "span")
	harness.Equal(t, "spans listed", spanIDs(f.spans(t, cookie, tenant)), []string{"99999999999999a1"})
}

func (f *ingestSuite) longNestedKey(t *testing.T) {
	harness.Serial(t) // bounded in time: it runs alone, see harness.Serial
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
	r := f.postBody(t, tenant.Secret, harness.WireJSON, false, []byte(body))
	if took := time.Since(started); took >= time.Second {
		t.Errorf("the request took %s, want under 1 s", took)
	}
	r.RequireStatus(t, http.StatusOK)
	harness.Equal(t, "ledger rows that keep the attribute", harness.One[int](t,
		`select count(*)::int from evidence_event where tenant_id = $1 and payload::text like '%wrapper%'`, tenant.TenantID), 0)
}

// manySpans is the rule of bytes only: no limit on the spans of a request under the body limit.
func (f *ingestSuite) manySpans(t *testing.T) {
	const count = 20_001
	tenant := harness.SeedTenant(t, "many-spans")
	spans := make([]harness.OTLPSpan, count)
	for i := range spans {
		spans[i] = harness.WireSpan(harness.WireSpanOptions{SpanID: fmt.Sprintf("%016x", i+1), Name: "w"})
	}
	// protobuf, so that the request stays well under the body limit
	body := harness.EncodeExport(t, harness.WireProtobuf, harness.ExportRequest(harness.ExportOptions{Spans: spans}))
	harness.AssertPartialSuccess(t, f.postBody(t, tenant.Secret, harness.WireProtobuf, false, body), harness.WireProtobuf)
	harness.Equal(t, "spans stored", countRows(t, "span", tenant), count)
}

// amplification: there is no limit on the objects a body decodes to, so a plain body under the body limit is accepted
// (it has no span, so nothing is written); the same as gzip is a bomb, refused by the guard on the decompressed size.
func (f *ingestSuite) amplification(t *testing.T) {
	tenant := harness.SeedTenant(t, "amplify")
	flood := []byte(`{"resourceSpans":[` + strings.Repeat("{},", 1_699_999) + `{}]}`)
	// Protobuf: 2.6 million empty resource_spans (field 1, length 0).
	empties := make([]byte, 5_200_000)
	for i := 0; i < len(empties); i += 2 {
		empties[i] = 0x0a
	}

	harness.AssertPartialSuccess(t, f.postBody(t, tenant.Secret, harness.WireJSON, false, flood), harness.WireJSON)
	harness.AssertPartialSuccess(t, f.postBody(t, tenant.Secret, harness.WireProtobuf, false, empties), harness.WireProtobuf)
	harness.Equal(t, "ledger rows of the accepted bodies with no span", harness.One[int](t,
		`select count(*)::int from evidence_event where tenant_id = $1`, tenant.TenantID), 0)

	before := harness.SnapshotTenant(t, tenant.TenantID)
	gzJSON := f.postBody(t, tenant.Secret, harness.WireJSON, true, flood)
	gzJSON.RequireStatus(t, http.StatusRequestEntityTooLarge)
	harness.Equal(t, "OTLP status code", harness.DecodeRPCStatus(t, gzJSON, harness.WireJSON).Code, 3)
	f.postBody(t, tenant.Secret, harness.WireProtobuf, true, empties).RequireStatus(t, http.StatusRequestEntityTooLarge)
	harness.AssertUnchanged(t, tenant.TenantID, before)
}
