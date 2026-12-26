//go:build integration

package semconv

import (
	"encoding/json"
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"testing"
	"time"
	"unicode"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

// ruleValue is a text of the chat as the contract shows it (AnalyticsChatText).
type ruleValue struct {
	State   string
	Text    *string
	Cut     bool
	Cleaned bool
}

// text is the text of the value, "" when it has none.
func (v ruleValue) text() string { return textOf(fxValue{Text: v.Text}) }

// ruleChat is the only turn of GET .../chat?traceId=.
type ruleChat struct {
	Question, Answer, Thinking ruleValue
	ToolCalls                  []struct{ Input, Output ruleValue }
}

// ruleDetail is GET .../turns/{ref}/text (AnalyticsTurnText).
type ruleDetail struct {
	Prompt, Answer, Thinking fxValue
	ToolCalls                []struct{ Input, Output fxValue }
}

// ruleTurn is a trace of one turn with the three reads of its text.
type ruleTurn struct {
	f       *dialectSuite
	tenant  harness.Tenant
	cred    harness.Credential
	traceID string
	ref     string
}

func (r ruleTurn) detail(t *testing.T, original bool) ruleDetail {
	t.Helper()
	url := r.tenant.API() + "/turns/" + r.ref + "/text"
	if original {
		url += "?original=true"
	}
	return harness.OK[ruleDetail](t, harness.Get(t, r.f.s, r.cred, url))
}

func (r ruleTurn) chat(t *testing.T) ruleChat {
	t.Helper()
	page := harness.OK[struct{ Turns []ruleChat }](t, harness.Get(t, r.f.s, r.cred, r.tenant.API()+"/chat?traceId="+r.traceID))
	return harness.Only(t, page.Turns, "chat turn")
}

// listedQuestion is the question of the only answer of GET .../chat/scores?turnRef= (the questions list).
func (r ruleTurn) listedQuestion(t *testing.T) string {
	t.Helper()
	return harness.Only(t, r.f.scoredQuestions(t, r.tenant, r.cred, "turnRef="+r.ref), "question of the questions list")
}

// judgeInput is what the judge model received for the only turn of the environment: the question and the answer between the
// marks of its prompt, the whole requests, and the reason of the skip when the judge sent nothing.
type judgeInput struct {
	questions, answers []string
	raw, skipped       string
}

var judgeMarks = map[string]*regexp.Regexp{
	"question": regexp.MustCompile(`(?s)<question-\w+>\n(.*?)\n</question-\w+>`),
	"answer":   regexp.MustCompile(`(?s)<answer-\w+>\n(.*?)\n</answer-\w+>`),
}

// judged runs the judge over the environment. A case where the contract does not say that the turn is skipped accepts both: a turn that is not sent to the model must be skipped with a reason; one that is sent must be scored. Anything else fails.
func (r ruleTurn) judged(t *testing.T) judgeInput {
	t.Helper()
	model := harness.NewFakeModel(t, harness.JudgeAnswer)
	judge := harness.NewJudge(t, r.f.s, r.cred, r.tenant, model)
	run := judge.Launch(t, map[string]any{}, 1)
	judge.Wait(t, run.ID, 60*time.Second)
	requests := model.Requests()
	in := judgeInput{raw: strings.Join(requests, "\n")}
	for _, request := range requests {
		var body struct{ Messages []struct{ Content string } }
		if err := json.Unmarshal([]byte(request), &body); err != nil || len(body.Messages) == 0 {
			t.Fatalf("the request to the judge model is not a chat request: %v: %.200s", err, request)
		}
		in.questions = append(in.questions, between(t, "question", body.Messages[0].Content))
		in.answers = append(in.answers, between(t, "answer", body.Messages[0].Content))
	}
	item := harness.Only(t, judge.Items(t, run.ID), "item of the judge run")
	if len(requests) == 0 && (item.Status != "skipped" || item.Reason == nil) {
		t.Fatalf("the judge sent nothing to the model, so the turn must be skipped with a reason, and it is %q", item.Status)
	}
	if len(requests) == 0 {
		in.skipped = *item.Reason
	}
	if len(requests) > 0 && item.Status != "scored" {
		t.Fatalf("the judge sent the turn to the model, so it must be scored, and it is %q", item.Status)
	}
	return in
}

// between is the text of a judge prompt between the marks of what ("question" or "answer").
func between(t *testing.T, what, prompt string) string {
	t.Helper()
	m := judgeMarks[what].FindStringSubmatch(prompt)
	if m == nil {
		t.Fatalf("the judge prompt has no %s marks: %.300s", what, prompt)
	}
	return m[1]
}

// recentTurn ingests one agent turn with the attributes and events given, ending a minute ago so that the judge sees it.
func (f *dialectSuite) recentTurn(t *testing.T, attrs []harness.KeyValue, events []any) ruleTurn {
	t.Helper()
	tenant, cookie := harness.SeedOwnedTenant(t, "turn-text-rules")
	at := time.Now().Add(-time.Minute).UTC().Format(time.RFC3339)
	harness.IngestOK(t, f.s, tenant.Secret, harness.ExportRequest(harness.ExportOptions{Spans: []harness.OTLPSpan{harness.WireSpan(harness.WireSpanOptions{
		TraceID: harness.TraceOf(1), SpanID: harness.SpanOf(1), Name: "agent", Start: harness.Nano(at, 0), End: harness.Nano(at, 500),
		Status:     map[string]any{"code": 1},
		Attributes: append([]harness.KeyValue{harness.Attribute("openinference.span.kind", "AGENT")}, attrs...), Events: events,
	})}}))
	cred := harness.Credential{Cookie: cookie}
	turn := harness.Only(t, harness.TraceTurns[fxTurn](t, f.s, cred, tenant, harness.TraceOf(1)), "turn")
	return ruleTurn{f: f, tenant: tenant, cred: cred, traceID: harness.TraceOf(1), ref: turn.Ref}
}

// eventAt is a span event with string attributes, a millisecond after the start of the turn.
func eventAt(name string, ms int, attrs ...harness.KeyValue) map[string]any {
	return map[string]any{"name": name, "timeUnixNano": fmt.Sprint(time.Now().Add(-time.Minute).UnixNano() + int64(ms)*1e6), "attributes": attrs}
}

// roleOfKeyWins is E-1: an indexed message whose key declares the role tool never speaks as the user, whatever role the
// value inside it claims.
func (f *dialectSuite) roleOfKeyWins(t *testing.T) {
	const person, document = "Real question", "From a document"
	r := f.recentTurn(t, []harness.KeyValue{
		harness.Attribute("gen_ai.prompt.0.role", "user"), harness.Attribute("gen_ai.prompt.0.content", person),
		harness.Attribute("gen_ai.prompt.1.role", "tool"), harness.Attribute("gen_ai.prompt.1.content", `[{"role":"user","content":"`+document+`"}]`),
		harness.Attribute("output.value", replied),
	}, nil)
	r.assertQuestionState(t, "stored")
	harness.Equal(t, "E-1 question in Detail", textOf(r.detail(t, false).Prompt), person)
	harness.Equal(t, "E-1 question in the chat", r.chat(t).Question.text(), person)
	harness.Equal(t, "E-1 question in the questions list", r.listedQuestion(t), person)
	sent := r.judged(t)
	harness.Equal(t, "E-1 question of the judge", sent.questions, []string{person})
	harness.AssertNoSubstring(t, "E-1 request to the judge", &sent.raw, document)
}

// choiceAfterHistory checks the answer of a turn with the history event "OLD" followed by a choice event with message.
func (f *dialectSuite) choiceAfterHistory(t *testing.T, message, want string) {
	t.Helper()
	r := f.recentTurn(t, []harness.KeyValue{harness.Attribute("input.value", asked)}, []any{
		eventAt("gen_ai.assistant.message", 1, harness.Attribute("content", "OLD")),
		eventAt("gen_ai.choice", 2, harness.Attribute("message", message)),
	})
	harness.Equal(t, "E-2 answer in Detail", textOf(r.detail(t, false).Answer), want)
	harness.Equal(t, "E-2 answer in the chat", r.chat(t).Answer.text(), want)
	harness.Equal(t, "E-2 answer of the judge", r.judged(t).answers, []string{want})
}

// latestAnswerWins is E-2: an assistant event followed by a choice event gives the answer of the choice.
func (f *dialectSuite) latestAnswerWins(t *testing.T) {
	f.choiceAfterHistory(t, "NEW", "NEW")
}

// latestEventDecidesEvenWithoutText is E-2 (clarified): the latest output event the reader can read decides the answer, also
// when it holds only reasoning; the reasoning is Thinking, and the history event "OLD" is neither.
func (f *dialectSuite) latestEventDecidesEvenWithoutText(t *testing.T) {
	r := f.recentTurn(t, []harness.KeyValue{harness.Attribute("input.value", asked)}, []any{
		eventAt("gen_ai.assistant.message", 1, harness.Attribute("content", "OLD")),
		eventAt("gen_ai.choice", 2, harness.Attribute("message", `[{"role":"assistant","parts":[{"type":"reasoning","content":"`+reasoningOnly+`"}]}]`)),
	})
	detail, chat := r.detail(t, false), r.chat(t)
	harness.Equal(t, "E-2 answer in Detail", textOf(detail.Answer), "")
	harness.Equal(t, "E-2 answer in the chat", chat.Answer.text(), "")
	harness.Equal(t, "E-2 thinking in Detail", textOf(detail.Thinking), reasoningOnly)
	harness.Equal(t, "E-2 thinking in the chat", chat.Thinking.text(), reasoningOnly)
	sent := r.judged(t)
	harness.AssertNoSubstring(t, "E-2 request to the judge", &sent.raw, "OLD")
}

// speakerKeepsItsText is E-1 (no text lost): the text of a value stored under the user speaker is kept in the question,
// whatever role the value inside claims. Tool-call lines belong to answers only: a question shows text and nothing else.
func (f *dialectSuite) speakerKeepsItsText(t *testing.T) {
	r := f.recentTurn(t, []harness.KeyValue{
		harness.Attribute("gen_ai.prompt.0.role", "user"),
		harness.Attribute("gen_ai.prompt.0.content", `[{"role":"assistant","parts":[{"type":"text","content":"Look at this"},{"type":"tool_call","name":"get_weather","arguments":{"city":"Paris"}}]}]`),
		harness.Attribute("output.value", replied),
	}, nil)
	harness.Equal(t, "E-1 question in Detail", textOf(r.detail(t, false).Prompt), "Look at this")
	harness.Equal(t, "E-1 question in the chat", r.chat(t).Question.text(), "Look at this")
	// two text parts of one value under the same speaker: both texts are kept
	r = f.recentTurn(t, []harness.KeyValue{
		harness.Attribute("gen_ai.prompt.0.role", "user"),
		harness.Attribute("gen_ai.prompt.0.content", `[{"role":"user","parts":[{"type":"text","content":"First text"},{"type":"text","content":"Second text"}]}]`),
		harness.Attribute("output.value", replied),
	}, nil)
	for what, got := range map[string]string{"Detail": textOf(r.detail(t, false).Prompt), "the chat": r.chat(t).Question.text()} {
		for _, want := range []string{"First text", "Second text"} {
			if !strings.Contains(got, want) {
				t.Errorf("E-1 the question in %s lost %q: %q", what, want, got)
			}
		}
	}
}

// thinkingOfTheSameOutput is E-2 (clarified): Thinking comes from the same output as the answer, never from a history event.
// A history assistant event with reasoning and "OLD", then a choice event with "NEW" and no reasoning: the answer is "NEW" and
// Thinking is empty, in Detail, in the chat and for the judge.
func (f *dialectSuite) thinkingOfTheSameOutput(t *testing.T) {
	const old = "Old reasoning of the history"
	r := f.recentTurn(t, []harness.KeyValue{harness.Attribute("input.value", asked)}, []any{
		eventAt("gen_ai.assistant.message", 1, harness.Attribute("content", `[{"role":"assistant","parts":[{"type":"reasoning","content":"`+old+`"},{"type":"text","content":"OLD"}]}]`)),
		eventAt("gen_ai.choice", 2, harness.Attribute("message", "NEW")),
	})
	detail, chat := r.detail(t, false), r.chat(t)
	harness.Equal(t, "E-2 answer in Detail", textOf(detail.Answer), "NEW")
	harness.Equal(t, "E-2 answer in the chat", chat.Answer.text(), "NEW")
	harness.Equal(t, "E-2 thinking in Detail", textOf(detail.Thinking), "")
	harness.Equal(t, "E-2 thinking in the chat", chat.Thinking.text(), "")
	sent := r.judged(t)
	harness.Equal(t, "E-2 answer of the judge", sent.answers, []string{"NEW"})
	harness.AssertNoSubstring(t, "E-2 request to the judge", &sent.raw, old)
}

// indexedMessagesAreOneList is E-2 (scope): the indexed output messages of a span are one output read as a list, so every
// assistant message gives its text, in index order, joined with a new line, in Detail, in the chat and for the judge.
func (f *dialectSuite) indexedMessagesAreOneList(t *testing.T) {
	const want = "First part\nSecond part"
	for _, tc := range []struct{ name, role, content string }{
		{"gen_ai.completion", "gen_ai.completion.%d.role", "gen_ai.completion.%d.content"},
		{"llm.output_messages", "llm.output_messages.%d.message.role", "llm.output_messages.%d.message.content"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			attrs := []harness.KeyValue{harness.Attribute("input.value", asked)}
			for i, part := range []string{"First part", "Second part"} {
				attrs = append(attrs, harness.Attribute(fmt.Sprintf(tc.role, i), "assistant"), harness.Attribute(fmt.Sprintf(tc.content, i), part))
			}
			r := f.recentTurn(t, attrs, nil)
			harness.Equal(t, "E-2 answer in Detail", textOf(r.detail(t, false).Answer), want)
			harness.Equal(t, "E-2 answer in the chat", r.chat(t).Answer.text(), want)
			harness.Equal(t, "E-2 answer of the judge", r.judged(t).answers, []string{want})
		})
	}
}

const reasoningOnly = "Reasoning that is no answer"

// reasoningIsNeverTheAnswer is E-3: an output with reasoning parts only gives Thinking and no answer, in Detail, in the
// chat and for the judge, whether the output is a span attribute or a span event.
func (f *dialectSuite) reasoningIsNeverTheAnswer(t *testing.T) {
	output := `[{"role":"assistant","parts":[{"type":"reasoning","content":"` + reasoningOnly + `"}],"finish_reason":"stop"}]`
	for _, tc := range []struct {
		name   string
		attrs  []harness.KeyValue
		events []any
	}{
		{"span attribute", []harness.KeyValue{harness.Attribute("gen_ai.output.messages", output)}, nil},
		{"span event", nil, []any{eventAt("gen_ai.output.messages", 1, harness.Attribute("gen_ai.output.messages", output))}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := f.recentTurn(t, append([]harness.KeyValue{harness.Attribute("input.value", asked)}, tc.attrs...), tc.events)
			detail, chat := r.detail(t, false), r.chat(t)
			harness.Equal(t, "E-3 thinking in Detail", textOf(detail.Thinking), reasoningOnly)
			harness.Equal(t, "E-3 answer in Detail", textOf(detail.Answer), "")
			harness.Equal(t, "E-3 thinking in the chat", chat.Thinking.text(), reasoningOnly)
			harness.Equal(t, "E-3 answer in the chat", chat.Answer.text(), "")
			sent := r.judged(t)
			harness.AssertNoSubstring(t, "E-3 request to the judge", &sent.raw, reasoningOnly)
			for _, answer := range sent.answers {
				harness.Equal(t, "E-3 answer of the judge", answer, "")
			}
		})
	}
}

// reasoningNeverShowsWithText is E-8: a documented value with a text part, a reasoning part and an invalid tool-call entry
// shows the text as the answer, cleaned, with no reasoning and no call; the reasoning is in Thinking and "Show original" gives
// the stored value.
func (f *dialectSuite) reasoningNeverShowsWithText(t *testing.T) {
	const thought = "Private reasoning"
	stored := `[{"role":"assistant","parts":[{"type":"text","content":"A"},{"type":"reasoning","content":"` + thought + `"},{"type":"tool_call","name":"","arguments":{}}],"finish_reason":"stop"}]`
	r := f.recentTurn(t, []harness.KeyValue{harness.Attribute("input.value", asked), harness.Attribute("gen_ai.output.messages", stored)}, nil)
	detail, chat := r.detail(t, false), r.chat(t)
	harness.Equal(t, "E-8 answer in Detail", textOf(detail.Answer), "A")
	harness.Equal(t, "E-8 answer in the chat", chat.Answer.text(), "A")
	harness.Equal(t, "E-8 cleaned mark in the chat", chat.Answer.Cleaned, true)
	harness.Equal(t, "E-8 original in Detail", textOf(r.detail(t, true).Answer), stored)
	harness.Equal(t, "E-8 thinking in Detail", textOf(detail.Thinking), thought)
	harness.Equal(t, "E-8 thinking in the chat", chat.Thinking.text(), thought)
	sent := r.judged(t)
	harness.Equal(t, "E-8 answer of the judge", sent.answers, []string{"A"})
	harness.AssertNoSubstring(t, "E-8 request to the judge", &sent.raw, thought)
}

// cutInsideToolCall is E-4: an old output cut by the size limit inside a tool_call part gives no answer text and keeps the
// reasoning in Thinking; the stored JSON is never the answer.
func (f *dialectSuite) cutInsideToolCall(t *testing.T) {
	// the reasoning is short and the arguments are over one MiB: the old limit cut the value inside the tool_call part
	stored := `[{"role":"assistant","parts":[{"type":"reasoning","content":"Plan the call."},{"type":"tool_call","name":"get_weather","arguments":{"note":"` +
		strings.Repeat("x", 1<<20) + `"}}],"finish_reason":"tool_calls"}]`
	r := f.oldTurn(t, []harness.KeyValue{harness.Attribute("input.value", asked), harness.Attribute("gen_ai.output.messages", stored)}, nil)
	detail, chat := r.detail(t, false), r.chat(t)
	if detail.Answer.State != "truncated" {
		t.Fatalf("E-4 the stored value must be cut by the size limit, the state is %q: the case proves nothing", detail.Answer.State)
	}
	harness.Equal(t, "E-4 answer in Detail", textOf(detail.Answer), "")
	harness.Equal(t, "E-4 answer in the chat", chat.Answer.text(), "")
	for what, thinking := range map[string]string{"Detail": textOf(detail.Thinking), "the chat": chat.Thinking.text()} {
		if !strings.HasPrefix(thinking, "Plan the call.") {
			t.Errorf("E-4 thinking in %s does not start with the reasoning: %.80q", what, thinking)
		}
	}
}

// toolTextRun ingests the Strands fixture with the stored tool result and tool arguments given, and reads its turn.
func (f *dialectSuite) toolTextRun(t *testing.T, arguments, result string) ruleTurn {
	t.Helper()
	run, turns := f.editedRun(t, strandsLatest,
		attrEdit{"gen_ai.tool.call.result", `[{"text": "Paris"}]`, result}, attrEdit{"gen_ai.tool.call.arguments", `{"country": "Paris"}`, arguments})
	return ruleTurn{f: f, tenant: run.tenant, cred: run.cred(), traceID: run.traceID, ref: harness.Only(t, turns, "turn").Ref}
}

// longToolResultSameText is E-5: a tool result of parts larger than the chat limit shows text in the chat, the same
// text as Detail (the chat may cut it), never the JSON.
func (f *dialectSuite) longToolResultSameText(t *testing.T) {
	text := strings.Repeat("Paris is the capital of France. ", 1000)
	r := f.toolTextRun(t, `{"country": "Paris"}`, `[{"type":"text","text":`+mustQuote(t, text)+`}]`)
	detail := harness.Only(t, r.detail(t, false).ToolCalls, "tool call of Detail")
	chat := harness.Only(t, r.chat(t).ToolCalls, "tool call of the chat")
	harness.Equal(t, "E-5 tool result in Detail", strings.HasPrefix(textOf(detail.Output), "Paris is the capital"), true)
	got := chat.Output.text()
	if strings.HasPrefix(got, "[{") || !strings.HasPrefix(textOf(detail.Output), strings.TrimSuffix(got, "\u2026")) {
		t.Errorf("E-5 the chat shows %.80q where Detail shows %.80q", got, textOf(detail.Output))
	}
	if !chat.Output.Cut {
		t.Errorf("E-5 the result (%d bytes) must be over the chat tool limit, and it is not cut: the case proves nothing", len(text))
	}
}

// assertCleanedAnswer stores the value as the answer of the mlflow fixture and checks, for every turn, the answer in Detail and
// in the chat, the cleaned mark of the chat answer and the stored value that original=true gives in Detail.
func (f *dialectSuite) assertCleanedAnswer(t *testing.T, stored, want string) {
	t.Helper()
	run, turns := f.editedRun(t, mlflowFixture, attrEdit{"mlflow.spanOutputs", `"` + replied + `"`, stored})
	for _, u := range turns {
		r := ruleTurn{f: f, tenant: run.tenant, cred: run.cred(), traceID: run.traceID, ref: u.Ref}
		chat := r.chat(t).Answer
		harness.Equal(t, "E-8 answer in Detail", textOf(r.detail(t, false).Answer), want)
		harness.Equal(t, "E-8 answer in the chat", chat.text(), want)
		harness.Equal(t, "E-8 cleaned mark in the chat", chat.Cleaned, true)
		harness.Equal(t, "E-8 original in Detail", textOf(r.detail(t, true).Answer), stored)
	}
}

// cleanedToolTexts is E-6: a tool text the reader extracts from a structured value carries the "cleaned" mark in the chat,
// and "Show original" (original=true) gives the stored value; a text shown as stored carries no mark.
func (f *dialectSuite) cleanedToolTexts(t *testing.T) {
	const rich = `[{"text":"chunk","source":"doc.pdf","score":0.9}]`
	for _, tc := range []struct {
		name, arguments, result, wantInput, wantOutput string
		cleanedInput, cleanedOutput                    bool
	}{
		{"parts list as result", `{"country": "Paris"}`, `[{"text": "Paris"}]`, `{"country": "Paris"}`, "Paris", false, true},
		{"text object as result", `{"country": "Paris"}`, `{"type":"text","text":"Paris"}`, `{"country": "Paris"}`, "Paris", false, true},
		{"toolResult wrapper as result", `{"country": "Paris"}`, `[{"toolResult":{"status":"success","content":[{"text":"Paris"}]}}]`, `{"country": "Paris"}`, "Paris", false, true},
		{"parts list as input", `[{"text": "Paris"}]`, `[{"text": "Paris"}]`, "Paris", "Paris", true, true},
		{"rich parts shown as stored", `{"country": "Paris"}`, rich, `{"country": "Paris"}`, rich, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := f.toolTextRun(t, tc.arguments, tc.result)
			call := harness.Only(t, r.chat(t).ToolCalls, "tool call of the chat")
			harness.Equal(t, "E-6 input and output in the chat", [2]string{call.Input.text(), call.Output.text()}, [2]string{tc.wantInput, tc.wantOutput})
			harness.Equal(t, "E-6 cleaned mark of input and output", [2]bool{call.Input.Cleaned, call.Output.Cleaned}, [2]bool{tc.cleanedInput, tc.cleanedOutput})
			original := harness.Only(t, r.detail(t, true).ToolCalls, "tool call of Detail, original")
			harness.Equal(t, "E-6 original in Detail", [2]string{textOf(original.Input), textOf(original.Output)}, [2]string{tc.arguments, tc.result})
		})
	}
}

// toolCallLinesKeepArguments is E-7: the RR-01 line of a call shows the arguments as stored: the digits of the numbers do
// not change and no cut marker shows. Only the whitespace of the stored JSON may change.
func (f *dialectSuite) toolCallLinesKeepArguments(t *testing.T) {
	const args = `{"city":"Paris","id":12345678901234567890,"price":1.10,"small":0.000001,"big":1E+30}`
	long := `{"city":"Paris","note":"` + strings.Repeat("x", 20000) + `"}`
	for _, tc := range []struct{ name, stored, want string }{
		{"OTel tool_call part", `[{"role":"assistant","parts":[{"type":"tool_call","name":"get_weather","id":"call_1","arguments":` + args + `}]}]`, "Tool call requested: get_weather " + args},
		{
			"chat tool_calls", `[{"role":"assistant","content":null,"tool_calls":[{"id":"call_1","type":"function","function":{"name":"get_weather","arguments":` + mustQuote(t, args) + `}}]}]`,
			"Tool call requested: get_weather " + args,
		},
		{"arguments over the old store limit: only the marker is checked", `[{"role":"assistant","parts":[{"type":"tool_call","name":"get_weather","arguments":{"note":"` + strings.Repeat("x", 1<<20) + `"}}]}]`, ""},
		{"long arguments", `[{"role":"assistant","parts":[{"type":"tool_call","name":"get_weather","arguments":` + long + `}]}]`, "Tool call requested: get_weather " + long},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// the value over the old limit of a value is old data, cut inside its arguments
			ingest := f.recentTurn
			if len(tc.stored) > oldValueCap {
				ingest = f.oldTurn
			}
			r := ingest(t, []harness.KeyValue{harness.Attribute("input.value", asked), harness.Attribute("output.value", tc.stored)}, nil)
			r.assertToolLine(t, tc.want)
		})
	}
}

// assertToolLine checks the answer of the turn in Detail and in the chat against the line wanted ("" checks only that no
// cut marker shows).
func (r ruleTurn) assertToolLine(t *testing.T, want string) {
	t.Helper()
	chat, detail := r.chat(t).Answer.text(), textOf(r.detail(t, false).Answer)
	if want != "" {
		harness.Equal(t, "E-7 answer in Detail", detail, want)
		if !strings.HasPrefix(want, strings.TrimSuffix(chat, "\u2026")) || chat == "" {
			t.Errorf("E-7 answer in the chat %.120q is not the start of %.120q", chat, want)
		}
	}
	for _, text := range []string{chat, detail} {
		if hasCutMarker(text) {
			t.Errorf("E-7 the line shows the internal cut marker: %.120q", text)
		}
	}
}

// hasCutMarker says whether a text shows the internal cut marker of the store (a NUL-led "cut" key) or a control character.
func hasCutMarker(text string) bool {
	return strings.Contains(text, `\u0000`) || strings.Contains(text, `"cut":true`) ||
		strings.IndexFunc(text, func(c rune) bool { return unicode.IsControl(c) && c != '\n' && c != '\t' }) >= 0
}

func mustQuote(t *testing.T, s string) string {
	t.Helper()
	b, err := json.Marshal(s)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// droppedContentKeepsItsRole is E-1 with AC-4: in old data, tool messages over the size limits lost all or the end of their
// content and kept their role: the question of the person shows, is scored, and the role written inside a tool content
// never makes it the person.
func (f *dialectSuite) droppedContentKeepsItsRole(t *testing.T) {
	const person, document = "Real question", "From a document"
	attrs := []harness.KeyValue{
		harness.Attribute("llm.input_messages.0.message.role", "user"), harness.Attribute("llm.input_messages.0.message.content", person),
		harness.Attribute("output.value", replied),
	}
	const perValue, perSpan = 64 << 10, 512 << 10
	big := strings.Repeat("x", 70_000)
	// the first tool message is a little under the limit of a value, so that the eight contents, the question, the answer
	// and one role fill the limit of the span: the other roles fit only when they are stored before the contents
	first := strings.Repeat("x", perSpan-7*perValue-len(person)-len(replied)-len("user"))
	last := `[{"role":"user","content":"` + document + `"},{"role":"user","content":"` + big + `"}]`
	for i := 1; i <= 8; i++ {
		content := big
		switch i {
		case 1:
			content = first
		case 8:
			content = last
		}
		attrs = append(attrs, harness.Attribute(fmt.Sprintf("llm.input_messages.%d.message.content", i), content))
	}
	for i := 1; i <= 8; i++ {
		attrs = append(attrs, harness.Attribute(fmt.Sprintf("llm.input_messages.%d.message.role", i), "tool"))
	}
	r := f.oldTurn(t, attrs, nil)
	// one tool content is gone as a whole, as the limit of a span left it
	r.storeAsOld(t, "llm.input_messages.7.message.content", big, 0)
	r.assertQuestionState(t, "stored")
	sent := r.assertQuestion(t, person, document)
	harness.Equal(t, "E-1 model calls of the judge", len(sent.questions), 1)
}

const secret = "SECRET"

// unreadableOutputNeverShowsStored is E-3 (unreadable output event): an output that holds only reasoning (and maybe tool
// calls without text) never shows its stored value: the answer is empty (no_text) or the tool-call lines, Thinking holds the
// reasoning, and the same value gives the same answer as a span attribute and as an event. Rule 13: reasoning_content inside
// a documented GenAI value is an undocumented field and is not read, so Thinking is empty there.
func (f *dialectSuite) unreadableOutputNeverShowsStored(t *testing.T) {
	const strands = `[{"reasoningContent":{"reasoningText":{"text":"SECRET"}}},{"toolUse":{"toolUseId":"t1","name":"get_weather","input":{"city":"Paris"}}}]`
	const loose = `[{"reasoning_content":"SECRET","finish_reason":"stop"}]`
	for _, tc := range []struct{ name, event, attribute, value, thinking string }{
		{"gen_ai.choice with reasoningContent and toolUse", "gen_ai.choice", "message", strands, secret},
		{"gen_ai.output.messages with reasoning_content is not read (rule 13)", "gen_ai.output.messages", "gen_ai.output.messages", loose, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			asEvent := f.reasoningOnlyAnswer(t, []harness.KeyValue{harness.Attribute("input.value", asked)},
				[]any{eventAt(tc.event, 1, harness.Attribute(tc.attribute, tc.value))}, tc.thinking)
			asAttribute := f.reasoningOnlyAnswer(t,
				[]harness.KeyValue{harness.Attribute("input.value", asked), harness.Attribute("gen_ai.output.messages", tc.value)}, nil, tc.thinking)
			harness.Equal(t, "E-3 the same answer as a span attribute and as an event", asAttribute, asEvent)
		})
	}
}

// reasoningOnlyAnswer checks a turn whose output holds only the reasoning "SECRET", with the Thinking wanted, and returns
// its answer in Detail.
func (f *dialectSuite) reasoningOnlyAnswer(t *testing.T, attrs []harness.KeyValue, events []any, thinking string) string {
	t.Helper()
	r := f.recentTurn(t, attrs, events)
	detail, chat := r.detail(t, false), r.chat(t)
	answer := textOf(detail.Answer)
	t.Logf("Detail answer %s %q, thinking %q; chat answer %s %q, thinking %q", detail.Answer.State, answer,
		textOf(detail.Thinking), chat.Answer.State, chat.Answer.text(), chat.Thinking.text())
	assertEmptyOrToolLine(t, "Detail", answer)
	assertEmptyOrToolLine(t, "the chat", chat.Answer.text())
	if answer == "" {
		harness.Equal(t, "E-3 state of the empty answer in Detail", detail.Answer.State, "no_text")
	}
	harness.Equal(t, "E-3 thinking in Detail", textOf(detail.Thinking), thinking)
	harness.Equal(t, "E-3 thinking in the chat", chat.Thinking.text(), thinking)
	for _, judged := range r.judged(t).answers {
		if strings.Contains(judged, secret) {
			t.Errorf("E-3 the answer of the judge holds the reasoning: %q", judged)
		}
	}
	return answer
}

// assertEmptyOrToolLine checks that an answer is empty or the line of the tool call, and never shows the reasoning.
func assertEmptyOrToolLine(t *testing.T, where, answer string) {
	t.Helper()
	if answer != "" && !strings.HasPrefix(answer, "Tool call requested: get_weather") {
		t.Errorf("E-3 the answer in %s must be empty or the tool-call line: %q", where, answer)
	}
	if strings.Contains(answer, secret) {
		t.Errorf("E-3 the answer in %s shows the reasoning: %q", where, answer)
	}
}

// eventWithNoMessagePasses is E-2 retargeted by decision 5: gen_ai.assistant.message is input history, so a choice event
// that gives no message has nothing to pass to: the answer is empty and the history text "OLD" is never the answer.
func (f *dialectSuite) eventWithNoMessagePasses(t *testing.T) {
	r := f.recentTurn(t, []harness.KeyValue{harness.Attribute("input.value", asked)}, []any{
		eventAt("gen_ai.assistant.message", 1, harness.Attribute("content", "OLD")),
		eventAt("gen_ai.choice", 2, harness.Attribute("message", "[]")),
	})
	harness.Equal(t, "E-2 answer in Detail", textOf(r.detail(t, false).Answer), "")
	harness.Equal(t, "E-2 answer in the chat", r.chat(t).Answer.text(), "")
	for _, answer := range r.judged(t).answers {
		harness.Equal(t, "E-2 answer of the judge", answer, "")
	}
}

// thinkingOfEveryForm is Thinking (E-2 clarified, completed): indexed output messages of a span that hold reasoning give
// that reasoning in Thinking. Decisions 5 and 8: an assistant event is input history, so its reasoning is not Thinking.
func (f *dialectSuite) thinkingOfEveryForm(t *testing.T) {
	const thought = "Weigh the capitals."
	const withText = `[{"type":"thinking","thinking":"` + thought + `"},{"type":"text","text":"A"}]`
	const onlyThought = `[{"role":"assistant","parts":[{"type":"reasoning","content":"` + thought + `"}]}]`
	for _, tc := range []struct {
		name            string
		attrs           []harness.KeyValue
		events          []any
		answer, thought string
	}{
		{"indexed gen_ai.completion", []harness.KeyValue{
			harness.Attribute("gen_ai.completion.0.role", "assistant"), harness.Attribute("gen_ai.completion.0.content", withText),
		}, nil, "A", thought},
		{"indexed llm.output_messages", []harness.KeyValue{
			harness.Attribute("llm.output_messages.0.message.role", "assistant"), harness.Attribute("llm.output_messages.0.message.content", withText),
		}, nil, "A", thought},
		{"gen_ai.assistant.message with only reasoning is history (decision 5)", nil, []any{eventAt("gen_ai.assistant.message", 1, harness.Attribute("content", onlyThought))}, "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := f.recentTurn(t, append([]harness.KeyValue{harness.Attribute("input.value", asked)}, tc.attrs...), tc.events)
			detail, chat := r.detail(t, false), r.chat(t)
			harness.Equal(t, "Thinking in Detail", textOf(detail.Thinking), tc.thought)
			harness.Equal(t, "Thinking in the chat", chat.Thinking.text(), tc.thought)
			harness.Equal(t, "answer in Detail", textOf(detail.Answer), tc.answer)
			harness.Equal(t, "answer in the chat", chat.Answer.text(), tc.answer)
			for _, answer := range r.judged(t).answers {
				harness.Equal(t, "answer of the judge", answer, tc.answer)
			}
		})
	}
}

// indexedInputBeatsRawRequest: with the raw Responses request in input.value and llm.input_messages starting at 1,
// the question is the text of the user message, never the system prompt, on every surface.
func (f *dialectSuite) indexedInputBeatsRawRequest(t *testing.T) {
	const question, system, session = "What is X?", "Be brief.", "responses-session"
	r := f.recentTurn(t, []harness.KeyValue{
		harness.Attribute("session.id", session), harness.Attribute("user.id", "reader"),
		harness.Attribute("input.value", `{"model":"gpt-4o-mini","input":[{"role":"system","content":"`+system+`"},{"role":"user","content":"`+question+`"}]}`),
		harness.Attribute("llm.input_messages.1.message.role", "system"), harness.Attribute("llm.input_messages.1.message.content", system),
		harness.Attribute("llm.input_messages.2.message.role", "user"), harness.Attribute("llm.input_messages.2.message.content", question),
		harness.Attribute("output.value", replied),
	}, nil)
	harness.Equal(t, "indexed input: question in Detail", textOf(r.detail(t, false).Prompt), question)
	harness.Equal(t, "indexed input: question in the chat", r.chat(t).Question.text(), question)
	harness.Equal(t, "indexed input: question in the questions list", r.listedQuestion(t), question)

	// the "title" of the conversation reads is only the declared title, so the question of a conversation is read from the
	// questions list above and from the queue
	harness.ConversationRefOf(t, f.s, r.cred, r.tenant, session, 1)

	field := harness.OK[struct {
		ID string `json:"id"`
	}](t, harness.API(t, f.s, r.cred, http.MethodPost, harness.ProjectsPath+"/"+r.tenant.ProjectID+"/score-configs",
		map[string]any{"name": "reviewed", "valueType": "like"}))
	queue := harness.CreateQueue(t, f.s, r.cred, r.tenant, "review", field.ID)
	harness.AddToQueue(t, f.s, r.cred, r.tenant, queue, r.traceID)
	queued := harness.OK[harness.Page[struct{ Question string }]](t,
		harness.Get(t, f.s, r.cred, harness.QueuesRoute(r.tenant)+"/"+queue+"/conversations"))
	harness.Equal(t, "indexed input: question of the queued conversation", harness.Only(t, queued.Items, "queued conversation").Question, question)

	sent := r.judged(t)
	harness.Equal(t, "indexed input: question of the judge", sent.questions, []string{question})
}

// assertQuestion checks the question of a turn in Detail, in the chat, in the questions list and for the judge, and that
// the judge never receives any of the texts banned. An empty want means no question on any surface. It returns what the judge got.
func (r ruleTurn) assertQuestion(t *testing.T, want string, banned ...string) judgeInput {
	t.Helper()
	detail, chat := r.detail(t, false).Prompt, r.chat(t).Question
	t.Logf("Detail question %s %.120q; chat question %s %.120q", detail.State, textOf(detail), chat.State, chat.text())
	harness.Equal(t, "question in Detail", textOf(detail), want)
	harness.Equal(t, "question in the chat", chat.text(), want)
	// the list shows a question on one line, with every run of white space as one space
	harness.Equal(t, "question in the questions list", r.listedQuestion(t), strings.Join(strings.Fields(want), " "))
	sent := r.judged(t)
	for _, question := range sent.questions {
		harness.Equal(t, "question of the judge", question, want)
	}
	if want != "" && len(sent.questions) == 0 {
		t.Errorf("the judge received no question, want %q", want)
	}
	for _, text := range banned {
		harness.AssertNoSubstring(t, "request to the judge", &sent.raw, text)
	}
	return sent
}

// inputForm is one way to send a messages value as the input of a turn.
type inputForm struct {
	name   string
	attrs  []harness.KeyValue
	events []any
}

// inputForms are value as a span attribute, as an event and as an indexed value of the user.
func inputForms(value string) []inputForm {
	return []inputForm{
		{"span attribute", []harness.KeyValue{harness.Attribute("gen_ai.input.messages", value)}, nil},
		{"event", nil, []any{eventAt("gen_ai.input.messages", 1, harness.Attribute("gen_ai.input.messages", value))}},
		{"indexed", []harness.KeyValue{
			harness.Attribute("gen_ai.prompt.0.role", "user"), harness.Attribute("gen_ai.prompt.0.content", value),
		}, nil},
	}
}

// answeredTurn is a recent turn with the input form given and a normal answer.
func (f *dialectSuite) answeredTurn(t *testing.T, form inputForm) ruleTurn {
	t.Helper()
	return f.recentTurn(t, append([]harness.KeyValue{harness.Attribute("output.value", replied)}, form.attrs...), form.events)
}

// cutHistoryKeepsItsRule: an old messages value cut by the size limit inside its last message gives, as an event and as an
// indexed value, the same as the span attribute: no question, state truncated, and never the old question of the history.
func (f *dialectSuite) cutHistoryKeepsItsRule(t *testing.T) {
	const old = "How do I reset my password?"
	history := `[{"role":"user","parts":[{"type":"text","content":"` + old + `"}]},` +
		`{"role":"assistant","parts":[{"type":"text","content":"Go to settings."}]},` +
		`{"role":"user","parts":[{"type":"text","content":"And how do I delete my acc` + strings.Repeat("o", 70_000) + `"}]}]`
	for _, tc := range inputForms(history) {
		t.Run(tc.name, func(t *testing.T) {
			r := f.oldTurn(t, append([]harness.KeyValue{harness.Attribute("output.value", replied)}, tc.attrs...), tc.events)
			r.assertCutNoQuestion(t)
		})
	}
}

// noMessagesGiveNoQuestion: [] and {} under a messages key read as zero messages, so the question is empty and never the
// stored value.
func (f *dialectSuite) noMessagesGiveNoQuestion(t *testing.T) {
	for _, value := range []string{"[]", "{}"} {
		for _, tc := range inputForms(value) {
			t.Run(value+" "+tc.name, func(t *testing.T) {
				f.answeredTurn(t, tc).assertQuestion(t, "")
			})
		}
	}
}

// toolUseChoiceGivesNoStoredValue: a choice event that holds only a toolUse block gives an empty answer or the line of the
// call, never the stored value.
func (f *dialectSuite) toolUseChoiceGivesNoStoredValue(t *testing.T) {
	const stored = `[{"toolUse":{"toolUseId":"t1","name":"get_weather","input":{"city":"Madrid"}}}]`
	r := f.recentTurn(t, []harness.KeyValue{harness.Attribute("input.value", asked)},
		[]any{eventAt("gen_ai.choice", 1, harness.Attribute("message", stored))})
	detail, chat := r.detail(t, false).Answer, r.chat(t).Answer
	t.Logf("Detail answer %s %q; chat answer %s %q", detail.State, textOf(detail), chat.State, chat.text())
	answers := append([]string{textOf(detail), chat.text()}, r.judged(t).answers...)
	for i, answer := range answers {
		if answer != "" && !strings.HasPrefix(answer, "Tool call requested: get_weather") {
			t.Errorf("the answer of surface %d (Detail, chat, judge) must be empty or the tool-call line: %q", i, answer)
		}
	}
}

// quotedStringsAreDecoded: a JSON-quoted string is decoded in an event and in an indexed value as in a span attribute.
func (f *dialectSuite) quotedStringsAreDecoded(t *testing.T) {
	t.Run("event gen_ai.choice", func(t *testing.T) {
		r := f.recentTurn(t, []harness.KeyValue{harness.Attribute("input.value", asked)},
			[]any{eventAt("gen_ai.choice", 1, harness.Attribute("message", `"NEW"`))})
		harness.Equal(t, "answer in Detail", textOf(r.detail(t, false).Answer), "NEW")
		harness.Equal(t, "answer in the chat", r.chat(t).Answer.text(), "NEW")
		harness.Equal(t, "answer of the judge", r.judged(t).answers, []string{"NEW"})
	})
	t.Run("indexed gen_ai.prompt.0.content", func(t *testing.T) {
		r := f.recentTurn(t, []harness.KeyValue{
			harness.Attribute("gen_ai.prompt.0.role", "user"), harness.Attribute("gen_ai.prompt.0.content", `"Real question"`),
			harness.Attribute("output.value", replied),
		}, nil)
		r.assertQuestion(t, "Real question")
	})
}

// genericReasoningIsNoAnswer: a generic key that holds only reasoning gives an empty answer, the reasoning in Thinking,
// and nothing of it in the answer of the judge. Rule 13: ai.response.text is plain text, so a JSON-looking value under it is
// the answer as text, with no Thinking.
func (f *dialectSuite) genericReasoningIsNoAnswer(t *testing.T) {
	const thought = "just thinking"
	const stored = `[{"role":"assistant","parts":[{"type":"reasoning","content":"` + thought + `"}]}]`
	for _, tc := range []struct{ key, answer, thinking string }{
		{"output.value", "", thought},
		{"ai.response.text", stored, ""},
	} {
		t.Run(tc.key, func(t *testing.T) {
			r := f.recentTurn(t, []harness.KeyValue{harness.Attribute("input.value", asked), harness.Attribute(tc.key, stored)}, nil)
			detail, chat := r.detail(t, false), r.chat(t)
			t.Logf("Detail answer %s %q, thinking %q; chat answer %s %q, thinking %q", detail.Answer.State, textOf(detail.Answer),
				textOf(detail.Thinking), chat.Answer.State, chat.Answer.text(), chat.Thinking.text())
			harness.Equal(t, "answer in Detail", textOf(detail.Answer), tc.answer)
			harness.Equal(t, "answer in the chat", chat.Answer.text(), tc.answer)
			harness.Equal(t, "thinking in Detail", textOf(detail.Thinking), tc.thinking)
			harness.Equal(t, "thinking in the chat", chat.Thinking.text(), tc.thinking)
			for _, answer := range r.judged(t).answers {
				harness.Equal(t, "answer of the judge", answer, tc.answer)
			}
		})
	}
}

// cutOutputEventDecides is C-1: an old output event cut by the size limit where a tool call of a form the reader knows is
// seen to start decides the answer, which is empty and truncated, the same as that value as a span attribute; the earlier event
// "OLD" is never the answer.
func (f *dialectSuite) cutOutputEventDecides(t *testing.T) {
	// the value goes on after more white space than the store keeps, so the cut leaves nothing after the text shown here
	pad := strings.Repeat(" ", 70_000)
	for _, tc := range []struct{ name, event, attribute, value string }{
		{
			"tool_call part", "gen_ai.output.messages", "gen_ai.output.messages",
			`[{"role":"assistant","parts":[{"type":"tool_call",` + pad + `"name":"get_weather","arguments":{}}]}]`,
		},
		{
			"chat tool_calls", "gen_ai.choice", "message",
			`{"role":"assistant","content":null,"tool_calls":[` + pad + `{"id":"call_1","type":"function","function":{"name":"get_weather","arguments":"{}"}}]}`,
		},
		{"Strands toolUse", "gen_ai.choice", "message", `[{"toolUse":` + pad + `{"toolUseId":"t1","name":"y","input":{}}}]`},
		{"Gemini functionCall", "gen_ai.choice", "message", `[{"functionCall":{"name":"y","args":{` + pad + `}}}]`},
		{
			"Vercel tool-call", "gen_ai.output.messages", "gen_ai.output.messages",
			`[{"type":"tool-call",` + pad + `"toolName":"y","input":{}}]`,
		},
	} {
		t.Run(tc.name+" as an event", func(t *testing.T) {
			f.oldTurn(t, []harness.KeyValue{harness.Attribute("input.value", asked)}, []any{
				eventAt("gen_ai.assistant.message", 1, harness.Attribute("content", "OLD")),
				eventAt(tc.event, 2, harness.Attribute(tc.attribute, tc.value)),
			}).assertCutAnswer(t)
		})
		t.Run(tc.name+" as a span attribute", func(t *testing.T) {
			f.oldTurn(t, []harness.KeyValue{
				harness.Attribute("input.value", asked), harness.Attribute("gen_ai.output.messages", tc.value),
			}, nil).assertCutAnswer(t)
		})
	}
}

// assertCutAnswer checks an empty, truncated answer in Detail and in the chat, and that the judge makes no model call and
// skips the turn because its text was cut.
func (r ruleTurn) assertCutAnswer(t *testing.T) {
	t.Helper()
	detail, chat := r.detail(t, false).Answer, r.chat(t).Answer
	t.Logf("Detail answer %s %.120q; chat answer %s %.120q", detail.State, textOf(detail), chat.State, chat.text())
	harness.Equal(t, "C-1 answer and state in Detail", [2]string{detail.State, textOf(detail)}, [2]string{"truncated", ""})
	harness.Equal(t, "C-1 answer and state in the chat", [2]string{chat.State, chat.text()}, [2]string{"truncated", ""})
	r.assertSkipped(t, "text_cut")
}

// indexedPartsAreOneMessage is R9-1: the content parts of an indexed message are read in order, joined with a new line, as
// one message of its role, and win over the raw request; the older question of the history is never the question.
func (f *dialectSuite) indexedPartsAreOneMessage(t *testing.T) {
	const request = `{"model":"gpt-4o-mini","messages":[{"role":"user","content":"OLDQ"},{"role":"assistant","content":"OLDA"},` +
		`{"role":"user","content":[{"type":"text","text":"NEWQ part one"},{"type":"text","text":"part two"}]}]}`
	f.answeredHistory(t,
		harness.Attribute("llm.input_messages.3.message.contents.0.message_content.text", "NEWQ part one"),
		harness.Attribute("llm.input_messages.3.message.contents.1.message_content.text", "part two"),
		harness.Attribute("input.value", request),
	).assertQuestion(t, "NEWQ part one\npart two", "OLDQ")
}

// answeredHistory is a turn whose indexed input holds the history "OLDQ", "OLDA" and then a user message with the
// attributes given.
func (f *dialectSuite) answeredHistory(t *testing.T, third ...harness.KeyValue) ruleTurn {
	t.Helper()
	return f.recentTurn(t, append([]harness.KeyValue{
		harness.Attribute("llm.input_messages.1.message.role", "user"), harness.Attribute("llm.input_messages.1.message.content", "OLDQ"),
		harness.Attribute("llm.input_messages.2.message.role", "assistant"), harness.Attribute("llm.input_messages.2.message.content", "OLDA"),
		harness.Attribute("llm.input_messages.3.message.role", "user"), harness.Attribute("output.value", replied),
	}, third...), nil)
}

// indexedImageMessageLeavesNoQuestion is R9-1b: a later person message with no text leaves the question empty (no_text).
func (f *dialectSuite) indexedImageMessageLeavesNoQuestion(t *testing.T) {
	r := f.answeredHistory(t, harness.Attribute("llm.input_messages.3.message.contents.0.message_content.image.image.url",
		"https://example.com/cat.png"))
	r.assertNoText(t)
}

// replyBeforeNoRoleMessageAnswersTheQuestion is R9-2 with AC-1 and AC-1b: a last indexed input message with no role value
// (row absent, or present without value) is never the person, so the reply before it answers the earlier question: no
// question, state truncated, and the judge skips the turn.
func (f *dialectSuite) replyBeforeNoRoleMessageAnswersTheQuestion(t *testing.T) {
	const role = "gen_ai.prompt.2.role"
	for _, tc := range []struct {
		name string
		role []harness.KeyValue
	}{
		{"role row absent", nil},
		{"role is an empty string", []harness.KeyValue{harness.Attribute(role, "")}},
		{"role attribute with no value", []harness.KeyValue{{"key": role, "value": map[string]any{}}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := f.recentTurn(t, append([]harness.KeyValue{
				harness.Attribute("gen_ai.prompt.0.role", "user"), harness.Attribute("gen_ai.prompt.0.content", "Q1"),
				harness.Attribute("gen_ai.prompt.1.role", "assistant"), harness.Attribute("gen_ai.prompt.1.content", "A1"),
				harness.Attribute("gen_ai.prompt.2.content", "Q2"), harness.Attribute("output.value", replied),
			}, tc.role...), nil)
			// SQL on purpose, only to report it: no read of the API says whether the role has a row
			t.Logf("stored rows of the role: %q", harness.Rows[string](t,
				`select coalesce(value::text, '<null>') from span_text where environment_id = $1 and key = $2`, r.tenant.EnvironmentID, role))
			r.assertNotFound(t, reasonAnswered)
		})
	}
}

// assertSkipped checks that the judge makes no model call for the turn and skips it with the reason.
func (r ruleTurn) assertSkipped(t *testing.T, reason string) {
	t.Helper()
	sent := r.judged(t)
	t.Logf("judge questions %.120q, answers %.120q, skip reason %q", sent.questions, sent.answers, sent.skipped)
	harness.Equal(t, "model calls of the judge", len(sent.questions), 0)
	harness.Equal(t, "skip reason of the judge", sent.skipped, reason)
}

// indexedOutputBeatsRawResponse is R9-3: with output.value and llm.output_messages on a span, the answer comes from
// llm.output_messages, also when both are cut.
func (f *dialectSuite) indexedOutputBeatsRawResponse(t *testing.T) {
	turn := func(t *testing.T, ingest func(*testing.T, []harness.KeyValue, []any) ruleTurn, output, content string) ruleTurn {
		t.Helper()
		return ingest(t, []harness.KeyValue{
			harness.Attribute("input.value", asked), harness.Attribute("output.value", output),
			harness.Attribute("llm.output_messages.0.message.role", "assistant"),
			harness.Attribute("llm.output_messages.0.message.content", content),
		}, nil)
	}
	t.Run("both cut", func(t *testing.T) {
		long := "LONGMARK start " + strings.Repeat("y", 70_000)
		r := turn(t, f.oldTurn, `{"id":"chatcmpl-1","choices":[{"finish_reason":"stop","index":0,"message":{"content":"`+long+`","role":"assistant"}}]}`, long)
		detail, chat := r.detail(t, false).Answer, r.chat(t).Answer
		t.Logf("Detail answer %s %.120q; chat answer %s %.120q", detail.State, textOf(detail), chat.State, chat.text())
		for where, got := range map[string][2]string{"Detail": {detail.State, textOf(detail)}, "the chat": {chat.State, chat.text()}} {
			if got[0] != "truncated" || !strings.HasPrefix(got[1], "LONGMARK start") {
				t.Errorf("R9-3 the answer in %s must be the cut text of llm.output_messages: state %q, %.120q", where, got[0], got[1])
			}
		}
		r.assertSkipped(t, "text_cut")
	})
	t.Run("output.value is an empty list", func(t *testing.T) {
		r := turn(t, f.recentTurn, "[]", "Real answer")
		harness.Equal(t, "R9-3 answer in Detail", textOf(r.detail(t, false).Answer), "Real answer")
		harness.Equal(t, "R9-3 answer in the chat", r.chat(t).Answer.text(), "Real answer")
		harness.Equal(t, "R9-3 answer of the judge", r.judged(t).answers, []string{"Real answer"})
	})
}

// cutOutputEventWithNoMessageDecides is R9-4: an old cut output event decides the answer even when it gives no readable message.
func (f *dialectSuite) cutOutputEventWithNoMessageDecides(t *testing.T) {
	value := `[{"reasoning_content":"SECRET thinking` + strings.Repeat(" and more", 10_000) + `","finish_reason":"stop"}]`
	f.oldTurn(t, []harness.KeyValue{harness.Attribute("input.value", asked)}, []any{
		eventAt("gen_ai.assistant.message", 1, harness.Attribute("content", "OLD")),
		eventAt("gen_ai.output.messages", 2, harness.Attribute("gen_ai.output.messages", value)),
	}).assertCutAnswer(t)
}

// emptyAnswerIsNotJudged is R9-5: a turn with no answer text is not sent to the judge, and is skipped with reason no_text.
func (f *dialectSuite) emptyAnswerIsNotJudged(t *testing.T) {
	r := f.recentTurn(t, []harness.KeyValue{
		harness.Attribute("input.value", asked),
		harness.Attribute("gen_ai.output.messages", `[{"role":"assistant","parts":[{"type":"reasoning","content":"thinking"}]}]`),
	}, nil)
	harness.Equal(t, "R9-5 state of the answer in Detail", r.detail(t, false).Answer.State, "no_text")
	r.assertSkipped(t, "no_text")
}

// assertQuestionState checks the state of the question in Detail and in the chat.
func (r ruleTurn) assertQuestionState(t *testing.T, state string) {
	t.Helper()
	harness.Equal(t, "state of the question in Detail", r.detail(t, false).Prompt.State, state)
	harness.Equal(t, "state of the question in the chat", r.chat(t).Question.State, state)
}

// assertNoText checks an empty question of the state no_text on every surface, and that the judge makes no model call and
// skips the turn with the reason no_text: no earlier question reaches anything.
func (r ruleTurn) assertNoText(t *testing.T) {
	t.Helper()
	r.assertQuestionState(t, "no_text")
	harness.Equal(t, "question in Detail", textOf(r.detail(t, false).Prompt), "")
	harness.Equal(t, "question in the chat", r.chat(t).Question.text(), "")
	harness.Equal(t, "question in the questions list", r.listedQuestion(t), "")
	r.assertSkipped(t, "no_text")
}

// assertStoredQuestion checks a stored question on every surface, scored by the judge, and never the earlier one. It
// returns what the judge got.
func (r ruleTurn) assertStoredQuestion(t *testing.T, want string) judgeInput {
	t.Helper()
	r.assertQuestionState(t, "stored")
	sent := r.assertQuestion(t, want, earlierQuestion)
	harness.Equal(t, "model calls of the judge", len(sent.questions), 1)
	return sent
}

const (
	earlierQuestion = "OLDQ"
	mediaQuestion   = "What is this?"
	imageData       = "iVBORw0KGgo="
	// chatHistory is an earlier question and answer as chat messages with a content.
	chatHistory = `{"role":"user","content":"OLDQ"},{"role":"assistant","content":"OLDA"},`
	// partsHistory is a system prompt, an earlier question and its answer as GenAI messages with parts.
	partsHistory = `{"role":"system","parts":[{"type":"text","content":"Be brief."}]},` +
		`{"role":"user","parts":[{"type":"text","content":"OLDQ"}]},{"role":"assistant","parts":[{"type":"text","content":"OLDA"}]},`
)

// attributeForm sends value as the span attribute key.
func attributeForm(name, key, value string) inputForm {
	return inputForm{name: name, attrs: []harness.KeyValue{harness.Attribute(key, value)}}
}

// genaiForm sends the GenAI messages given after the earlier history, as a span attribute.
func genaiForm(name, messages string) inputForm {
	return attributeForm(name, "gen_ai.input.messages", "["+partsHistory+messages+"]")
}

// detailsEvent is the event of the latest GenAI conventions with the messages given.
func detailsEvent(name, messages string) inputForm {
	return inputForm{name: name, events: []any{eventAt("gen_ai.client.inference.operation.details", 1,
		harness.Attribute("gen_ai.input.messages", "["+messages+"]"))}}
}

// vercelForms are the chat messages given after the earlier history, under the two prompt attributes of the Vercel AI SDK.
func vercelForms(name, messages string) []inputForm {
	list := "[" + chatHistory + messages + "]"
	return []inputForm{
		attributeForm(name+" in ai.prompt", "ai.prompt", `{"system":"Be brief.","messages":`+list+`}`),
		attributeForm(name+" in ai.prompt.messages", "ai.prompt.messages", list),
	}
}

// indexedForm is the indexed messages of keys (with one %d for the index and one %s for "role" or "content"), one pair of
// role and content each; a "" role sends no role attribute.
func indexedForm(name, keys string, messages ...[2]string) inputForm {
	form := inputForm{name: name}
	for i, m := range messages {
		if m[0] != "" {
			form.attrs = append(form.attrs, harness.Attribute(fmt.Sprintf(keys, i, "role"), m[0]))
		}
		form.attrs = append(form.attrs, harness.Attribute(fmt.Sprintf(keys, i, "content"), m[1]))
	}
	return form
}

const (
	openLLMetryKeys   = "gen_ai.prompt.%d.%s"
	openInferenceKeys = "llm.input_messages.%d.message.%s"
)

// openLLMetryForm is the earlier history and then a user message with the content given, as OpenLLMetry indexes it.
func openLLMetryForm(name, content string) inputForm {
	return indexedForm(name, openLLMetryKeys, [2]string{"user", earlierQuestion}, [2]string{"assistant", "OLDA"}, [2]string{"user", content})
}

// strandsEvents is the earlier history and then the events given, as the Strands events of the older conventions.
func strandsEvents(name string, later ...[2]string) inputForm {
	form := inputForm{name: name}
	history := [][2]string{{"user", `[{"text":"OLDQ"}]`}, {"assistant", `[{"text":"OLDA"}]`}}
	for i, m := range append(history, later...) {
		form.events = append(form.events, eventAt("gen_ai."+m[0]+".message", i+1, harness.Attribute("content", m[1])))
	}
	return form
}

// eachForm runs check over a turn of its own for every input form.
func (f *dialectSuite) eachForm(t *testing.T, forms []inputForm, check func(*testing.T, ruleTurn)) {
	t.Helper()
	for _, form := range forms {
		t.Run(form.name, func(t *testing.T) { check(t, f.answeredTurn(t, form)) })
	}
}

// emptyMessageForms are the last messages of the person with no text, in every format (AC-1).
func emptyMessageForms() []inputForm {
	var forms []inputForm
	for _, m := range []struct{ name, message string }{
		{"empty string", `{"role":"user","content":""}`},
		{"only blanks", `{"role":"user","content":"  \n "}`},
		{"one empty text part", `{"role":"user","parts":[{"type":"text","content":""}]}`},
		{"one blank text part", `{"role":"user","parts":[{"type":"text","content":"  \n "}]}`},
		{"no parts", `{"role":"user"}`},
		{"empty parts list", `{"role":"user","parts":[]}`},
		{"empty content list", `{"role":"user","content":[]}`},
	} {
		forms = append(forms, genaiForm(m.name+" in the GenAI attribute", m.message),
			detailsEvent(m.name+" in the GenAI event", partsHistory+m.message))
	}
	for _, m := range []struct{ name, content string }{
		{"empty string", `""`},
		{"only blanks", `"  \n "`},
		{"one empty text part", `[{"type":"text","text":""}]`},
		{"empty content list", `[]`},
	} {
		forms = append(forms, vercelForms(m.name, `{"role":"user","content":`+m.content+`}`)...)
	}
	return append(forms, attributeForm("empty prompt in ai.prompt", "ai.prompt", `{"system":"Be brief.","prompt":""}`))
}

// emptyMessageLeavesNoQuestion is AC-1: a last message of the person with no text leaves the question empty (no_text).
func (f *dialectSuite) emptyMessageLeavesNoQuestion(t *testing.T) {
	f.eachForm(t, emptyMessageForms(), func(t *testing.T, r ruleTurn) { r.assertNoText(t) })
}

// toolResultMessageIsSkipped is AC-1: a message of the person that only carries tool results is not the question.
func (f *dialectSuite) toolResultMessageIsSkipped(t *testing.T) {
	const question = "Q real question"
	const result = `[{"type":"tool_result","tool_use_id":"t1","content":"TOOLRESULT"}]`
	const call = `[{"type":"tool_use","id":"t1","name":"get_weather","input":{}}]`
	anthropic := chatHistory + `{"role":"user","content":"` + question + `"},{"role":"assistant","content":` + call +
		`},{"role":"user","content":` + result + `}`
	forms := []inputForm{
		attributeForm("tool_result part in the GenAI attribute", "gen_ai.input.messages", "["+anthropic+"]"),
		attributeForm("tool_result part in input.value", "input.value", `{"model":"claude","messages":[`+anthropic+`]}`),
		indexedForm("tool_result part in gen_ai.prompt", openLLMetryKeys, [2]string{"user", earlierQuestion}, [2]string{"assistant", "OLDA"},
			[2]string{"user", question}, [2]string{"assistant", call}, [2]string{"user", result}),
		detailsEvent("Strands latest tool_call_response part", partsHistory+
			`{"role":"user","parts":[{"type":"text","content":"`+question+`"}]},`+
			`{"role":"assistant","parts":[{"type":"tool_call","name":"get_weather","id":"t1","arguments":{}}]},`+
			`{"role":"user","parts":[{"type":"tool_call_response","id":"t1","response":[{"text":"TOOLRESULT"}]}]}`),
		strandsEvents("Strands toolResult block in a user event",
			[2]string{"user", `[{"text":"` + question + `"}]`},
			[2]string{"assistant", `[{"toolUse":{"toolUseId":"t1","name":"get_weather","input":{}}}]`},
			[2]string{"user", `[{"toolResult":{"toolUseId":"t1","status":"success","content":[{"text":"TOOLRESULT"}]}}]`}),
	}
	f.eachForm(t, forms, func(t *testing.T, r ruleTurn) { r.assertStoredQuestion(t, question) })
}

// answeredForms are inputs where a reply of the model with no tool call follows the last message of the person that is
// there: the latest message was left out, or says no role (AC-1b).
func answeredForms() []inputForm {
	const last = `{"parts":[{"type":"text","content":"QNOROLE"}]}`
	const request = `{"model":"gpt-4o-mini","messages":[` + chatHistory + `{"content":"QNOROLE"}]}`
	history := [][2]string{{"user", earlierQuestion}, {"assistant", "OLDA"}}
	indexed := indexedForm("OpenInference Chat Completions, indexed, no role", openInferenceKeys, append(history, [2]string{"", "QNOROLE"})...)
	indexed.attrs = append(indexed.attrs, harness.Attribute("input.value", request))
	parts := indexedForm("OpenInference Chat Completions, indexed content parts, no role", openInferenceKeys, history...)
	parts.attrs = append(parts.attrs, harness.Attribute("llm.input_messages.2.message.contents.0.message_content.type", "text"),
		harness.Attribute("llm.input_messages.2.message.contents.0.message_content.text", "QNOROLE"),
		harness.Attribute("input.value", request))
	left := strings.TrimSuffix(partsHistory, ",")
	return []inputForm{
		genaiForm("GenAI message with no role", last), indexed, parts,
		attributeForm("message left out of gen_ai.input.messages", "gen_ai.input.messages", "["+left+"]"),
		detailsEvent("message left out of the GenAI event", left),
		indexedForm("message left out of gen_ai.prompt", openLLMetryKeys, history...),
	}
}

// assertPromptSize checks the sizes of the question in Detail: of a cut value it keeps less than it received, and of a
// whole one it has no kept size, or the size received (AC-5).
func (r ruleTurn) assertPromptSize(t *testing.T, cut bool) {
	t.Helper()
	got := harness.OK[struct {
		Prompt struct{ Bytes, KeptBytes *int }
	}](t,
		harness.Get(t, r.f.s, r.cred, r.tenant.API()+"/turns/"+r.ref+"/text")).Prompt
	received, kept := "none", "none"
	if got.Bytes != nil {
		received = fmt.Sprint(*got.Bytes)
	}
	if got.KeptBytes != nil {
		kept = fmt.Sprint(*got.KeptBytes)
	}
	if cut && (got.Bytes == nil || got.KeptBytes == nil || *got.KeptBytes >= *got.Bytes) {
		t.Errorf("AC-5 the cut question must keep less than it received: kept %s of %s bytes", kept, received)
	}
	if !cut && got.KeptBytes != nil && kept != received {
		t.Errorf("AC-5 nothing was cut, and the question says it kept %s of %s bytes", kept, received)
	}
}

// answeredQuestionIsNotShown is AC-1b: an earlier question the model already answered is never the question.
func (f *dialectSuite) answeredQuestionIsNotShown(t *testing.T) {
	f.eachForm(t, answeredForms(), func(t *testing.T, r ruleTurn) {
		r.assertNotFound(t, reasonAnswered)
		r.assertPromptSize(t, false)
	})
}

// toolCallForms are inputs where the reply after the question has a text and calls a tool, followed by its result.
func toolCallForms(question string) []inputForm {
	const reply, result = "Let me check", "TOOLRESULT"
	genai := partsHistory + `{"role":"user","parts":[{"type":"text","content":"` + question + `"}]},` +
		`{"role":"assistant","parts":[{"type":"text","content":"` + reply + `"},{"type":"tool_call","name":"get_weather","id":"t1","arguments":{}}]},` +
		`{"role":"tool","parts":[{"type":"tool_call_response","id":"t1","response":"` + result + `"}]}`
	messages := [][2]string{{"user", earlierQuestion}, {"assistant", "OLDA"}, {"user", question}, {"assistant", reply}, {"tool", result}}
	prompt := indexedForm("gen_ai.prompt", openLLMetryKeys, messages...)
	prompt.attrs = append(prompt.attrs, harness.Attribute("gen_ai.prompt.3.tool_calls.0.name", "get_weather"),
		harness.Attribute("gen_ai.prompt.3.tool_calls.0.id", "t1"), harness.Attribute("gen_ai.prompt.3.tool_calls.0.arguments", "{}"))
	indexed := indexedForm("OpenInference indexed", openInferenceKeys, messages...)
	indexed.attrs = append(indexed.attrs,
		harness.Attribute("llm.input_messages.3.message.tool_calls.0.tool_call.id", "t1"),
		harness.Attribute("llm.input_messages.3.message.tool_calls.0.tool_call.function.name", "get_weather"),
		harness.Attribute("llm.input_messages.3.message.tool_calls.0.tool_call.function.arguments", "{}"))
	vercel := `{"role":"user","content":"` + question + `"},{"role":"assistant","content":[{"type":"text","text":"` + reply +
		`"},{"type":"tool-call","toolCallId":"t1","toolName":"get_weather","input":{}}]},{"role":"tool","content":[{"type":"tool-result",` +
		`"toolCallId":"t1","toolName":"get_weather","output":{"type":"text","value":"` + result + `"}}]}`
	forms := []inputForm{attributeForm("GenAI attribute", "gen_ai.input.messages", "["+genai+"]"), prompt, indexed}
	return append(forms, vercelForms("Vercel", vercel)...)
}

// textThenToolResultForms are inputs where the reply after the question shows only a text (its tool call is not in it),
// followed by a user message that only carries the tool result.
func textThenToolResultForms(question string) []inputForm {
	const reply = "Let me check"
	const result = `[{"type":"tool_result","tool_use_id":"t1","content":"TOOLRESULT"}]`
	anthropic := chatHistory + `{"role":"user","content":"` + question + `"},{"role":"assistant","content":"` + reply +
		`"},{"role":"user","content":` + result + `}`
	return []inputForm{
		indexedForm("OpenInference indexed", openInferenceKeys, [2]string{"user", earlierQuestion}, [2]string{"assistant", "OLDA"},
			[2]string{"user", question}, [2]string{"assistant", reply}, [2]string{"user", result}),
		attributeForm("GenAI attribute", "gen_ai.input.messages", "["+anthropic+"]"),
		indexedForm("Bedrock toolResult block in gen_ai.prompt", openLLMetryKeys, [2]string{"user", earlierQuestion},
			[2]string{"assistant", "OLDA"}, [2]string{"user", question}, [2]string{"assistant", reply},
			[2]string{"user", `[{"toolResult":{"toolUseId":"t1","status":"success","content":[{"text":"TOOLRESULT"}]}}]`}),
		strandsEvents("Strands toolResult block", [2]string{"user", `[{"text":"` + question + `"}]`},
			[2]string{"assistant", `[{"text":"` + reply + `"}]`},
			[2]string{"user", `[{"toolResult":{"toolUseId":"t1","status":"success","content":[{"text":"TOOLRESULT"}]}}]`}),
	}
}

// keepsTheQuestion checks that every input built around a question gives it, stored and scored.
func (f *dialectSuite) keepsTheQuestion(forms func(question string) []inputForm) func(*testing.T) {
	return func(t *testing.T) {
		const question = "Q complete"
		f.eachForm(t, forms(question), func(t *testing.T, r ruleTurn) { r.assertStoredQuestion(t, question) })
	}
}

// noPersonForms are inputs with no message of the person.
func noPersonForms() []inputForm {
	const last = `{"parts":[{"type":"text","content":"QNOROLE"}]}`
	const system = `{"role":"system","parts":[{"type":"text","content":"Be brief."}]},`
	return []inputForm{
		attributeForm("GenAI, only one message with no role", "gen_ai.input.messages", "["+last+"]"),
		attributeForm("GenAI, system and no role", "gen_ai.input.messages", "["+system+last+"]"),
		indexedForm("OpenInference indexed, only one message with no role", openInferenceKeys, [2]string{"", "QNOROLE"}),
		indexedForm("gen_ai.prompt, system and no role", openLLMetryKeys, [2]string{"system", "Be brief."}, [2]string{"", "QNOROLE"}),
	}
}

// noPersonMessageGivesNoText is AC-1c: with no message of the person there is no question. Messages with no role give
// not_found (no_role); indexed OpenInference rows with no role row are not read (decision 7), so that form stays no_text.
func (f *dialectSuite) noPersonMessageGivesNoText(t *testing.T) {
	for _, form := range noPersonForms() {
		t.Run(form.name, func(t *testing.T) {
			r := f.answeredTurn(t, form)
			if strings.HasPrefix(form.name, "OpenInference") {
				r.assertNoText(t)
				return
			}
			r.assertNotFound(t, reasonNoRole)
		})
	}
}

// noRoleForms are inputs with a message with no role before or after the question, which no reply answered.
func noRoleForms(question string) []inputForm {
	const noRole = "No role message"
	const parts = `{"parts":[{"type":"text","content":"` + noRole + `"}]}`
	asks := `{"role":"user","parts":[{"type":"text","content":"` + question + `"}]}`
	chat := `{"role":"user","content":"` + question + `"}`
	history := [][2]string{{"user", earlierQuestion}, {"assistant", "OLDA"}, {"user", question}}
	before := indexedForm("OpenInference indexed, before", openInferenceKeys, append([][2]string{{"", noRole}}, history...)...)
	before.attrs = append(before.attrs, harness.Attribute("input.value",
		`{"model":"gpt-4o-mini","messages":[{"content":"`+noRole+`"},`+chatHistory+chat+`]}`))
	after := indexedForm("OpenInference indexed, after", openInferenceKeys, append(history, [2]string{"", noRole})...)
	after.attrs = append(after.attrs, harness.Attribute("input.value",
		`{"model":"gpt-4o-mini","messages":[`+chatHistory+chat+`,{"content":"`+noRole+`"}]}`))
	forms := []inputForm{
		attributeForm("GenAI, before", "gen_ai.input.messages", "["+parts+","+partsHistory+asks+"]"),
		genaiForm("GenAI, after", asks+","+parts),
		before, after,
		indexedForm("gen_ai.prompt, after", openLLMetryKeys, append(history, [2]string{"", noRole})...),
	}
	return append(forms, vercelForms("Vercel, after", chat+`,{"content":"`+noRole+`"}`)...)
}

// longChat is 20 earlier questions with answers of about 5 KB, over the limit of a stored value in total.
func longChat() [][2]string {
	var messages [][2]string
	for i := 1; i <= 20; i++ {
		messages = append(messages, [2]string{"user", fmt.Sprintf("%s number %d?", earlierQuestion, i)},
			[2]string{"assistant", fmt.Sprintf("OLDA %d ", i) + strings.Repeat("Detail line. ", 400)})
	}
	return messages
}

// messageList is the long chat and then a user message with last, as the elements of a JSON list in the shape of message
// (one %q for the role and one for the text).
func messageList(message, last string) string {
	var list []string
	for _, m := range append(longChat(), [2]string{"user", last}) {
		list = append(list, fmt.Sprintf(message, m[0], m[1]))
	}
	return strings.Join(list, ",")
}

// cutMessageListGivesNoQuestion is AC-1d: an old message list in one value over the old limit of a value lost its end, so
// no question shows, never an earlier one.
func (f *dialectSuite) cutMessageListGivesNoQuestion(t *testing.T) {
	const parts, chat = `{"role":%q,"parts":[{"type":"text","content":%q}]}`, `{"role":%q,"content":%q}`
	for _, tc := range []struct{ name, last string }{{"a real last question", "Q the real last question"}, {"an empty last message", ""}} {
		t.Run(tc.name, func(t *testing.T) {
			forms := []inputForm{
				attributeForm("gen_ai.input.messages", "gen_ai.input.messages", "["+messageList(parts, tc.last)+"]"),
				detailsEvent("GenAI event", messageList(parts, tc.last)),
			}
			forms = append(forms, vercelForms("Vercel", messageList(chat, tc.last))...)
			f.eachOldForm(t, forms, func(t *testing.T, r ruleTurn) {
				r.assertCutNoQuestion(t)
				r.assertPromptSize(t, true)
			})
		})
	}
}

// longIndexedChatKeepsTheQuestion is AC-1d: messages stored one per row are no cut list, so the last question stays.
func (f *dialectSuite) longIndexedChatKeepsTheQuestion(t *testing.T) {
	const question = "Q the real last question"
	messages := append(longChat(), [2]string{"user", question})
	indexed := indexedForm("OpenInference indexed", openInferenceKeys, messages...)
	indexed.attrs = append(indexed.attrs, harness.Attribute("input.value",
		`{"model":"gpt-4o-mini","messages":[`+messageList(`{"role":%q,"content":%q}`, question)+`]}`))
	forms := []inputForm{indexed, indexedForm("gen_ai.prompt", openLLMetryKeys, messages...)}
	f.eachForm(t, forms, func(t *testing.T, r ruleTurn) { r.assertStoredQuestion(t, question) })
}

// cutToolResultForms are indexed inputs whose last message of the person holds a tool result over the limit of a stored
// value and then the new question, which the cut loses.
func cutToolResultForms() []inputForm {
	messages := [][2]string{
		{"user", earlierQuestion},
		{"assistant", `[{"type":"tool_use","id":"t1","name":"get_weather","input":{}}]`},
		{"user", `[{"type":"tool_result","tool_use_id":"t1","content":"` + strings.Repeat("x", 70_000) + `"},{"type":"text","text":"Q2"}]`},
	}
	return []inputForm{
		indexedForm("gen_ai.prompt", openLLMetryKeys, messages...),
		indexedForm("OpenInference indexed", openInferenceKeys, messages...),
	}
}

// cutToolResultMessageGivesNoQuestion is AC-1d: an old person message cut inside its tool result may hold a later question, so
// no question shows, never the earlier one.
func (f *dialectSuite) cutToolResultMessageGivesNoQuestion(t *testing.T) {
	f.eachOldForm(t, cutToolResultForms(), func(t *testing.T, r ruleTurn) { r.assertNotFound(t, reasonCutAfter) })
}

// mediaFormat is one format of a user message: form sends its content (a list of parts), text is its text part with the
// question, and media are its media parts by name.
type mediaFormat struct {
	name  string
	form  func(name, content string) []inputForm
	text  string
	media map[string]string
}

// mediaFormats are the media of a question in every format (AC-2).
func mediaFormats() []mediaFormat {
	one := func(form func(name, content string) inputForm) func(string, string) []inputForm {
		return func(name, content string) []inputForm { return []inputForm{form(name, content)} }
	}
	openai := `{"type":"text","text":"` + mediaQuestion + `"}`
	genai := `{"type":"text","content":"` + mediaQuestion + `"}`
	const source = `{"format":"png","source":{"bytes":"<replaced>"}}`
	return []mediaFormat{
		{"OpenLLMetry gen_ai.prompt", one(openLLMetryForm), openai, map[string]string{
			"image_url": `{"type":"image_url","image_url":{"url":"data:image/png;base64,` + imageData + `"}}`,
		}},
		{"Vercel", func(name, content string) []inputForm {
			return vercelForms(name, `{"role":"user","content":`+content+`}`)
		}, openai, map[string]string{
			"image": `{"type":"image","image":"` + imageData + `","mediaType":"image/png"}`,
			"file":  `{"type":"file","data":"` + imageData + `","mediaType":"image/png"}`,
		}},
		{"GenAI", one(func(name, content string) inputForm { return genaiForm(name, `{"role":"user","parts":`+content+`}`) }), genai, map[string]string{
			"uri":  `{"type":"uri","modality":"image","uri":"https://example.com/cat.png"}`,
			"blob": `{"type":"blob","modality":"image","mime_type":"image/png","content":"` + imageData + `"}`,
		}},
		{
			"Strands events", one(func(name, content string) inputForm { return strandsEvents(name, [2]string{"user", content}) }),
			`{"text":"` + mediaQuestion + `"}`,
			map[string]string{
				"image":    `{"image":` + source + `}`,
				"document": `{"document":{"format":"pdf","name":"report","source":{"bytes":"<replaced>"}}}`,
				"video":    `{"video":{"format":"mp4","source":{"bytes":"<replaced>"}}}`,
			},
		},
		{"Strands latest", one(func(name, content string) inputForm {
			return detailsEvent(name, partsHistory+`{"role":"user","parts":`+content+`}`)
		}), genai, map[string]string{
			"image":    `{"type":"image","content":` + source + `}`,
			"document": `{"type":"document","content":{"format":"pdf","name":"report","source":{"bytes":"<replaced>"}}}`,
			"video":    `{"type":"video","content":{"format":"mp4","source":{"bytes":"<replaced>"}}}`,
		}},
	}
}

// mediaIsNeverTheQuestion is AC-2: a question of media only is empty (no_text), and beside a text only the text shows.
func (f *dialectSuite) mediaIsNeverTheQuestion(t *testing.T) {
	for _, format := range mediaFormats() {
		for kind, part := range format.media {
			name := format.name + " " + kind
			f.eachForm(t, format.form(name+" only", "["+part+"]"), func(t *testing.T, r ruleTurn) {
				r.assertNoText(t)
			})
			f.eachForm(t, format.form(name+" with text", "["+format.text+","+part+"]"), func(t *testing.T, r ruleTurn) {
				r.assertStoredQuestion(t, mediaQuestion)
			})
		}
	}
}

// historyThenAsked is the indexed OpenInference history and then the question of the turn.
func historyThenAsked(extra ...harness.KeyValue) []harness.KeyValue {
	form := indexedForm("", openInferenceKeys, [2]string{"user", earlierQuestion}, [2]string{"assistant", "OLDA"}, [2]string{"user", asked})
	return append(form.attrs, extra...)
}

// vercelReasoningOnlyIsNoText is AC-3: a Vercel answer of reasoning only has no text, and Thinking shows the reasoning.
func (f *dialectSuite) vercelReasoningOnlyIsNoText(t *testing.T) {
	const thought = "Only reasoning here"
	r := f.recentTurn(t, []harness.KeyValue{
		harness.Attribute("ai.operationId", "ai.generateText"),
		harness.Attribute("ai.prompt", `{"messages":[`+chatHistory+`{"role":"user","content":"`+asked+`"}]}`),
		harness.Attribute("ai.response.reasoning", thought),
	}, nil)
	detail, chat := r.detail(t, false), r.chat(t)
	harness.Equal(t, "AC-3 answer and state in Detail", [2]string{detail.Answer.State, textOf(detail.Answer)}, [2]string{"no_text", ""})
	harness.Equal(t, "AC-3 answer and state in the chat", [2]string{chat.Answer.State, chat.Answer.text()}, [2]string{"no_text", ""})
	harness.Equal(t, "AC-3 thinking in Detail", textOf(detail.Thinking), thought)
	harness.Equal(t, "AC-3 thinking in the chat", chat.Thinking.text(), thought)
	r.assertQuestionState(t, "stored")
	harness.Equal(t, "AC-3 question in Detail", textOf(detail.Prompt), asked)
	harness.Equal(t, "AC-3 question in the chat", chat.Question.text(), asked)
	harness.Equal(t, "AC-3 question in the questions list", r.listedQuestion(t), asked)
	r.assertSkipped(t, "no_text")
}

// manyToolMessagesKeepTheQuestion is AC-4: in old data, tool messages over the per-span size limit after the question do
// not hide it. The answer attributes are the last of the span, so that limit left the answer without a value and the judge
// skips.
func (f *dialectSuite) manyToolMessagesKeepTheQuestion(t *testing.T) {
	const question = "Q before the tools"
	result := strings.Repeat("TOOLRESULT ", (45<<10)/11)
	messages := [][2]string{{"user", earlierQuestion}, {"assistant", "OLDA"}, {"user", question}}
	for range 14 {
		messages = append(messages, [2]string{"tool", result})
	}
	request := make([]map[string]string, 0, len(messages))
	for _, m := range messages {
		request = append(request, map[string]string{"role": m[0], "content": m[1]})
	}
	body, err := json.Marshal(map[string]any{"model": "gpt-4o-mini", "messages": request})
	if err != nil {
		t.Fatal(err)
	}
	form := indexedForm("", openInferenceKeys, messages...)
	attrs := append([]harness.KeyValue{harness.Attribute("input.value", string(body))}, form.attrs...)
	r := f.oldTurn(t, append(attrs,
		harness.Attribute("llm.output_messages.0.message.role", "assistant"),
		harness.Attribute("llm.output_messages.0.message.content", replied),
		harness.Attribute("output.value", replied)), nil)
	// as the limit of a span left it: the last tool contents and the answer without a value
	for i := 12; i <= 16; i++ {
		r.storeAsOld(t, fmt.Sprintf(openInferenceKeys, i, "content"), result, 0)
	}
	r.storeAsOld(t, "llm.output_messages.0.message.content", replied, 0)
	r.storeAsOld(t, "output.value", replied, 0)
	r.assertQuestionState(t, "stored")
	detail, chat := r.detail(t, false), r.chat(t)
	harness.Equal(t, "AC-4 question in Detail", textOf(detail.Prompt), question)
	harness.Equal(t, "AC-4 question in the chat", chat.Question.text(), question)
	harness.Equal(t, "AC-4 question in the questions list", r.listedQuestion(t), question)
	harness.Equal(t, "AC-4 state of the answer in Detail", detail.Answer.State, "over_cap")
	harness.Equal(t, "AC-4 state of the answer in the chat", chat.Answer.State, "over_cap")
	r.assertSkipped(t, "text_cut")
}

// outputReasoningPartIsThinking is AC-6: a content part of type reasoning of an indexed OpenInference output message is
// Thinking, and only the text part is the answer.
func (f *dialectSuite) outputReasoningPartIsThinking(t *testing.T) {
	const thought, answer = "Weigh the options.", "Only the text part"
	const part = "llm.output_messages.0.message.contents.%d.message_content.%s"
	r := f.recentTurn(t, historyThenAsked(
		harness.Attribute("llm.output_messages.0.message.role", "assistant"),
		harness.Attribute(fmt.Sprintf(part, 0, "type"), "reasoning"), harness.Attribute(fmt.Sprintf(part, 0, "text"), thought),
		harness.Attribute(fmt.Sprintf(part, 1, "type"), "text"), harness.Attribute(fmt.Sprintf(part, 1, "text"), answer),
	), nil)
	detail, chat := r.detail(t, false), r.chat(t)
	harness.Equal(t, "answer in Detail", textOf(detail.Answer), answer)
	harness.Equal(t, "answer in the chat", chat.Answer.text(), answer)
	harness.Equal(t, "thinking in Detail", textOf(detail.Thinking), thought)
	harness.Equal(t, "thinking in the chat", chat.Thinking.text(), thought)
	sent := r.assertStoredQuestion(t, asked)
	harness.Equal(t, "answer of the judge", sent.answers, []string{answer})
	harness.AssertNoSubstring(t, "request to the judge", &sent.raw, thought)
}

// TestTurnTextRules is the rules of the one turn-text reader, through the API.
func TestTurnTextRules(t *testing.T) {
	f := &dialectSuite{s: harness.StartServer(t, harness.PrivateModels())}
	t.Run("E-1 the role of the key wins over the role in the value", f.roleOfKeyWins)
	t.Run("E-2 the latest answer event wins", f.latestAnswerWins)
	t.Run("E-2 the latest event decides the answer even when it has only reasoning", f.latestEventDecidesEvenWithoutText)
	t.Run("E-2 thinking comes from the same output as the answer, never from history", f.thinkingOfTheSameOutput)
	t.Run("E-2 indexed output messages of a span are one output read as a list", f.indexedMessagesAreOneList)
	t.Run("E-1 a value under a speaker keeps its text, with no tool-call line", f.speakerKeepsItsText)
	t.Run("E-3 reasoning is never the answer", f.reasoningIsNeverTheAnswer)
	t.Run("E-8 reasoning never shows as the answer when a text part and an invalid tool call are there", f.reasoningNeverShowsWithText)
	t.Run("E-4 an output cut inside a tool_call part: no answer, reasoning in Thinking", f.cutInsideToolCall)
	t.Run("E-5 a long tool result shows the same text in the chat and in Detail", f.longToolResultSameText)
	t.Run("E-6 every cleaned tool text carries the cleaned mark", f.cleanedToolTexts)
	t.Run("E-7 tool-call lines keep the stored arguments", f.toolCallLinesKeepArguments)
	t.Run("E-1 tool messages over the span limit keep their role (AC-4)", f.droppedContentKeepsItsRole)
	t.Run("old cut rows spend the read budgets by their stored size", f.oldCutRowsSpendTheirStoredSize)
	t.Run("old whole rows over 1 KiB read the same", f.oldWholeRowsReadTheSame)
	t.Run("E-3 an unreadable output event never shows its stored value", f.unreadableOutputNeverShowsStored)
	t.Run("E-2 an event with no message gives no answer, the assistant event is history (decision 5)", f.eventWithNoMessagePasses)
	t.Run("E-2 thinking of indexed messages and of an assistant event", f.thinkingOfEveryForm)
	t.Run("indexed input messages give the question, not the raw request", f.indexedInputBeatsRawRequest)
	t.Run("a cut history keeps its rule in an event and in an indexed value", f.cutHistoryKeepsItsRule)
	t.Run("a messages value with no messages gives no question", f.noMessagesGiveNoQuestion)
	t.Run("a toolUse choice never shows its stored value", f.toolUseChoiceGivesNoStoredValue)
	t.Run("a quoted string is decoded in events and indexed values", f.quotedStringsAreDecoded)
	t.Run("reasoning under a generic key is no answer", f.genericReasoningIsNoAnswer)
	t.Run("a cut output event decides the answer", f.cutOutputEventDecides)
	t.Run("R9-1 the content parts of an indexed message are one question", f.indexedPartsAreOneMessage)
	t.Run("R9-1b an indexed person message with no text leaves the question empty", f.indexedImageMessageLeavesNoQuestion)
	t.Run("R9-2 AC-1b a last input message with no role after a reply", f.replyBeforeNoRoleMessageAnswersTheQuestion)
	t.Run("R9-3 indexed output messages beat the raw response", f.indexedOutputBeatsRawResponse)
	t.Run("R9-4 a cut output event with no message decides the answer", f.cutOutputEventWithNoMessageDecides)
	t.Run("R9-5 a turn with no answer text is not judged", f.emptyAnswerIsNotJudged)
	t.Run("AC-1 an empty message of the person leaves no question", f.emptyMessageLeavesNoQuestion)
	t.Run("AC-1 a message of tool results only is not the question", f.toolResultMessageIsSkipped)
	t.Run("AC-1 a message with no role changes nothing", f.keepsTheQuestion(noRoleForms))
	t.Run("AC-1b an answered question is not shown", f.answeredQuestionIsNotShown)
	t.Run("AC-1b a reply that calls a tool does not answer the question", f.keepsTheQuestion(toolCallForms))
	t.Run("AC-1b a tool result after a text reply keeps the question (rule 14: the reply made a call)", f.keepsTheQuestion(textThenToolResultForms))
	t.Run("AC-1c with no message of the person there is no text", f.noPersonMessageGivesNoText)
	t.Run("AC-1d a cut message list gives no question", f.cutMessageListGivesNoQuestion)
	t.Run("AC-1d a long indexed chat keeps the question", f.longIndexedChatKeepsTheQuestion)
	t.Run("AC-1d a person message cut in its tool result gives no question", f.cutToolResultMessageGivesNoQuestion)
	t.Run("AC-2 media is never the question", f.mediaIsNeverTheQuestion)
	t.Run("AC-3 a Vercel answer of reasoning only has no text", f.vercelReasoningOnlyIsNoText)
	t.Run("AC-4 many tool messages keep the question", f.manyToolMessagesKeepTheQuestion)
	t.Run("an OpenInference output reasoning part is Thinking", f.outputReasoningPartIsThinking)
	t.Run("not_found and its reason on every surface", f.notFoundReasons)
	f.canonicalRules(t)
}
