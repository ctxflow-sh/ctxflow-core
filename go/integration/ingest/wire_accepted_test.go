//go:build integration

package ingest

import (
	"encoding/hex"
	"net/http"
	"slices"
	"sort"
	"strings"
	"testing"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

// wireRichAttributes is the same span attributes, rich in value types, for every accepted format.
func wireRichAttributes() []harness.KeyValue {
	value := func(kind string, v any) map[string]any { return map[string]any{"value": map[string]any{kind: v}} }
	kv := func(key string, kind string, v any) harness.KeyValue {
		out := value(kind, v)
		out["key"] = key
		return out
	}
	return []harness.KeyValue{
		harness.Attribute("app.string", "kept"),
		harness.Attribute("app.bool", true),
		harness.Attribute("app.int", int64(9007199254740993)),
		harness.Attribute("app.double", 1.5),
		kv("app.array", "arrayValue", map[string]any{"values": []any{
			map[string]any{"stringValue": "a"}, map[string]any{"intValue": "2"}}}),
		kv("app.kvlist", "kvlistValue", map[string]any{"values": []any{harness.Attribute("inner", "v")}}),
		kv("app.bytes", "bytesValue", "AQID"),
		{"key": "app.empty", "value": map[string]any{}},
		harness.Attribute("ctxflow.end_user.id", "wire-user"),
		harness.Attribute("input.value", "wire prompt"),
	}
}

// wireRichBody is the export of the span with the rich attributes.
func wireRichBody() map[string]any {
	return wireExport(harness.ExportOptions{
		Resource: []harness.KeyValue{harness.Attribute("service.name", "wire")},
		Spans:    []harness.OTLPSpan{wireSpan(harness.WireSpanOptions{Attributes: wireRichAttributes()})},
	})
}

// wireEncodingCases are the three ways a request names its encoding: no header, identity, gzip.
var wireEncodingCases = []string{"absent", "identity", "gzip"}

// acceptedFormat is one case of the accepted formats: the rich span in one format and encoding.
func (w *wireSuite) acceptedFormat(format harness.WireFormat, encoding string) func(*testing.T) {
	return func(t *testing.T) {
		tenant, cookie := harness.SeedOwnedTenant(t, "wire-"+string(format)+"-"+encoding)
		req := harness.WireRequest{Format: format, Encoding: harness.WireIdentity, Body: harness.EncodeExport(t, format, wireRichBody())}
		switch encoding {
		case "gzip":
			req.Encoding = harness.WireGzip
		case "identity":
			req.Headers = map[string]string{"Content-Encoding": "identity"}
		}
		// 1. response
		wireAssertPartialSuccess(t, w.post(t, tenant, req), format)

		// 2. side effects
		rows := harness.Events(t, tenant)
		if len(rows) != 3 {
			t.Fatalf("%d ledger rows, want 3", len(rows))
		}
		w.assertAcceptedLedger(t, rows)
		hashes := make([]string, len(rows))
		for i, r := range rows {
			hashes[i] = r.ContentHash
		}
		w.stored[string(format)+"/"+encoding] = hashes
		assertAcceptedProjection(t, tenant)

		// 3. read back
		type page struct {
			Items []struct {
				TraceID, SpanID, TraceRef, ServiceName string
				DurationMs                             int
			}
		}
		spans := harness.OK[page](t, harness.Get(t, w.s, harness.Credential{Cookie: cookie}, "/api/v1/environments/"+tenant.EnvironmentID+"/spans?limit=10"))
		item := harness.First(t, spans.Items, "spans")
		if len(spans.Items) != 1 || item.TraceID != wireTrace || item.SpanID != "1111111111111111" ||
			item.TraceRef != harness.StableRef(tenant.EnvironmentID, wireTrace) || item.ServiceName != "wire" || item.DurationMs != 1000 {
			t.Errorf("spans read back: %+v", spans.Items)
		}
	}
}

// assertAcceptedLedger checks the three rows of one accepted rich span: kinds, links, ids and the attributes as sent.
func (w *wireSuite) assertAcceptedLedger(t *testing.T, rows []harness.EventRow) {
	t.Helper()
	type kindRow struct {
		Seq  int
		Kind string
	}
	var got []kindRow
	for _, r := range rows {
		got = append(got, kindRow{r.Seq, r.Kind})
	}
	harness.Equal(t, "seq and kind", got, []kindRow{{1, "resource"}, {2, "scope"}, {3, "span"}})
	harness.Equal(t, "prev_hash of seq 1", rows[0].PrevHash, (*string)(nil))
	harness.Equal(t, "prev_hash of seq 2", rows[1].PrevHash, &rows[0].Hash)
	harness.Equal(t, "prev_hash of seq 3", rows[2].PrevHash, &rows[1].Hash)
	harness.Equal(t, "trace_id", rows[2].TraceID, harness.Ptr(wireTrace))
	harness.Equal(t, "span_id", rows[2].SpanID, harness.Ptr("1111111111111111"))
	// attribute values are stored as sent, whatever the format; content is split off
	var payload struct {
		Span struct{ Attributes any }
	}
	harness.DecodeJSON(t, string(rows[2].Payload), &payload)
	var want any
	kept := slices.DeleteFunc(wireRichAttributes(), func(a harness.KeyValue) bool { return a["key"] == "input.value" })
	harness.DecodeJSON(t, harness.JSON(t, kept), &want)
	harness.Equal(t, "stored attributes", payload.Span.Attributes, want)
}

// assertAcceptedProjection checks the span, text, counter and end-user rows of one accepted rich span.
func assertAcceptedProjection(t *testing.T, tenant harness.Tenant) {
	t.Helper()
	type spanRow struct {
		Seq    int    `db:"seq"`
		SpanID string `db:"span_id"`
		Name   string `db:"name"`
	}
	harness.Equal(t, "span rows", harness.Rows[spanRow](t, `select seq::int as seq, span_id, name from span where environment_id = $1`,
		tenant.EnvironmentID), []spanRow{{3, "1111111111111111", "w"}})
	type textRow struct {
		Seq      int     `db:"seq"`
		Location string  `db:"location"`
		Key      string  `db:"key"`
		Value    *string `db:"value"`
	}
	harness.Equal(t, "span_text rows", harness.Rows[textRow](t, `select seq::int as seq, location, key, value from span_text where environment_id = $1`,
		tenant.EnvironmentID), []textRow{{3, "span", "input.value", harness.Ptr("wire prompt")}})
	harness.Equal(t, "usage_counter", wireSpanCount(t, tenant), []int{1})
	type userRow struct {
		UserRef  string `db:"user_ref"`
		FirstSeq int    `db:"first_seq"`
	}
	harness.Equal(t, "end_user_trace rows", harness.Rows[userRow](t, `select user_ref, first_seq::int as first_seq from end_user_trace where environment_id = $1`,
		tenant.EnvironmentID), []userRow{{"wire-user", 3}})
	wireUsed(t, tenant)
}

// sameContent checks that every format and encoding stored the same content hashes (it uses what the cases stored).
func (w *wireSuite) sameContent(t *testing.T) {
	var keys, want []string
	for k := range w.stored {
		keys = append(keys, k)
	}
	for _, f := range harness.WireFormats {
		for _, e := range wireEncodingCases {
			want = append(want, string(f)+"/"+e)
		}
	}
	sort.Strings(keys)
	sort.Strings(want)
	harness.Equal(t, "formats and encodings stored", keys, want)
	reference := w.stored["json/absent"]
	if len(reference) != 3 {
		t.Fatalf("json/absent stored %d hashes, want 3", len(reference))
	}
	for name, hashes := range w.stored {
		harness.Equal(t, name, hashes, reference)
	}
}

// headerVariants accepts a media type with parameters and in upper case, and a Content-Encoding in upper case.
func (w *wireSuite) headerVariants(t *testing.T) {
	variants := []map[string]string{
		{"Content-Type": "application/json; charset=utf-8"},
		{"Content-Type": "APPLICATION/JSON"},
		{"Content-Type": "application/x-protobuf; proto=otlp"},
		{"Content-Encoding": "IDENTITY"},
		{"Content-Encoding": "GZIP"},
	}
	for _, headers := range variants {
		tenant, _ := harness.SeedOwnedTenant(t, "wire-headers")
		format := harness.WireJSON
		if strings.Contains(headers["Content-Type"], "protobuf") {
			format = harness.WireProtobuf
		}
		body := harness.EncodeExport(t, format, wireExport(harness.ExportOptions{}))
		if headers["Content-Encoding"] == "GZIP" {
			body = harness.Gzip(t, body)
		}
		h := map[string]string{"Content-Type": format.ContentType(), "Authorization": "Bearer " + tenant.Secret}
		for k, v := range headers {
			h[k] = v
		}
		if r := harness.Raw(t, w.s, http.MethodPost, "/v1/traces", h, body); r.Status != http.StatusOK {
			t.Fatalf("headers %v -> %d: %s", headers, r.Status, r.Body)
		}
		var kinds []string
		for _, e := range harness.Events(t, tenant) {
			kinds = append(kinds, e.Kind)
		}
		harness.Equal(t, "ledger kinds with "+harness.JSON(t, headers), kinds, []string{"resource", "scope", "span"})
	}
}

// emptyProtobuf accepts an empty protobuf body as an export with no span.
func (w *wireSuite) emptyProtobuf(t *testing.T) {
	tenant, _ := harness.SeedOwnedTenant(t, "wire-empty-proto")
	before := harness.SnapshotTenant(t, tenant.TenantID)
	r := w.post(t, tenant, harness.WireRequest{Format: harness.WireProtobuf, Encoding: harness.WireIdentity, Body: []byte{}})
	if r.Status != http.StatusOK || !strings.Contains(r.Header.Get("Content-Type"), "application/x-protobuf") ||
		hex.EncodeToString(r.Body) != "0a00" {
		t.Errorf("empty protobuf body -> %d %s %x", r.Status, r.Header.Get("Content-Type"), r.Body)
	}
	harness.AssertUnchanged(t, tenant.TenantID, before)
	// the key is touched before the response
	wireUsed(t, tenant)
}

func TestWireAcceptedFormats(t *testing.T) {
	w := &wireSuite{s: harness.StartServer(t), stored: map[string][]string{}}
	for _, format := range harness.WireFormats {
		for _, encoding := range wireEncodingCases {
			t.Run(string(format)+" with Content-Encoding "+encoding+": 200, ledger, projection, counters, read back", w.acceptedFormat(format, encoding))
		}
	}
	t.Run("stores the same content, byte for byte in the hashes, for every format and encoding", w.sameContent)
	t.Run("accepts a media type with parameters and in upper case, and a Content-Encoding in upper case", w.headerVariants)
	t.Run("accepts an empty protobuf body as an export with no span: 200, nothing written, key touched", w.emptyProtobuf)
}
