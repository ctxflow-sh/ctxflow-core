//go:build integration

package semconv

import (
	"strings"
	"testing"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

// langChainToolCallsRead is R-a retargeted by decision 2: a LangChain dump is not read under a generic key such as
// mlflow.spanOutputs, neither as an LLMResult nor as a bare constructor object: both show as stored.
func (f *dialectSuite) langChainToolCallsRead(t *testing.T) {
	const message = `{"lc":1,"type":"constructor","id":["langchain","schema","messages","AIMessage"],` +
		`"kwargs":{"content":"` + replied + `","tool_calls":[{"name":"get_weather","args":{"city":"Paris"},"id":"call_1","type":"tool_call"}],"type":"ai"}}`
	t.Run("LLMResult dump: shown as stored (decision 2)", func(t *testing.T) {
		stored := `{"generations":[[{"text":"` + replied + `","generation_info":{},"type":"ChatGeneration","message":` + message + `}]],"llm_output":{},"run":null,"type":"LLMResult"}`
		f.assertStoredAnswer(t, stored, stored)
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

// assertSameQuestion checks that the only turn of the trace, in the conversation of the session, shows the question want
// in Detail and in the chat, and its start in the questions list of the conversation and of the turn (chat/scores).
func (f *dialectSuite) assertSameQuestion(t *testing.T, tenant harness.Tenant, cred harness.Credential, traceID, session, want string) {
	t.Helper()
	turn := harness.Only(t, harness.TraceTurns[fxTurn](t, f.s, cred, tenant, traceID), "turn")
	detail := harness.OK[fxText](t, harness.Get(t, f.s, cred, tenant.API()+"/turns/"+turn.Ref+"/text"))
	harness.Equal(t, "question in Detail", textOf(detail.Prompt), want)
	conv := harness.ConversationRefOf(t, f.s, cred, tenant, session, 1)
	harness.Equal(t, "question in the chat", textOf(f.chatQuestion(t, tenant, cred, session)), want)
	// the questions list shows "the start of its question" (the contract of chat/scores): the same text as far as it goes
	for what, query := range map[string]string{"conversation": "conversationRef=" + conv, "turn": "turnRef=" + turn.Ref} {
		got := harness.Only(t, f.scoredQuestions(t, tenant, cred, query), "question of the "+what)
		start := strings.TrimSuffix(got, "\u2026")
		if start == "" || !strings.HasPrefix(want, start) {
			t.Errorf("the questions list of the %s does not show the start of the question:\n got  %q\n want a start of %q", what, got, want)
		}
		if len(want) <= len(start) {
			harness.Equal(t, "question of the "+what+" in the questions list", got, want)
		}
	}
}

// scoredQuestions are the questions of GET .../chat/scores (the questions list of the answers of a conversation, or of one
// turn), for the query given.
func (f *dialectSuite) scoredQuestions(t *testing.T, tenant harness.Tenant, cred harness.Credential, query string) []string {
	t.Helper()
	page := harness.OK[struct{ Items []struct{ Question string } }](t, harness.Get(t, f.s, cred, tenant.API()+"/chat/scores?"+query))
	return harness.Pluck(page.Items, func(i struct{ Question string }) string { return i.Question })
}

// sameQuestionInDetailChatAndQuestionsList is R-b (AC-2): a turn whose question is held only as indexed messages, and one whose
// question is held only as an event text, show the same question in Detail, in the chat and in the questions list of the
// conversation and of the turn (chat/scores).
func (f *dialectSuite) sameQuestionInDetailChatAndQuestionsList(t *testing.T) {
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
			f.assertSameQuestion(t, tenant, cred, harness.TraceOf(1), session, asked)
		})
	}
}

// longQuestion is a question of more than 400 runes.
var longQuestion = strings.TrimSpace(strings.Repeat("Please answer carefully. ", 20))

// longQuestionsShowTheSameText is AC-2 for long questions, in the questions list as in Detail (and the chat): a normal
// question that starts with a quote and is not a JSON string shows in full, and in a Pydantic AI run the question comes
// from the model calls, not from the message list of the agent span (QA-01).
func (f *dialectSuite) longQuestionsShowTheSameText(t *testing.T) {
	t.Run("a question that starts with a quote and is no JSON string", func(t *testing.T) {
		question := `"Why" is my bill so high? ` + longQuestion
		tenant, cred, session := f.textTurn(t, []harness.KeyValue{harness.Attribute("input.value", question), harness.Attribute("output.value", replied)}, nil)
		f.assertSameQuestion(t, tenant, cred, harness.TraceOf(1), session, question)
	})
	t.Run("Pydantic AI all_messages: a question of 400 runes or more of the model calls", func(t *testing.T) {
		question := asked + " " + longQuestion
		const system = `{"role":"system","parts":[{"type":"text","content":"Be brief."}]},`
		const user = `{"role":"user","parts":[{"type":"text","content":"` + asked + `"}]}`
		const first = "[" + system + user + "]"
		const second = "[" + system + user + "," +
			`{"role":"assistant","parts":[{"type":"tool_call","id":"call_fake_1","name":"get_capital","arguments":"{\"country\": \"Paris\"}"}],"finish_reason":"tool_call"},` +
			`{"role":"user","parts":[{"type":"tool_call_response","id":"call_fake_1","name":"get_capital","result":"Paris"}]}]`
		long := func(messages string) attrEdit {
			return attrEdit{"gen_ai.input.messages", messages, strings.Replace(messages, `"content":"`+asked+`"`, `"content":"`+question+`"`, 1)}
		}
		// pydantic_ai.all_messages of the agent span keeps the short question, so it cannot be where the long one comes from
		run, _ := f.editedRun(t, "pydantic-ai__pydantic-ai-default__agent-tool", long(first), long(second))
		f.assertSameQuestion(t, run.tenant, run.cred(), run.traceID, "01a2a2ca-3bcd-75e2-bf86-fb51717cc795", question)
	})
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
