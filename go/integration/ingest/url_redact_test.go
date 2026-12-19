//go:build integration

package ingest

import (
	"net/http"
	"strings"
	"testing"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

const urlTrace = "1af7651916cd43dd8448eb211c80319c"

// urlSpan is a client span (kind 3) on the trace with the ids and the attributes.
func urlSpan(trace, spanID, name string, attrs ...harness.KeyValue) harness.OTLPSpan {
	return harness.WireSpan(harness.WireSpanOptions{TraceID: trace, SpanID: spanID, Name: name, Kind: 3, Attributes: attrs})
}

// urlSecretsBody is an export whose attributes, events and links all carry URLs with a secret in the query, the
// fragment or the user info.
func urlSecretsBody() map[string]any {
	first := urlSpan(urlTrace, "00000000000000a1", "GET",
		str("url.full", "https://h/p?token=SECRET&x=1"),
		str("http.url", "https://u:PASSWD@h/q?token=SECRET#SECRETFRAG"),
		str("url.query", "token=SECRET"),
		str("http.target", "/t?token=SECRET"),
		str("server.address", "u:PASSWD@h"),
		str("url.original", "https://u:PASSWD@h/o?token=SECRET"),
		str("url.path", "/pp?token=SECRET"),
		str("url.fragment", "SECRET"),
		str("net.peer.name", "https://u:PASSWD@h/x?token=SECRET"),
		str("url.domain", "u:PASSWD@h"),
		str("input.value", "hello"),
	)
	first["events"] = []any{map[string]any{
		"timeUnixNano": "1700000000500000000", "name": "ev",
		"attributes": []harness.KeyValue{
			str("url.full", "https://h/e?token=SECRET"), str("url.original", "https://u:PASSWD@h/e?token=SECRET"),
		},
	}}
	first["links"] = []any{map[string]any{
		"traceId": urlTrace, "spanId": "00000000000000b1",
		"attributes": []harness.KeyValue{str("url.full", "https://h/l?token=SECRET"), str("http.url", "https://u:PASSWD@h/l#SECRET")},
	}}
	array := harness.KeyValue{"key": "url.full", "value": map[string]any{"arrayValue": map[string]any{
		"values": []any{map[string]any{"stringValue": "https://h/?token=SECRET"}},
	}}}
	return harness.ExportRequest(harness.ExportOptions{Spans: []harness.OTLPSpan{first, urlSpan(urlTrace, "00000000000000a2", "GET2", array)}})
}

// joinRows is the text of every row a query returns.
func joinRows(t *testing.T, sql string, args ...any) string {
	t.Helper()
	return strings.Join(harness.Rows[string](t, sql, args...), "\n")
}

// TestURLRedact checks that a URL secret never reaches what the server stores or shows, and that the parts of a URL
// the server derives are kept.
func TestURLRedact(t *testing.T) {
	s := harness.StartServer(t)
	t.Run("URL secrets never reach stored text, the ledger, the trace view or the export", func(t *testing.T) {
		tenant, cookie := harness.SeedOwnedTenant(t, "url-redact")
		harness.IngestOK(t, s, tenant.Secret, urlSecretsBody())
		cred := harness.Credential{Cookie: cookie}
		export := harness.Get(t, s, cred, "/api/v1/projects/"+tenant.ProjectID+"/export").RequireStatus(t, http.StatusOK)
		list := harness.OK[struct{ Items []struct{ TraceRef string } }](t,
			harness.Get(t, s, cred, "/api/v1/environments/"+tenant.EnvironmentID+"/traces?traceId="+urlTrace))
		ref := harness.First(t, list.Items, "the listed traces").TraceRef
		view := harness.Get(t, s, cred, "/api/v1/environments/"+tenant.EnvironmentID+"/traces/"+ref).RequireStatus(t, http.StatusOK)

		texts := joinRows(t, `select to_jsonb(x)::text from span_text x where project_id = $1`, tenant.ProjectID)
		children := joinRows(t, `select coalesce(attributes::text, 'null') from span_event where project_id = $1
			union all select coalesce(attributes::text, 'null') from span_link where project_id = $1`, tenant.ProjectID)
		stored := map[string]string{
			"export":   string(export.Body),
			"view":     string(view.Body),
			"rows":     joinRows(t, `select to_jsonb(s)::text from span s where project_id = $1`, tenant.ProjectID),
			"children": children,
			"texts":    texts,
			"events":   joinRows(t, `select payload::text from evidence_event where project_id = $1`, tenant.ProjectID),
		}
		for name, body := range stored {
			assertAbsent(t, name, body, "SECRET", "PASSWD")
		}
		for what, want := range map[string]string{"children": "https://h/e", "export": "https://h/p", "texts": "https://h/p"} {
			if !strings.Contains(stored[what], want) {
				t.Errorf("%s lacks %q", what, want)
			}
		}
		if !strings.Contains(stored["export"], "hello") {
			t.Error(`export lacks "hello"`)
		}
	})
	t.Run("keeps the derived URL parts", func(t *testing.T) {
		tenant := harness.SeedTenant(t, "url-redact-parts")
		span := urlSpan("2af7651916cd43dd8448eb211c80319c", "00000000000000c1", "GET", str("url.full", "https://h/p?token=SECRET&x=1"))
		harness.IngestOK(t, s, tenant.Secret, harness.ExportRequest(harness.ExportOptions{Spans: []harness.OTLPSpan{span}}))
		type parts struct {
			Host   *string `db:"host"`
			Target *string `db:"target"`
		}
		harness.Equal(t, "derived parts", harness.Rows[parts](t,
			`select app_host as host, app_target as target from span where project_id = $1`, tenant.ProjectID),
			[]parts{{Host: harness.Ptr("h"), Target: harness.Ptr("/p")}})
	})
}
