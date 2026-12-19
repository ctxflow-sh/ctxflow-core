//go:build integration

package ingest

import (
	"fmt"
	"regexp"
	"strings"
	"testing"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

// wireRejection is one class of rejected request; it runs for every format and encoding it lists.
type wireRejection struct {
	name    string
	status  int
	code    int
	message string
	// pattern, when set, is matched instead of message.
	pattern *regexp.Regexp
	// formats and encodings default to all of them.
	formats   []harness.WireFormat
	encodings []harness.WireEncoding
	body      func(t testing.TB, format harness.WireFormat) []byte
	// precompressed says that body is already the wire body.
	precompressed bool
	// authorization is the Authorization header; noAuthorization sends none.
	authorization   string
	noAuthorization bool
	headers         map[string]string
}

func wireWithAttributes(attrs ...harness.KeyValue) func(testing.TB, harness.WireFormat) []byte {
	return func(t testing.TB, format harness.WireFormat) []byte {
		span := wireSpan(harness.WireSpanOptions{Attributes: attrs})
		return harness.EncodeExport(t, format, wireExport(harness.ExportOptions{Spans: []harness.OTLPSpan{span}}))
	}
}

func wireWithSpan(o harness.WireSpanOptions) func(testing.TB, harness.WireFormat) []byte {
	return func(t testing.TB, format harness.WireFormat) []byte {
		return harness.EncodeExport(t, format, wireExport(harness.ExportOptions{Spans: []harness.OTLPSpan{wireSpan(o)}}))
	}
}

func wireValidBody(t testing.TB, format harness.WireFormat) []byte { return wireValid(t, format) }

func wireRawBody(text string) func(testing.TB, harness.WireFormat) []byte {
	return func(testing.TB, harness.WireFormat) []byte { return []byte(text) }
}

func wireInvalidRequest(rest string) *regexp.Regexp {
	return regexp.MustCompile(`^invalid ExportTraceServiceRequest` + rest + `$`)
}

// wireNested is an attribute value of arrays nested depth deep.
func wireNested(depth int) map[string]any {
	value := map[string]any{"stringValue": "leaf"}
	for range depth {
		value = map[string]any{"arrayValue": map[string]any{"values": []any{value}}}
	}
	return value
}

func wireAnyValue(key string, value map[string]any) harness.KeyValue {
	return harness.KeyValue{"key": key, "value": value}
}

// wireRejectionsAuth are the 401 rows (check 1: the key) and the 415 encoding rows (check 3).
func wireRejectionsAuth() []wireRejection {
	rows := []wireRejection{
		{name: "401 no Authorization header", noAuthorization: true},
		{name: "401 a malformed token", authorization: "Bearer nope"},
		{name: "401 a well-formed key that does not exist", authorization: wireUnknownKey},
		{name: "401 a scheme other than Bearer", authorization: "Basic Zm9vOmJhcg=="},
	}
	for i := range rows {
		rows[i].status, rows[i].code, rows[i].message, rows[i].body = 401, wireRPCUnauthenticated, "unauthenticated", wireValidBody
	}
	// the content-type 415 has its own test (its body is JSON)
	for _, encoding := range []string{"br", "x-gzip", "deflate"} {
		rows = append(rows, wireRejection{
			name: "415 Content-Encoding " + encoding, status: 415, code: wireRPCInvalidArgument,
			message:   "Content-Encoding must be gzip or identity",
			encodings: []harness.WireEncoding{harness.WireIdentity}, body: wireValidBody,
			headers: map[string]string{"Content-Encoding": encoding},
		})
	}
	return rows
}

// wireRejectionsSize are the 413 rows (sizes, check 4, and counts, check 5) and the malformed-body 400 rows.
func wireRejectionsSize() []wireRejection {
	tooLarge := func(name string, encoding harness.WireEncoding, body func(testing.TB, harness.WireFormat) []byte, pre bool) wireRejection {
		return wireRejection{
			name: name, status: 413, code: wireRPCInvalidArgument, message: "request body too large",
			encodings: []harness.WireEncoding{encoding}, body: body, precompressed: pre,
		}
	}
	gzipped := func(n int) func(testing.TB, harness.WireFormat) []byte {
		return func(t testing.TB, _ harness.WireFormat) []byte { return harness.Gzip(t, wireZeros(n)) }
	}
	manySpans := func(t testing.TB, format harness.WireFormat) []byte {
		spans := make([]harness.OTLPSpan, 20_001)
		for i := range spans {
			spans[i] = wireSpan(harness.WireSpanOptions{SpanID: fmt.Sprintf("%016x", i+1)})
		}
		return harness.EncodeExport(t, format, wireExport(harness.ExportOptions{Spans: spans}))
	}
	return []wireRejection{
		tooLarge("413 body over the limit", harness.WireIdentity,
			func(testing.TB, harness.WireFormat) []byte { return wireZeros(5*wireMiB + 1) }, false),
		tooLarge("413 inflated body over the limit", harness.WireGzip, gzipped(6*wireMiB), true),
		tooLarge("413 inflated body over 100 times the compressed size and 256 KiB", harness.WireGzip, gzipped(300*1024), true),
		{name: "413 more than 20000 spans", status: 413, code: wireRPCInvalidArgument, message: "request has too many elements", body: manySpans},
		{
			name: "400 malformed gzip", status: 400, code: wireRPCInvalidArgument, message: "malformed gzip body",
			encodings: []harness.WireEncoding{harness.WireGzip}, precompressed: true, body: wireRawBody("this is not gzip data at all"),
		},
		{
			name: "400 malformed json", status: 400, code: wireRPCInvalidArgument, message: "malformed json request",
			formats: []harness.WireFormat{harness.WireJSON}, body: wireRawBody(`{"resourceSpans": [`),
		},
		{
			name: "400 malformed protobuf", status: 400, code: wireRPCInvalidArgument, message: "malformed protobuf request",
			formats: []harness.WireFormat{harness.WireProtobuf}, body: wireRawBody("\x0a\xff\xff"),
		},
		{
			name: "400 schema failure", status: 400, code: wireRPCInvalidArgument, pattern: wireInvalidRequest(`( at .+)?`),
			formats: []harness.WireFormat{harness.WireJSON}, body: wireRawBody(`{"resourceSpans":"no"}`),
		},
		{
			name: "400 negative timestamp", status: 400, code: wireRPCInvalidArgument, pattern: wireInvalidRequest(`( at .+)?`),
			formats: []harness.WireFormat{harness.WireJSON}, body: wireWithSpan(harness.WireSpanOptions{Start: "-1"}),
		},
	}
}

// wireRejectionsIDs are the 400 rows about ids (check 6).
func wireRejectionsIDs() []wireRejection {
	invalid := func(name, pattern string, o harness.WireSpanOptions) wireRejection {
		return wireRejection{
			name: name, status: 400, code: wireRPCInvalidArgument,
			pattern: regexp.MustCompile(pattern), body: wireWithSpan(o),
		}
	}
	zero32, zero16 := strings.Repeat("0", 32), strings.Repeat("0", 16)
	return []wireRejection{
		invalid("400 all-zero trace id", `^span \d+: invalid trace id$`, harness.WireSpanOptions{TraceID: zero32}),
		{
			name: "400 trace id of the wrong length", status: 400, code: wireRPCInvalidArgument,
			message: "invalid ExportTraceServiceRequest at resourceSpans.0.scopeSpans.0.spans.0.traceId",
			body:    wireWithSpan(harness.WireSpanOptions{TraceID: strings.Repeat("ab", 15)}),
		},
		invalid("400 all-zero span id", `^span \d+: invalid span id$`, harness.WireSpanOptions{SpanID: zero16}),
		invalid("400 all-zero parent span id", `^span \d+: invalid parent span id$`, harness.WireSpanOptions{ParentSpanID: zero16}),
		invalid("400 invalid id in a link", `^span \d+: invalid id in link 0$`, harness.WireSpanOptions{
			Links: []any{map[string]any{"traceId": zero32, "spanId": "2222222222222222"}},
		}),
	}
}

// wireRejectionsAttributes are the 400 rows about attributes and content.
func wireRejectionsAttributes() []wireRejection {
	bad := func(name string, body func(testing.TB, harness.WireFormat) []byte, message string, pattern string, formats ...harness.WireFormat) wireRejection {
		r := wireRejection{name: name, status: 400, code: wireRPCInvalidArgument, message: message, formats: formats, body: body}
		if pattern != "" {
			r.pattern = regexp.MustCompile(pattern)
		}
		return r
	}
	str := harness.Attribute
	jsonOnly := harness.WireJSON
	const utf8Message = "strings must be well-formed UTF-8 text without U+0000"
	return []wireRejection{
		bad("400 repeated attribute key", wireWithAttributes(str("app.dup", "a"), str("app.dup", "b")), "attribute key app.dup is repeated", ""),
		bad("400 nested ctxflow key under a plain top-level key", wireWithAttributes(wireAnyValue("app.wrapper",
			map[string]any{"kvlistValue": map[string]any{"values": []any{str("ctxflow.llm.model", "m")}}})),
			"", `^attribute key .+ is reserved and only valid at the top level$`),
		bad("400 non-ASCII attribute key", wireWithAttributes(str("app.claveñ", "a")),
			"", `^attribute key .+ must be plain ASCII without format characters$`),
		bad("400 value nested deeper than 32", wireWithAttributes(wireAnyValue("app.deep", wireNested(40))),
			"attribute value is nested too deeply", ""),
		bad("400 NUL in a string", wireWithAttributes(str("app.nul", "a\x00b")), utf8Message, ""),
		bad("400 lone surrogate in a string", func(t testing.TB, format harness.WireFormat) []byte {
			// Go text cannot hold a lone surrogate: the escape goes in after the encoding
			body := wireWithAttributes(str("app.lone", "a@surrogate@b"))(t, format)
			return []byte(strings.Replace(string(body), "@surrogate@", `\ud800`, 1))
		}, utf8Message, "", jsonOnly),
		bad("400 known key of the wrong type", wireWithAttributes(str("ctxflow.llm.tokens.input", "many")),
			"", `^.+: attribute .*ctxflow\.llm\.tokens\.input.*$`),
		bad("400 int64 out of range", wireWithAttributes(wireAnyValue("app.big", map[string]any{"intValue": "9223372036854775808"})),
			"int64 value out of range", "", jsonOnly),
		bad("400 more than one AnyValue member", wireWithAttributes(wireAnyValue("app.two", map[string]any{"stringValue": "a", "boolValue": true})),
			"attribute value has more than one member", "", jsonOnly),
		bad("400 bytesValue that is not base64", wireWithAttributes(wireAnyValue("app.b", map[string]any{"bytesValue": "***"})),
			"bytesValue is not valid base64", "", jsonOnly),
		bad("400 content in a resource", func(t testing.TB, format harness.WireFormat) []byte {
			return harness.EncodeExport(t, format, wireExport(harness.ExportOptions{Resource: []harness.KeyValue{str("input.value", "secret")}}))
		}, "", `^attribute .+ carries content and is not accepted$`),
		bad("400 content in a scope", func(t testing.TB, format harness.WireFormat) []byte {
			scope := map[string]any{"name": "it", "attributes": []harness.KeyValue{str("output.value", "secret")}}
			return harness.EncodeExport(t, format, wireExport(harness.ExportOptions{Scope: scope}))
		}, "", `^attribute .+ carries content and is not accepted$`),
	}
}

// wireRejectionRows are the rows of the rejections matrix, in the order of the checks.
func wireRejectionRows() []wireRejection {
	var rows []wireRejection
	for _, group := range [][]wireRejection{wireRejectionsAuth(), wireRejectionsSize(), wireRejectionsIDs(), wireRejectionsAttributes()} {
		rows = append(rows, group...)
	}
	return rows
}

// rejected sends the row in one format and encoding and checks the answer and that nothing was written.
func (w *wireSuite) rejected(tenant harness.Tenant, row wireRejection, format harness.WireFormat, encoding harness.WireEncoding) func(*testing.T) {
	return func(t *testing.T) {
		beforeSnapshot := harness.SnapshotTenant(t, tenant.TenantID)
		beforeKey := harness.IngestKeyOf(t, tenant)

		r := w.post(t, tenant, harness.WireRequest{
			Format: format, Encoding: encoding, Body: row.body(t, format), Precompressed: row.precompressed,
			Headers: row.headers, Authorization: row.authorization, NoAuthorization: row.noAuthorization,
		})

		if r.Status != row.status {
			t.Fatalf("status %d, want %d: %s", r.Status, row.status, r.Body)
		}
		wireAssertRejectionBody(t, r, format, row)
		// nothing written: rows of the tenant, the key (not touched, nothing recorded)
		harness.AssertUnchanged(t, tenant.TenantID, beforeSnapshot)
		afterKey := harness.IngestKeyOf(t, tenant)
		if row.status == 401 {
			// a rejection is recorded after the response: only the touch (before it) is checked here
			beforeKey.LastRejectedAt, beforeKey.LastRejectionReason = afterKey.LastRejectedAt, afterKey.LastRejectionReason
		}
		harness.Equal(t, "key state", afterKey, beforeKey)
	}
}

// wireAssertRejectionBody checks the error body, the code and the headers of a rejection.
func wireAssertRejectionBody(t *testing.T, r harness.Resp, format harness.WireFormat, row wireRejection) {
	t.Helper()
	body := harness.DecodeRPCStatus(t, r, format)
	if body.Code != row.code {
		t.Errorf("code %d, want %d", body.Code, row.code)
	}
	if row.pattern != nil && !row.pattern.MatchString(body.Message) {
		t.Errorf("message %q does not match %s", body.Message, row.pattern)
	} else if row.pattern == nil && body.Message != row.message {
		t.Errorf("message %q, want %q", body.Message, row.message)
	}
	if row.status == 401 && r.Header.Get("WWW-Authenticate") != "Bearer" {
		t.Errorf("WWW-Authenticate %q, want Bearer", r.Header.Get("WWW-Authenticate"))
	}
	if _, present := r.Header["Retry-After"]; present {
		t.Errorf("Retry-After %q on a rejection", r.Header.Get("Retry-After"))
	}
}

func TestWireRejections(t *testing.T) {
	w := &wireSuite{s: harness.StartServer(t)}
	tenant, _ := harness.SeedOwnedTenant(t, "wire-reject")
	for _, row := range wireRejectionRows() {
		formats, encodings := row.formats, row.encodings
		if formats == nil {
			formats = harness.WireFormats
		}
		if encodings == nil {
			encodings = harness.WireEncodings
		}
		for _, format := range formats {
			for _, encoding := range encodings {
				t.Run(fmt.Sprintf("%s [%s, %s]", row.name, format, encoding), w.rejected(tenant, row, format, encoding))
			}
		}
	}
}
