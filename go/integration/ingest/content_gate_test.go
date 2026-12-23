//go:build integration

package ingest

import (
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"testing"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

// contentKeys are the attribute keys of the supported instrumentations that carry prompts, answers, tool arguments
// and tool results: never plain attributes of the ledger.
var contentKeys = []string{
	"lk.pii.user_name", "lk.pii.email.address",
	"lk.chat_ctx", "lk.user_transcript", "lk.user_input", "lk.input_text", "lk.response.text",
	"lk.response.function_calls", "lk.function_tool.arguments", "lk.function_tool.output", "lk.function_tools",
	"mlflow.spanInputs", "mlflow.spanOutputs", "mlflow.chat.tools",
	"gcp.vertex.agent.llm_request", "gcp.vertex.agent.llm_response", "gcp.vertex.agent.tool_call_args",
	"gcp.vertex.agent.tool_response", "gcp.vertex.agent.data",
	"pydantic_ai.all_messages", "final_result", "all_messages_events", "tool_arguments", "tool_response",
	"model_request_parameters",
	"openai.agents.function.input", "openai.agents.function.output",
	"genkit:input", "genkit:output",
	"flue.turn.input", "flue.turn.output", "flue.tool.arguments", "flue.tool.result", "flue.task.prompt",
	"flue.task.result", "flue.operation.result", "flue.workflow.payload", "flue.workflow.result",
}

// genericKeys are bare keys that are not content: they stay on the span.
var genericKeys = []string{"prompt", "input", "output", "result"}

// userMetadataKeys are the keys under ai.telemetry.metadata. that are identifiers, not content.
var userMetadataKeys = []string{
	"ai.telemetry.metadata.userId", "ai.telemetry.metadata.sessionId",
	"ai.telemetry.metadata.ctxflow_conversation_id", "ai.telemetry.metadata.ctxflow_end_user_id",
	"ai.telemetry.metadata.langfuse_session_id", "ai.telemetry.metadata.langfuse_user_id",
}

// otherMetadataKeys are under ai.telemetry.metadata. and are not identifiers: they stay content. threadId is free
// metadata since the Vercel identifier rows no longer map it.
var otherMetadataKeys = []string{"ai.telemetry.metadata.customerNote", "ai.telemetry.metadata.threadId"}

// valueOf is the distinct value the tests send for a key.
func valueOf(key string) string { return "value of " + key }

// attrsFor makes a string attribute of each key, with the value valueOf(key).
func attrsFor(keys ...[]string) []harness.KeyValue {
	var out []harness.KeyValue
	for _, list := range keys {
		for _, k := range list {
			out = append(out, str(k, valueOf(k)))
		}
	}
	return out
}

// Content sent inside nested lists: the top-level key of the list and the value of the member inside it. The text store
// keeps such a list under its top-level key.
const (
	wrapperGCP, wrapperGCPValue = "gcp.vertex", "value of gcp.vertex.agent.llm_request"
	wrapperLK, wrapperLKValue   = "lk", "value of lk.pii.email"
)

// memberValue is the value of the member of the identifier key sent as a list.
const memberValue = "value of the list member"

// kvlist is an OTLP attribute whose value is a list of members.
func kvlist(key string, members ...harness.KeyValue) harness.KeyValue {
	return harness.KeyValue{"key": key, "value": map[string]any{"kvlistValue": map[string]any{"values": members}}}
}

// stringValue is the OTLP value of a string attribute.
func stringValue(s string) any { return map[string]any{"stringValue": s} }

// ledgerSpan is the ledger row of the span of the id, after the chain is checked.
func ledgerSpan(t *testing.T, tenant harness.Tenant, spanID string) harness.EventRow {
	t.Helper()
	rows := harness.Events(t, tenant)
	harness.AssertChain(t, rows, tenant)
	return harness.Find(t, rows, "the ledger row of span "+spanID, func(r harness.EventRow) bool {
		return r.Kind == "span" && r.SpanID != nil && *r.SpanID == spanID
	})
}

// readBackAttrs reads the attributes of the ledger event of the span through the API.
func (f *ingestSuite) readBackAttrs(t *testing.T, cookie string, tenant harness.Tenant, row harness.EventRow) map[string]any {
	t.Helper()
	r := harness.Get(t, f.s, harness.Credential{Cookie: cookie}, fmt.Sprintf("%s/ledger/events/%d", tenant.API(), row.Seq))
	event := harness.OK[struct{ Payload map[string]any }](t, r)
	span, ok := event.Payload["span"].(map[string]any)
	if !ok {
		t.Fatalf("event %d read back has no span payload", row.Seq)
	}
	return attrsOf(t, span)
}

// assertSpanAttrs checks the attributes of the span in the ledger (SQL) and in the read back (API): each key of present
// has its value, none of absent is there, and no payload of the ledger holds any of the secrets.
func (f *ingestSuite) assertSpanAttrs(t *testing.T, cookie string, tenant harness.Tenant, spanID string, present map[string]string, absent, secrets []string) {
	t.Helper()
	row := ledgerSpan(t, tenant, spanID)
	payloads := payloadsText(harness.Events(t, tenant))
	for what, attrs := range map[string]map[string]any{"ledger": attrsOf(t, spanOf(t, row)), "read back": f.readBackAttrs(t, cookie, tenant, row)} {
		for key, value := range present {
			harness.Equal[any](t, what+" attribute "+key, attrs[key], stringValue(value))
		}
		for _, key := range absent {
			if _, ok := attrs[key]; ok {
				t.Errorf("%s: %q is a plain attribute of span %s", what, key, spanID)
			}
		}
	}
	assertAbsent(t, "the ledger payloads", payloads, secrets...)
}

// textValues maps the key of each span_text row of the span location to its value.
func textValues(t *testing.T, tenant harness.Tenant) map[string]string {
	t.Helper()
	out := map[string]string{}
	for _, x := range textRows(t, tenant) {
		if x.Location == "span" {
			out[x.Key] = harness.Deref(t, x.Value, "the text of "+x.Key)
		}
	}
	return out
}

// assertText checks the span text of the tenant: every key of content holds its value when the project stores text, none
// of them is there otherwise (and then there is no text row at all), and none of the keys of never is there.
func assertText(t *testing.T, tenant harness.Tenant, storeText bool, content map[string]string, never []string) {
	t.Helper()
	texts := textValues(t, tenant)
	for key, want := range content {
		got, stored := texts[key]
		if stored != storeText || (storeText && !strings.Contains(got, want)) {
			t.Errorf("text store, key %q: stored %t, value %q; want stored %t, value with %q", key, stored, got, storeText, want)
		}
	}
	for _, key := range never {
		if _, stored := texts[key]; stored {
			t.Errorf("key %q is in the text store", key)
		}
	}
	if !storeText {
		harness.Equal(t, "span_text rows with text off", countRows(t, "span_text", tenant), 0)
	}
}

// valuesOf maps each key to valueOf(key).
func valuesOf(keys []string) map[string]string {
	out := map[string]string{}
	for _, k := range keys {
		out[k] = valueOf(k)
	}
	return out
}

// valuesOfKeys lists valueOf of each key.
func valuesOfKeys(keys []string) []string {
	out := make([]string, len(keys))
	for i, k := range keys {
		out[i] = valueOf(k)
	}
	return out
}

// contentGate sends one span with every content key and the bare generic keys, and one span with content keys inside
// nested lists, to a project without and with stored text. Content never reaches the ledger or the read back; it is in
// the text store only when the project stores text.
func (f *ingestSuite) contentGate(t *testing.T) {
	const flatID, wrapperID = "eeeeeeeeeeeeee01", "eeeeeeeeeeeeee04"
	wrapper := ingSpan(wrapperID, "work",
		kvlist(wrapperGCP, str("agent.llm_request", wrapperGCPValue)),
		kvlist(wrapperLK, kvlist("pii", str("email", wrapperLKValue))))
	body := harness.ExportRequest(harness.ExportOptions{Spans: []harness.OTLPSpan{
		ingSpan(flatID, "work", attrsFor(contentKeys, genericKeys)...), wrapper,
	}})
	for _, storeText := range []bool{false, true} {
		t.Run(fmt.Sprintf("store text %t", storeText), func(t *testing.T) {
			tenant, cookie := f.tenantWithText(t, fmt.Sprintf("gate-%t", storeText), storeText)
			harness.AssertPartialSuccess(t, harness.PostTraces(t, f.s, tenant.Secret, body), harness.WireJSON)

			f.assertSpanAttrs(t, cookie, tenant, flatID, valuesOf(genericKeys), contentKeys, valuesOfKeys(contentKeys))
			f.assertSpanAttrs(t, cookie, tenant, wrapperID, nil, []string{wrapperGCP, wrapperLK}, []string{wrapperGCPValue, wrapperLKValue})
			content := valuesOf(contentKeys)
			content[wrapperGCP], content[wrapperLK] = wrapperGCPValue, wrapperLKValue
			assertText(t, tenant, storeText, content, genericKeys)
			harness.Equal(t, "spans in the projection", spanIDs(f.spans(t, cookie, tenant)), []string{flatID, wrapperID})
		})
	}
}

// userMetadata sends the identifier keys of ai.telemetry.metadata. (AC-4, AC-5) and two other keys under it (customerNote, threadId), and the
// identifier key as a list with a member, to a project without and with stored text.
func (f *ingestSuite) userMetadata(t *testing.T) {
	const scalarID, listID = "eeeeeeeeeeeeee02", "eeeeeeeeeeeeee03"
	body := harness.ExportRequest(harness.ExportOptions{Spans: []harness.OTLPSpan{
		ingSpan(scalarID, "work", attrsFor(userMetadataKeys, otherMetadataKeys)...),
		ingSpan(listID, "work", kvlist(userMetadataKeys[0], str("note", memberValue))),
	}})
	for _, storeText := range []bool{false, true} {
		t.Run(fmt.Sprintf("store text %t", storeText), func(t *testing.T) {
			tenant, cookie := f.tenantWithText(t, fmt.Sprintf("gate-metadata-%t", storeText), storeText)
			harness.AssertPartialSuccess(t, harness.PostTraces(t, f.s, tenant.Secret, body), harness.WireJSON)

			f.assertSpanAttrs(t, cookie, tenant, scalarID, valuesOf(userMetadataKeys), otherMetadataKeys, valuesOfKeys(otherMetadataKeys))
			f.assertSpanAttrs(t, cookie, tenant, listID, nil, []string{userMetadataKeys[0]}, []string{memberValue})
			content := valuesOf(otherMetadataKeys)
			content[userMetadataKeys[0]] = memberValue
			assertText(t, tenant, storeText, content, userMetadataKeys[1:])
			harness.Equal(t, "spans in the projection", spanIDs(f.spans(t, cookie, tenant)), []string{scalarID, listID})
		})
	}
}

// Traceloop association properties are a gated namespace; only the two identifier keys are exempt, spelled exactly.
const (
	traceloopUserKey    = "traceloop.association.properties.user_id"
	traceloopSessionKey = "traceloop.association.properties.session_id"
	traceloopNoteKey    = "traceloop.association.properties.note"
)

// gateSearchRow is a row of the end-user search answer.
type gateSearchRow struct{ Traces, Spans int }

// searchUser runs the end-user search of the project for the user.
func (f *ingestSuite) searchUser(t *testing.T, cookie string, tenant harness.Tenant, user string) []gateSearchRow {
	t.Helper()
	r := harness.API(t, f.s, harness.Credential{Cookie: cookie}, http.MethodPost,
		harness.ProjectsPath+"/"+tenant.ProjectID+"/end-users/search", map[string]any{"userId": user})
	return harness.OK[struct{ Rows []gateSearchRow }](t, r).Rows
}

// identifierException sends the Traceloop user_id and session_id with a sibling free-text property. The identifiers stay
// in the ledger and are mapped (span end user, conversation, end-user search); the sibling is content.
func (f *ingestSuite) identifierException(t *testing.T) {
	const spanID, user, session = "eeeeeeeeeeeeee05", "traceloop-user-1", "traceloop-session-1"
	body := harness.ExportRequest(harness.ExportOptions{Spans: []harness.OTLPSpan{ingSpan(spanID, "work", str("openinference.span.kind", "AGENT"),
		str(traceloopUserKey, user), str(traceloopSessionKey, session), str(traceloopNoteKey, valueOf(traceloopNoteKey)))}})
	for _, storeText := range []bool{false, true} {
		t.Run(fmt.Sprintf("store text %t", storeText), func(t *testing.T) {
			tenant, cookie := f.tenantWithText(t, fmt.Sprintf("gate-traceloop-%t", storeText), storeText)
			harness.AssertPartialSuccess(t, harness.PostTraces(t, f.s, tenant.Secret, body), harness.WireJSON)

			f.assertSpanAttrs(t, cookie, tenant, spanID, map[string]string{traceloopUserKey: user, traceloopSessionKey: session},
				[]string{traceloopNoteKey}, []string{valueOf(traceloopNoteKey)})
			assertText(t, tenant, storeText, map[string]string{traceloopNoteKey: valueOf(traceloopNoteKey)}, []string{traceloopUserKey, traceloopSessionKey})
			type mapped struct {
				EndUser *string `db:"end_user_ref"`
				Key     *string `db:"conversation_key"`
			}
			harness.Equal(t, "span end user and conversation", harness.Rows[mapped](t,
				`select end_user_ref, conversation_key from span where environment_id = $1`, tenant.EnvironmentID),
				[]mapped{{EndUser: new(user), Key: new(session)}})
			harness.Equal(t, "end-user search rows", f.searchUser(t, cookie, tenant, user), []gateSearchRow{{Traces: 1, Spans: 1}})
		})
	}
}

// caseVariants sends case variants of the identifier keys and the nested form of ai.telemetry.metadata.userId. The
// exception is for the exact key at the top level only: all of these stay gated like the rest of their namespace.
func (f *ingestSuite) caseVariants(t *testing.T) {
	const flatID, nestedID = "eeeeeeeeeeeeee06", "eeeeeeeeeeeeee07"
	variants := []string{"traceloop.association.properties.USER_ID", "ai.telemetry.metadata.USERID"}
	const nestedTop, nestedValue = "ai", "value of the nested user id"
	nested := kvlist(nestedTop, kvlist("telemetry", kvlist("metadata", str("userId", nestedValue))))
	body := harness.ExportRequest(harness.ExportOptions{Spans: []harness.OTLPSpan{
		ingSpan(flatID, "work", attrsFor(variants)...), ingSpan(nestedID, "work", nested),
	}})
	for _, storeText := range []bool{false, true} {
		t.Run(fmt.Sprintf("store text %t", storeText), func(t *testing.T) {
			tenant, cookie := f.tenantWithText(t, fmt.Sprintf("gate-variants-%t", storeText), storeText)
			harness.AssertPartialSuccess(t, harness.PostTraces(t, f.s, tenant.Secret, body), harness.WireJSON)

			f.assertSpanAttrs(t, cookie, tenant, flatID, nil, variants, valuesOfKeys(variants))
			f.assertSpanAttrs(t, cookie, tenant, nestedID, nil, []string{nestedTop}, []string{nestedValue})
			content := valuesOf(variants)
			content[nestedTop] = nestedValue
			assertText(t, tenant, storeText, content, nil)
			harness.Equal(t, "spans with an end user", harness.One[int](t,
				`select count(*)::int from span where environment_id = $1 and end_user_ref is not null`, tenant.EnvironmentID), 0)
		})
	}
}

// identifierKeys are the two exact identifier keys of the exception.
var identifierKeys = []string{"ai.telemetry.metadata.userId", "ai.telemetry.metadata.ctxflow_end_user_id", "ai.telemetry.metadata.langfuse_user_id", traceloopUserKey}

// metadataRejection is the rejection of an ai.telemetry.metadata.<name> attribute in a resource.
func metadataRejection(name string) *regexp.Regexp {
	return regexp.MustCompile(`^attribute ai\.telemetry\.metadata\.` + regexp.QuoteMeta(name) + ` carries content and is not accepted$`)
}

// resourceIdentifiers sends each identifier key in a resource. The exception is for the span's own attributes only, so
// the resource is rejected with the rejection of the namespace of the key (400 invalid argument, naming the attribute), and nothing
// is written.
func (f *ingestSuite) resourceIdentifiers(t *testing.T) {
	// The rejection is the one of the namespace of the key: ai.telemetry.metadata.* is dropped (content), and
	// traceloop.association.properties.* is a filtered namespace (a JSON object of allowed keys).
	patterns := map[string]*regexp.Regexp{
		"ai.telemetry.metadata.userId":              metadataRejection("userId"),
		"ai.telemetry.metadata.ctxflow_end_user_id": metadataRejection("ctxflow_end_user_id"),
		"ai.telemetry.metadata.langfuse_user_id":    metadataRejection("langfuse_user_id"),
		traceloopUserKey:                            regexp.MustCompile(`^attribute ` + regexp.QuoteMeta(traceloopUserKey) + ` must be a JSON object of allowed keys$`),
	}
	for _, key := range identifierKeys {
		pattern := patterns[key]
		t.Run(key, func(t *testing.T) {
			tenant, _ := f.tenantWithText(t, "gate-resource-"+strings.ReplaceAll(key, ".", "-"), true)
			before := harness.SnapshotTenant(t, tenant.TenantID)
			body := harness.ExportRequest(harness.ExportOptions{
				Resource: []harness.KeyValue{str(key, valueOf(key))},
				Spans:    []harness.OTLPSpan{ingSpan("eeeeeeeeeeeeee08", "work")},
			})
			r := harness.PostTraces(t, f.s, tenant.Secret, body)
			harness.Equal(t, "status", r.Status, http.StatusBadRequest)
			status := harness.DecodeRPCStatus(t, r, harness.WireJSON)
			if !pattern.MatchString(status.Message) {
				t.Errorf("message %q does not match %s", status.Message, pattern)
			}
			harness.Equal(t, "ledger rows", len(harness.Events(t, tenant)), 0)
			harness.AssertUnchanged(t, tenant.TenantID, before)
		})
	}
}

// eventIdentifiers sends each identifier key as an attribute of a span event. The exception is for the span's own
// attributes only: the key does not reach the ledger; with store text it is in the text store (event location), without
// it nothing is stored.
func (f *ingestSuite) eventIdentifiers(t *testing.T) {
	const spanID = "eeeeeeeeeeeeee09"
	event := map[string]any{"timeUnixNano": "1700000000500000000", "name": "note", "attributes": attrsFor(identifierKeys)}
	body := harness.ExportRequest(harness.ExportOptions{Spans: []harness.OTLPSpan{
		harness.WireSpan(harness.WireSpanOptions{SpanID: spanID, Name: "work", Events: []any{event}}),
	}})
	for _, storeText := range []bool{false, true} {
		t.Run(fmt.Sprintf("store text %t", storeText), func(t *testing.T) {
			tenant, cookie := f.tenantWithText(t, fmt.Sprintf("gate-event-%t", storeText), storeText)
			harness.AssertPartialSuccess(t, harness.PostTraces(t, f.s, tenant.Secret, body), harness.WireJSON)

			assertAbsent(t, "the ledger payloads", payloadsText(harness.Events(t, tenant)), valuesOfKeys(identifierKeys)...)
			f.assertSpanAttrs(t, cookie, tenant, spanID, nil, identifierKeys, nil)
			assertEventText(t, tenant, storeText, identifierKeys)
			harness.Equal(t, "spans with an end user", harness.One[int](t,
				`select count(*)::int from span where environment_id = $1 and end_user_ref is not null`, tenant.EnvironmentID), 0)
		})
	}
}

// assertEventText checks the text store of the span events: each key holds valueOf(key) when the project stores text, and
// is not there otherwise.
func assertEventText(t *testing.T, tenant harness.Tenant, storeText bool, keys []string) {
	t.Helper()
	stored := map[string]string{}
	for _, x := range textRows(t, tenant) {
		if x.Location == "event" {
			stored[x.Key] = harness.Deref(t, x.Value, "the text of "+x.Key)
		}
	}
	for _, key := range keys {
		got, ok := stored[key]
		if ok != storeText || (storeText && !strings.Contains(got, valueOf(key))) {
			t.Errorf("event text, key %q: stored %t, value %q; want stored %t", key, ok, got, storeText)
		}
	}
}
