//go:build integration

package semconv

import (
	"testing"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

// langChainToolCallsRead is R-a: the RR-01 strictness applies only to the envelope-less documented forms. Inside a
// framework dump (group B) the reading stays as it was: a LangChain LLMResult whose generation message has tool_calls of
// type "tool_call" gives the text of the message, while the bare constructor object of the same message, under a
// generic key such as mlflow.spanOutputs, is shown as stored.
func (f *dialectSuite) langChainToolCallsRead(t *testing.T) {
	const message = `{"lc":1,"type":"constructor","id":["langchain","schema","messages","AIMessage"],` +
		`"kwargs":{"content":"` + replied + `","tool_calls":[{"name":"get_weather","args":{"city":"Paris"},"id":"call_1","type":"tool_call"}],"type":"ai"}}`
	t.Run("LLMResult dump: the text of the message", func(t *testing.T) {
		f.assertStoredAnswer(t, `{"generations":[[{"text":"`+replied+`","generation_info":{},"type":"ChatGeneration","message":`+message+`}]],"llm_output":{},"run":null,"type":"LLMResult"}`, replied)
	})
	t.Run("bare constructor object: shown as stored", func(t *testing.T) {
		f.assertStoredAnswer(t, message, message)
	})
}

// textTurn is one agent turn of an end user with the given extra attributes and span events, in a conversation of its own.
func (f *dialectSuite) textTurn(t *testing.T, attrs []harness.KeyValue, events []any) (harness.Tenant, harness.Credential, string) {
	t.Helper()
	tenant, cookie := harness.SeedOwnedTenant(t, "one-reader")
	const session = "one-reader-session"
	at := "10:00:00"
	base := []harness.KeyValue{
		harness.Attribute("openinference.span.kind", "AGENT"), harness.Attribute("session.id", session), harness.Attribute("user.id", "reader"),
	}
	harness.IngestOK(t, f.s, tenant.Secret, harness.ExportRequest(harness.ExportOptions{Spans: []harness.OTLPSpan{harness.WireSpan(harness.WireSpanOptions{
		TraceID: harness.TraceOf(1), SpanID: harness.SpanOf(1), Name: "agent", Start: harness.Nano(at, 0), End: harness.Nano(at, 500),
		Attributes: append(base, attrs...), Events: events,
	})}}))
	return tenant, harness.Credential{Cookie: cookie}, session
}

// chatQuestion is the question of the only turn of the conversation as the chat list shows it.
func (f *dialectSuite) chatQuestion(t *testing.T, tenant harness.Tenant, cred harness.Credential, session string) fxValue {
	t.Helper()
	ref := harness.ConversationRefOf(t, f.s, cred, tenant, session, 1)
	page := harness.OK[struct {
		Turns []struct{ Question fxValue }
	}](t, harness.Get(t, f.s, cred, tenant.API()+"/chat?conversationRef="+ref))
	return harness.Only(t, page.Turns, "chat turn").Question
}

// detailText is the text of the only turn of the trace as the turn view (Detail) shows it.
func (f *dialectSuite) detailText(t *testing.T, tenant harness.Tenant, cred harness.Credential) fxText {
	t.Helper()
	turns := harness.TraceTurns[fxTurn](t, f.s, cred, tenant, harness.TraceOf(1))
	return harness.OK[fxText](t, harness.Get(t, f.s, cred, tenant.API()+"/turns/"+harness.Only(t, turns, "turn").Ref+"/text"))
}

// scoredQuestions are the questions of GET .../chat/scores (the questions list of the answers of a conversation, or of one
// turn), for the query given.
func (f *dialectSuite) scoredQuestions(t *testing.T, tenant harness.Tenant, cred harness.Credential, query string) []string {
	t.Helper()
	page := harness.OK[struct{ Items []struct{ Question string } }](t, harness.Get(t, f.s, cred, tenant.API()+"/chat/scores?"+query))
	return harness.Pluck(page.Items, func(i struct{ Question string }) string { return i.Question })
}

// sameQuestionInChatAndDetail is R-b (AC-2): a turn whose question is held only as indexed messages, and one whose
// question is held only as an event text, show the same question in Detail, in the chat and in the questions list of the
// conversation and of the turn (chat/scores).
func (f *dialectSuite) sameQuestionInChatAndDetail(t *testing.T) {
	for _, tc := range []struct {
		name   string
		attrs  []harness.KeyValue
		events []any
	}{
		{
			"indexed messages gen_ai.prompt.0.content",
			[]harness.KeyValue{
				harness.Attribute("gen_ai.prompt.0.role", "user"), harness.Attribute("gen_ai.prompt.0.content", asked),
				harness.Attribute("output.value", replied),
			},
			nil,
		},
		{
			"event text gen_ai.user.message",
			[]harness.KeyValue{harness.Attribute("output.value", replied)},
			[]any{map[string]any{
				"name": "gen_ai.user.message", "timeUnixNano": harness.Nano("10:00:00", 1),
				"attributes": []harness.KeyValue{harness.Attribute("content", asked)},
			}},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tenant, cred, session := f.textTurn(t, tc.attrs, tc.events)
			harness.Equal(t, "question in Detail", textOf(f.detailText(t, tenant, cred).Prompt), asked)
			harness.Equal(t, "question in the chat", textOf(f.chatQuestion(t, tenant, cred, session)), asked)
			conv := harness.ConversationRefOf(t, f.s, cred, tenant, session, 1)
			harness.Equal(t, "question in the questions list of the conversation", f.scoredQuestions(t, tenant, cred, "conversationRef="+conv), []string{asked})
			turns := harness.TraceTurns[fxTurn](t, f.s, cred, tenant, harness.TraceOf(1))
			harness.Equal(t, "question in the questions list of the turn",
				f.scoredQuestions(t, tenant, cred, "turnRef="+harness.Only(t, turns, "turn").Ref), []string{asked})
		})
	}
}

// bareTextBlocksStayUnchanged is R-c: an untyped [{"text": ...}] list in a generic attribute (output.value) is shown as
// stored, in Detail and in the chat. Strands under its own event keys is read: cases F11 and F12.
func (f *dialectSuite) bareTextBlocksStayUnchanged(t *testing.T) {
	const stored = `[{"text":"x"}]`
	tenant, cred, session := f.textTurn(t, []harness.KeyValue{harness.Attribute("input.value", asked), harness.Attribute("output.value", stored)}, nil)
	harness.Equal(t, "answer in Detail", textOf(f.detailText(t, tenant, cred).Answer), stored)
	ref := harness.ConversationRefOf(t, f.s, cred, tenant, session, 1)
	page := harness.OK[struct {
		Turns []struct{ Answer fxValue }
	}](t, harness.Get(t, f.s, cred, tenant.API()+"/chat?conversationRef="+ref))
	harness.Equal(t, "answer in the chat", textOf(harness.Only(t, page.Turns, "chat turn").Answer), stored)
}

// vercelObjectUnderGenericKeyStaysUnchanged is R-d: the Vercel {prompt} object is read only under ai.prompt, so under
// input.value it is shown as stored.
func (f *dialectSuite) vercelObjectUnderGenericKeyStaysUnchanged(t *testing.T) {
	const stored = `{"prompt":"x"}`
	tenant, cred, _ := f.textTurn(t, []harness.KeyValue{harness.Attribute("input.value", stored), harness.Attribute("output.value", replied)}, nil)
	harness.Equal(t, "question in Detail", textOf(f.detailText(t, tenant, cred).Prompt), stored)
}
