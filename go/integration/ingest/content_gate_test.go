//go:build integration

package ingest

import (
	"fmt"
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
var userMetadataKeys = []string{"ai.telemetry.metadata.userId", "ai.telemetry.metadata.sessionId", "ai.telemetry.metadata.threadId"}

// otherMetadataKey is under ai.telemetry.metadata. and is not an identifier: it stays content.
const otherMetadataKey = "ai.telemetry.metadata.customerNote"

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

// ledgerSpanAttrs reads the attributes of the only span of the ledger of the tenant, after the chain is checked.
func ledgerSpanAttrs(t *testing.T, tenant harness.Tenant) map[string]any {
	t.Helper()
	rows := harness.Events(t, tenant)
	requireKinds(t, rows, "resource", "scope", "span")
	harness.AssertChain(t, rows, tenant)
	return attrsOf(t, spanOf(t, rows[2]))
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

// assertContentOffLedger checks that no content key or value is in the ledger span and the bare generic keys are.
func assertContentOffLedger(t *testing.T, tenant harness.Tenant) {
	t.Helper()
	attrs := ledgerSpanAttrs(t, tenant)
	payloads := payloadsText(harness.Events(t, tenant))
	for _, key := range contentKeys {
		if _, ok := attrs[key]; ok {
			t.Errorf("content key %q is a plain attribute of the ledger span", key)
		}
		assertAbsent(t, "the ledger payloads", payloads, valueOf(key))
	}
	for _, key := range genericKeys {
		harness.Equal[any](t, "ledger attribute "+key, attrs[key], any(map[string]any{"stringValue": valueOf(key)}))
	}
}

// assertContentText checks the span text of the tenant: every content key with its value when the project stores
// text, none of them otherwise, and never a bare generic key.
func assertContentText(t *testing.T, tenant harness.Tenant, storeText bool) {
	t.Helper()
	texts := textValues(t, tenant)
	for _, key := range contentKeys {
		got, stored := texts[key]
		if stored != storeText || (storeText && got != valueOf(key)) {
			t.Errorf("text store, key %q: stored %t, value %q; want stored %t, value %q", key, stored, got, storeText, valueOf(key))
		}
	}
	for _, key := range genericKeys {
		if _, stored := texts[key]; stored {
			t.Errorf("bare generic key %q is in the text store", key)
		}
	}
	if !storeText {
		harness.Equal(t, "span_text rows with text off", countRows(t, "span_text", tenant), 0)
	}
}

// contentGate sends one span with every content key and the bare generic keys to a project without and with stored
// text. Content never reaches the ledger; it is in the text store only when the project stores text.
func (f *ingestSuite) contentGate(t *testing.T) {
	const spanID = "eeeeeeeeeeeeee01"
	body := ingRequest(spanID, attrsFor(contentKeys, genericKeys)...)
	for _, storeText := range []bool{false, true} {
		t.Run(fmt.Sprintf("store text %t", storeText), func(t *testing.T) {
			tenant, _ := f.tenantWithText(t, fmt.Sprintf("gate-%t", storeText), storeText)
			harness.AssertPartialSuccess(t, harness.PostTraces(t, f.s, tenant.Secret, body), harness.WireJSON)
			assertContentOffLedger(t, tenant)
			assertContentText(t, tenant, storeText)
			harness.Equal(t, "spans in the projection", harness.Rows[string](t,
				`select span_id from span where environment_id = $1`, tenant.EnvironmentID), []string{spanID})
		})
	}
}

// userMetadata sends the three identifier keys of ai.telemetry.metadata. and one other key under it.
func (f *ingestSuite) userMetadata(t *testing.T) {
	tenant, _ := f.tenantWithText(t, "gate-metadata", true)
	body := ingRequest("eeeeeeeeeeeeee02", attrsFor(userMetadataKeys, []string{otherMetadataKey})...)
	harness.AssertPartialSuccess(t, harness.PostTraces(t, f.s, tenant.Secret, body), harness.WireJSON)

	attrs := ledgerSpanAttrs(t, tenant)
	for _, key := range userMetadataKeys {
		harness.Equal[any](t, "ledger attribute "+key, attrs[key], any(map[string]any{"stringValue": valueOf(key)}))
	}
	if _, ok := attrs[otherMetadataKey]; ok {
		t.Errorf("content key %q is a plain attribute of the ledger span", otherMetadataKey)
	}
	assertAbsent(t, "the ledger payloads", payloadsText(harness.Events(t, tenant)), valueOf(otherMetadataKey))
	texts := textValues(t, tenant)
	harness.Equal(t, "text of "+otherMetadataKey, texts[otherMetadataKey], valueOf(otherMetadataKey))
	for _, key := range userMetadataKeys {
		if _, stored := texts[key]; stored {
			t.Errorf("identifier key %q is in the text store", key)
		}
	}
}
