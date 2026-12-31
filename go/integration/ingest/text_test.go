//go:build integration

package ingest

import (
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

// withContent is one span with content on every channel, content-derived attributes and gated keys.
func withContent(spanID, input string) map[string]any {
	span := harness.WireSpan(harness.WireSpanOptions{
		SpanID: spanID, Name: "work", Status: map[string]any{"code": 2, "message": "boom"},
		Attributes: []harness.KeyValue{
			str("ctxflow.conversation.id", "c1"),
			str("ctxflow.conversation.title", "My title"),
			str("input.value", input),
			str("retrieval.documents.0.document.content", "Hello   World"),
			str("url.full", "https://user:pw@example.com:8443/a/b?q=1"),
			str("app.plain", "kept"),
		},
		Events: []any{map[string]any{
			"timeUnixNano": harness.SpanNanos(500), "name": "exception",
			"attributes": []harness.KeyValue{str("exception.message", "bad value")},
		}},
	})
	return harness.ExportRequest(harness.ExportOptions{Spans: []harness.OTLPSpan{span}})
}

// attrsOf maps the key of each attribute of a ledger span to its value.
func attrsOf(t *testing.T, span map[string]any) map[string]any {
	t.Helper()
	list, ok := span["attributes"].([]any)
	if !ok {
		t.Fatalf("span attributes are not a list: %v", span["attributes"])
	}
	out := map[string]any{}
	for _, a := range list {
		kv, ok := a.(map[string]any)
		if !ok {
			t.Fatalf("attribute %v is not an object", a)
		}
		key, _ := kv["key"].(string)
		out[key] = kv["value"]
	}
	return out
}

func (f *ingestSuite) textOff(t *testing.T) {
	off, offCookie := f.tenantWithText(t, "text-off", false)
	on, onCookie := f.tenantWithText(t, "text-on", true)
	beforeOn := harness.SnapshotTenant(t, on.TenantID)

	harness.AssertPartialSuccess(t, harness.PostTraces(t, f.s, off.Secret, withContent("cccccccccccccc01", "secret prompt")), harness.WireJSON)
	harness.AssertPartialSuccess(t, harness.PostTraces(t, f.s, on.Secret, withContent("cccccccccccccc01", "secret prompt")), harness.WireJSON)
	assertTextLedger(t, off, false)
	assertTextLedger(t, on, true)

	f.assertGatedKeysNotCounted(t, offCookie, off)
	harness.Equal(t, "span_text rows with text off", countRows(t, "span_text", off), 0)
	assertTextOnRows(t, on)

	// read back: both spans are listed
	harness.Equal(t, "spans of text off", spanIDs(f.spans(t, offCookie, off)), []string{"cccccccccccccc01", "cccccccccccccc09"})
	harness.Equal(t, "spans of text on", spanIDs(f.spans(t, onCookie, on)), []string{"cccccccccccccc01"})

	// text on, then off: text of the earlier span stays as it was, the later span has none
	stored := textRows(t, on)
	f.setStoreText(t, onCookie, on, false)
	harness.AssertPartialSuccess(t, harness.PostTraces(t, f.s, on.Secret, withContent("cccccccccccccc02", "secret prompt")), harness.WireJSON)
	harness.Equal(t, "span_text after text off", textRows(t, on), stored)
	harness.Equal(t, "spans of text on", len(f.spans(t, onCookie, on)), 2)
	if len(harness.ChangedTables(beforeOn, harness.SnapshotTenant(t, on.TenantID))) == 0 {
		t.Error("the tenant with text on did not change")
	}
}

// spanIDs lists the span ids, sorted.
func spanIDs(spans []spanSummary) []string {
	ids := make([]string, len(spans))
	for i, s := range spans {
		ids[i] = s.SpanID
	}
	slices.Sort(ids)
	return ids
}

// assertTextLedger checks the ledger and the projection of the withContent span of a tenant: no content in the
// ledger whatever the setting, the derived attributes in both modes, the gated key only with text on.
func assertTextLedger(t *testing.T, tenant harness.Tenant, on bool) {
	t.Helper()
	rows := harness.Events(t, tenant)
	requireKinds(t, rows, "resource", "scope", "span")
	harness.AssertChain(t, rows, tenant)
	span := spanOf(t, rows[2])
	assertAbsent(t, "the span payload", string(rows[2].Payload), "secret prompt", "bad value", "boom", "user:pw", "Hello   World")
	harness.Equal[any](t, "status", span["status"], harness.JSONValue(t, []byte(`{"code":2,"message":""}`)))
	attrs := attrsOf(t, span)
	want := map[string]string{
		"app.plain": `{"stringValue":"kept"}`,
		"ctxflow_core.hash.retrieval.documents.0.document.content": `{"stringValue":"` + harness.SHA256Hex("Hello World") + `"}`,
		"url.scheme":                      `{"stringValue":"https"}`,
		"server.address":                  `{"stringValue":"example.com"}`,
		"url.path":                        `{"stringValue":"/a/b"}`,
		"ctxflow_core.derived.url_source": `{"stringValue":"url.full"}`,
		"server.port":                     `{"intValue":"8443"}`,
	}
	for key, value := range want {
		harness.Equal[any](t, "attribute "+key, attrs[key], harness.JSONValue(t, []byte(value)))
	}
	_, gated := attrs["ctxflow.conversation.title"]
	harness.Equal(t, "the gated key is in the ledger", gated, on)

	type conversation struct {
		Key   *string `db:"conversation_key"`
		Title *string `db:"conversation_title"`
	}
	wantTitle := (*string)(nil)
	if on {
		wantTitle = new("My title")
	}
	harness.Equal(t, "span conversation", harness.Rows[conversation](t,
		`select conversation_key, conversation_title from span where environment_id = $1`, tenant.EnvironmentID),
		[]conversation{{Key: new("c1"), Title: wantTitle}})
	harness.Equal(t, "span_event.exception_message", harness.Rows[*string](t,
		`select exception_message from span_event where environment_id = $1`, tenant.EnvironmentID), []*string{nil})
}

// assertGatedKeysNotCounted sends a span with an unknown ctxflow.* key and checks that the first count of the
// environment is the one of that key: the gated keys are not counted as left out.
func (f *ingestSuite) assertGatedKeysNotCounted(t *testing.T, cookie string, tenant harness.Tenant) {
	t.Helper()
	harness.AssertLeftOut(t, harness.PostTraces(t, f.s, tenant.Secret, ingRequest("cccccccccccccc09", str("ctxflow.marker", "x"))), "1 attribute left out: unknown or reserved key")
	f.awaitIgnoredTotal(t, cookie, tenant, func(total int) bool { return total > 0 })
	counted := f.ignored(t, cookie, tenant)
	harness.Equal(t, "left-out total", counted.Total, 1)
	harness.Equal(t, "left-out keys", keysOf(counted.TopKeys), []string{"ctxflow.marker"})
}

// assertTextOnRows checks the text rows of the tenant that stores text.
func assertTextOnRows(t *testing.T, tenant harness.Tenant) {
	t.Helper()
	texts := textRows(t, tenant)
	locations := make([]string, len(texts))
	for i, x := range texts {
		locations[i] = x.Location + ":" + x.Key
	}
	harness.Equal(t, "span_text keys", locations, []string{
		"event:exception.message", "span:input.value", "span:retrieval.documents.0.document.content", "span:url.full", "status:status.message",
	})
	url := harness.Find(t, texts, "the url.full text", func(x textRow) bool { return x.Key == "url.full" })
	value := harness.Deref(t, url.Value, "the url.full text")
	if !strings.Contains(value, "example.com") || strings.Contains(value, "user:pw") {
		t.Errorf("url.full text %q: want the host and no credentials", value)
	}
}

// textRows reads the span_text rows of the environment in insertion order.
func textRows(t *testing.T, tenant harness.Tenant) []textRow {
	t.Helper()
	return harness.Rows[textRow](t, `select seq::int as seq, location, position, key, value, bytes, truncated, expired_at
		from span_text where environment_id = $1 order by location, key, id`, tenant.EnvironmentID)
}

func (f *ingestSuite) nulInContent(t *testing.T) {
	off, _ := f.tenantWithText(t, "nul-off", false)
	on, _ := f.tenantWithText(t, "nul-on", true)
	body := ingRequest("dddddddddddddd01", str("input.value", "a\x00b"))

	beforeOn := harness.SnapshotTenant(t, on.TenantID)
	refused := harness.PostTraces(t, f.s, on.Secret, body)
	refused.RequireStatus(t, http.StatusBadRequest)
	harness.Equal(t, "OTLP status", harness.DecodeRPCStatus(t, refused, harness.WireJSON), harness.RPCStatus{Code: 3, Message: "strings must be well-formed UTF-8 text without U+0000"})
	harness.AssertUnchanged(t, on.TenantID, beforeOn)

	harness.AssertPartialSuccess(t, harness.PostTraces(t, f.s, off.Secret, body), harness.WireJSON)
	requireKinds(t, harness.Events(t, off), "resource", "scope", "span")
	harness.Equal(t, "span_text rows with text off", countRows(t, "span_text", off), 0)
}
