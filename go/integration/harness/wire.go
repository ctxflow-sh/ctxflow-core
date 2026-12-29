package harness

import (
	"encoding/base64"
	"encoding/hex"
	"maps"
	"math"
	"net/http"
	"strings"
	"testing"

	tracev1 "go.opentelemetry.io/proto/otlp/trace/v1"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/encoding/protowire"
	"google.golang.org/protobuf/proto"
)

// WireFormat is the body format of an OTLP/HTTP request.
type WireFormat string

// The two body formats of POST /v1/traces.
const (
	WireJSON     WireFormat = "json"
	WireProtobuf WireFormat = "protobuf"
)

// WireFormats lists every body format.
var WireFormats = []WireFormat{WireJSON, WireProtobuf}

// ContentType is the media type of the format.
func (f WireFormat) ContentType() string {
	if f == WireProtobuf {
		return "application/x-protobuf"
	}
	return "application/json"
}

// WireEncoding is the Content-Encoding a request is sent with.
type WireEncoding string

// The encodings of a request body. WireIdentity sends no Content-Encoding header.
const (
	WireIdentity WireEncoding = "identity"
	WireGzip     WireEncoding = "gzip"
)

// WireEncodings lists every encoding.
var WireEncodings = []WireEncoding{WireIdentity, WireGzip}

// idKeys are the OTLP/JSON keys that hold ids: hex text in JSON, bytes in protobuf.
var idKeys = map[string]bool{"traceId": true, "spanId": true, "parentSpanId": true}

// protoJSON rewrites the ids of a decoded OTLP/JSON value from hex to the base64 text protojson expects for bytes.
func protoJSON(t testing.TB, v any) any {
	t.Helper()
	switch x := v.(type) {
	case []any:
		out := make([]any, len(x))
		for i, e := range x {
			out[i] = protoJSON(t, e)
		}
		return out
	case map[string]any:
		out := make(map[string]any, len(x))
		for k, e := range x {
			text, isText := e.(string)
			if !idKeys[k] || !isText {
				out[k] = protoJSON(t, e)
				continue
			}
			raw, err := hex.DecodeString(text)
			if err != nil {
				t.Fatalf("id %s=%q is not hex: %v", k, text, err)
			}
			out[k] = base64.StdEncoding.EncodeToString(raw)
		}
		return out
	}
	return v
}

// EncodeExport is the plain body of an OTLP export request (an ExportTraceServiceRequest as a JSON object) in format:
// the JSON text, or the protobuf bytes with the ids as bytes. Everything else maps by name, as the OTLP/JSON mapping says.
func EncodeExport(t testing.TB, format WireFormat, request map[string]any) []byte {
	t.Helper()
	if format == WireJSON {
		return []byte(JSON(t, request))
	}
	var body []byte
	// the request goes through JSON text first, so that only generic values (maps, lists) reach protoJSON
	var generic map[string]any
	DecodeJSON(t, JSON(t, request), &generic)
	groups, _ := protoJSON(t, generic["resourceSpans"]).([]any)
	for _, group := range groups {
		var rs tracev1.ResourceSpans
		if err := protojson.Unmarshal([]byte(JSON(t, group)), &rs); err != nil {
			t.Fatalf("OTLP request is not valid protobuf JSON: %v", err)
		}
		raw, err := proto.Marshal(&rs)
		if err != nil {
			t.Fatalf("encode protobuf: %v", err)
		}
		body = protowire.AppendTag(body, 1, protowire.BytesType)
		body = protowire.AppendBytes(body, raw)
	}
	return body
}

// WireRequest is one POST /v1/traces of the wire tests.
type WireRequest struct {
	Format   WireFormat
	Encoding WireEncoding
	// Body is the plain body: PostWire compresses it for WireGzip unless Precompressed.
	Body []byte
	// Precompressed says that Body is already the wire body.
	Precompressed bool
	// Headers are sent as they are, over the ones the format and the encoding set.
	Headers map[string]string
	// Authorization is the Authorization header value; empty is the Bearer ingest key of the secret.
	Authorization string
	// NoAuthorization sends no Authorization header at all.
	NoAuthorization bool
}

// PostWire POSTs w to /v1/traces with the Bearer ingest key secret and returns the answer.
func PostWire(t testing.TB, s *Server, secret string, w WireRequest) Resp {
	t.Helper()
	body := w.Body
	if w.Encoding == WireGzip && !w.Precompressed {
		body = Gzip(t, body)
	}
	h := map[string]string{"Content-Type": w.Format.ContentType()}
	if w.Encoding == WireGzip {
		h["Content-Encoding"] = "gzip"
	}
	if !w.NoAuthorization {
		h["Authorization"] = "Bearer " + secret
		if w.Authorization != "" {
			h["Authorization"] = w.Authorization
		}
	}
	maps.Copy(h, w.Headers)
	if body == nil {
		body = []byte{}
	}
	return Raw(t, s, http.MethodPost, "/v1/traces", h, body)
}

// RPCStatus is the error body of OTLP/HTTP: google.rpc.Status without details.
type RPCStatus struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

// DecodeRPCStatus decodes the error body of r, which is JSON or protobuf by the format of the request, and checks that
// its Content-Type says so.
func DecodeRPCStatus(t testing.TB, r Resp, format WireFormat) RPCStatus {
	t.Helper()
	if got := r.Header.Get("Content-Type"); !strings.Contains(got, format.ContentType()) {
		t.Errorf("error Content-Type %q, want %s", got, format.ContentType())
	}
	if format == WireJSON {
		return Decode[RPCStatus](t, r)
	}
	var st RPCStatus
	body := r.Body
	for len(body) > 0 {
		num, typ, n := protowire.ConsumeTag(body)
		if n < 0 {
			t.Fatalf("error body is not protobuf: %x", r.Body)
		}
		body = body[n:]
		used := protowire.ConsumeFieldValue(num, typ, body)
		if used < 0 {
			t.Fatalf("error body is not protobuf: %x", r.Body)
		}
		switch {
		case num == 1 && typ == protowire.VarintType:
			v, _ := protowire.ConsumeVarint(body)
			if v <= math.MaxInt32 {
				st.Code = int(v)
			}
		case num == 2 && typ == protowire.BytesType:
			v, _ := protowire.ConsumeBytes(body)
			st.Message = string(v)
		}
		body = body[used:]
	}
	return st
}

// AssertLeftOut checks the JSON answer to an accepted export that left something out: 200 and the partial success with
// message as its errorMessage and nothing rejected.
func AssertLeftOut(t testing.TB, r Resp, message string) {
	t.Helper()
	r.RequireStatus(t, http.StatusOK)
	Equal(t, "body", string(r.Body), `{"partialSuccess":{"errorMessage":"`+message+`"}}`)
}

// AssertPartialSuccess checks the answer to an accepted export: 200, the Content-Type of the format and the empty
// partial success (`{"partialSuccess":{}}` in JSON, the bytes 0a00 in protobuf).
func AssertPartialSuccess(t testing.TB, r Resp, format WireFormat) {
	t.Helper()
	r.RequireStatus(t, http.StatusOK)
	if got := r.Header.Get("Content-Type"); !strings.Contains(got, format.ContentType()) {
		t.Errorf("Content-Type %q, want %s", got, format.ContentType())
	}
	want, got := `{"partialSuccess":{}}`, string(r.Body)
	if format == WireProtobuf {
		want, got = "0a00", hex.EncodeToString(r.Body)
	}
	if got != want {
		t.Errorf("body %q, want %q", got, want)
	}
}
