//go:build integration

package semconv

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

// Cases of the canonical turn reader: one question, answer and thinking for Detail, Chat, the questions list and the judge.

const (
	personQ = "What is X?"
	modelA  = "X is a letter."
)

// llmTurn ingests a turn of a root span with the attributes given and one LLM span below it for each list of calls, in
// start order, ending a minute ago so that the judge sees it.
func (f *dialectSuite) llmTurn(t *testing.T, rootKind string, rootAttrs []harness.KeyValue, calls ...[]harness.KeyValue) ruleTurn {
	t.Helper()
	tenant, cookie := harness.SeedOwnedTenant(t, "turn-text-rules")
	at := time.Now().Add(-time.Minute).UTC().Format(time.RFC3339)
	span := func(n int, parent, name, kind string, start, end int, attrs []harness.KeyValue) harness.OTLPSpan {
		return harness.WireSpan(harness.WireSpanOptions{
			TraceID: harness.TraceOf(1), SpanID: harness.SpanOf(n), ParentSpanID: parent, Name: name,
			Start: harness.Nano(at, start), End: harness.Nano(at, end), Status: map[string]any{"code": 1},
			Attributes: append([]harness.KeyValue{harness.Attribute("openinference.span.kind", kind)}, attrs...),
		})
	}
	spans := []harness.OTLPSpan{span(1, "", "root", rootKind, 0, 900, rootAttrs)}
	for i, attrs := range calls {
		spans = append(spans, span(i+2, harness.SpanOf(1), "ChatOpenAI", "LLM", 100*(i+1), 100*(i+1)+50, attrs))
	}
	harness.IngestOK(t, f.s, tenant.Secret, harness.ExportRequest(harness.ExportOptions{Spans: spans}))
	cred := harness.Credential{Cookie: cookie}
	turn := harness.Only(t, harness.TraceTurns[fxTurn](t, f.s, cred, tenant, harness.TraceOf(1)), "turn")
	return ruleTurn{f: f, tenant: tenant, cred: cred, traceID: harness.TraceOf(1), ref: turn.Ref}
}

// assertTurnText checks the same question and answer in Detail, the chat, the questions list and for the judge (AC 10).
func (r ruleTurn) assertTurnText(t *testing.T, question, answer string, banned ...string) {
	t.Helper()
	harness.Equal(t, "answer in Detail", textOf(r.detail(t, false).Answer), answer)
	harness.Equal(t, "answer in the chat", r.chat(t).Answer.text(), answer)
	sent := r.assertQuestion(t, question, banned...)
	harness.Equal(t, "answer of the judge", sent.answers, []string{answer})
}

// indexedCall are the indexed OpenInference rows of a model call: input messages as (role, content) and one answer.
func indexedCall(answer string, input ...[2]string) []harness.KeyValue {
	attrs := indexedForm("", openInferenceKeys, input...).attrs
	return append(attrs, harness.Attribute("llm.output_messages.0.message.role", "assistant"),
		harness.Attribute("llm.output_messages.0.message.content", answer))
}

func ioAttrs(input, output string) []harness.KeyValue {
	return []harness.KeyValue{harness.Attribute("input.value", input), harness.Attribute("output.value", output)}
}

// rootRule is AC 1, decision 1 (the intermediate root rule).
func (f *dialectSuite) rootRule(t *testing.T) {
	const template = "Context: letters. Query: What is X?"
	call := indexedCall(modelA, [2]string{"user", personQ})
	templated := indexedCall("Answer from the template", [2]string{"user", template})
	for _, tc := range []struct {
		name             string
		root             []harness.KeyValue
		calls            []harness.KeyValue
		question, answer string
	}{
		{"LangGraph-like object root yields to the model call", ioAttrs(`{"args":[{"messages":[]}],"kwargs":{}}`, `{"state":{"done":true}}`), call, personQ, modelA},
		{"a list root yields to the model call", ioAttrs(`["a","b"]`, `["c"]`), call, personQ, modelA},
		{"a JSON null root yields to the model call (rule 15)", ioAttrs(`null`, `null`), call, personQ, modelA},
		{"a number root is plain text and wins (rule 15)", ioAttrs(`42`, `43`), templated, "42", "43"},
		{"a boolean root is plain text and wins (rule 15)", ioAttrs(`true`, `false`), templated, "true", "false"},
		{"a plain-text RAG root wins over the template of the model call", ioAttrs(personQ, modelA), templated, personQ, modelA},
		{"a JSON string literal root wins", ioAttrs(`"`+personQ+`"`, `"`+modelA+`"`), templated, personQ, modelA},
		{"a documented side of a root that is no model call yields to the model call (QA-01)", []harness.KeyValue{
			harness.Attribute("gen_ai.input.messages", `[{"role":"user","parts":[{"type":"text","content":"ROOTQUESTION"}]}]`),
			harness.Attribute("gen_ai.output.messages", `[{"role":"assistant","parts":[{"type":"text","content":"ROOTANSWER"}]}]`),
		}, call, personQ, modelA},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f.llmTurn(t, "CHAIN", tc.root, tc.calls).assertTurnText(t, tc.question, tc.answer)
		})
	}
	t.Run("input of the first model call, output of the last", func(t *testing.T) {
		f.llmTurn(t, "CHAIN", nil, indexedCall("Thinking about it", [2]string{"user", personQ}),
			indexedCall(modelA, [2]string{"user", "Later prompt"})).assertTurnText(t, personQ, modelA)
	})
}

// sdkDumps is AC 2 and decision 2: only OpenAI and Anthropic dumps are read in input.value and output.value.
func (f *dialectSuite) sdkDumps(t *testing.T) {
	const openaiRequest = `{"model":"gpt-4o","messages":[{"role":"system","content":"Be brief."},{"role":"user","content":"What is X?"}]}`
	const completion = `{"id":"chatcmpl-1","object":"chat.completion","model":"gpt-4o","choices":[{"index":0,"message":{"role":"assistant","content":"X is a letter."},"finish_reason":"stop"}]}`
	const responses = `{"id":"resp_1","object":"response","model":"gpt-4o","output":[{"type":"message","role":"assistant","content":[{"type":"output_text","text":"X is a letter.","annotations":[]}]}]}`
	const anthropicRequest = `{"model":"claude","max_tokens":64,"system":"Be brief.","messages":[{"role":"user","content":"What is X?"}]}`
	const anthropicResponse = `{"id":"msg_1","type":"message","role":"assistant","model":"claude","content":[{"type":"text","text":"X is a letter."}],"stop_reason":"end_turn"}`
	for _, tc := range []struct{ name, input, output string }{
		{"OpenAI chat request and chat.completion", openaiRequest, completion},
		{"OpenAI Responses response", openaiRequest, responses},
		{"Anthropic Messages request and response", anthropicRequest, anthropicResponse},
	} {
		t.Run("read: "+tc.name, func(t *testing.T) {
			f.recentTurn(t, ioAttrs(tc.input, tc.output), nil).assertTurnText(t, personQ, modelA)
		})
	}
	for _, tc := range []struct{ name, key, stored string }{
		{"LlamaIndex AgentOutput", "output.value", `{"response":{"role":"assistant","blocks":[{"block_type":"text","text":"X"}]},"tool_calls":[],"current_agent_name":"a"}`},
		{"LlamaIndex ChatResponse", "output.value", `{"message":{"role":"assistant","blocks":[{"block_type":"text","text":"X"}]},"raw":null,"delta":null}`},
		{"LangGraph state", "output.value", `{"messages":[{"type":"human","content":"Q","additional_kwargs":{}},{"type":"ai","content":"X","additional_kwargs":{}}]}`},
		{"Gemini candidates", "output.value", `{"candidates":[{"content":{"role":"model","parts":[{"text":"X"}]}}]}`},
		{"LangChain LLMResult", "output.value", `{"generations":[[{"text":"X"}]],"type":"LLMResult"}`},
		{"LlamaIndex message list", "input.value", `[{"role":"user","additional_kwargs":{},"blocks":[{"block_type":"text","text":"Q"}]}]`},
		{"LangChain constructor list", "input.value", `[[{"lc":1,"type":"constructor","id":["langchain","schema","messages","HumanMessage"],"kwargs":{"content":"Q","type":"human"}}]]`},
		{"LangChain dumped list", "input.value", `[{"type":"human","content":"Q","additional_kwargs":{}}]`},
		{"a request object in an output key", "output.value", openaiRequest},
		{"a response object in an input key", "input.value", completion},
	} {
		t.Run("as stored: "+tc.name, func(t *testing.T) {
			question, answer := personQ, modelA
			if tc.key == "input.value" {
				question = tc.stored
			} else {
				answer = tc.stored
			}
			f.recentTurn(t, ioAttrs(question, answer), nil).assertTurnText(t, question, answer)
		})
	}
}

// bareLists is decisions 11 (OpenAI and Anthropic lists), 12 (OTel GenAI lists) and QA-02 (OpenAI Responses items) in
// generic keys.
func (f *dialectSuite) bareLists(t *testing.T) {
	for _, tc := range []struct{ name, input, output string }{
		{
			"OpenAI (decision 11)",
			`[{"role":"system","content":"Be brief."},{"role":"user","content":"What is X?"},{"role":"assistant","content":null,"tool_calls":[{"id":"c1","type":"function","function":{"name":"f","arguments":"{}"}}]},{"role":"tool","tool_call_id":"c1","content":"x"}]`,
			`[{"role":"assistant","content":"X is a letter."}]`,
		},
		{
			"OpenAI Responses items (QA-02)",
			// calls, call results and reasoning are items with no message text
			`[{"type":"function_call","call_id":"c1","name":"f","arguments":"{}"},` +
				`{"type":"function_call_output","call_id":"c1","output":"CALLRESULT"},` +
				`{"type":"reasoning","id":"rs1","summary":[{"type":"summary_text","text":"REASONING"}]},` +
				`{"type":"message","role":"user","content":[{"type":"input_text","text":"What is X?"}]}]`,
			`[{"role":"assistant","content":"X is a letter."}]`,
		},
		{
			"Anthropic (decision 11)",
			`[{"role":"user","content":[{"type":"text","text":"What is X?"}]},{"role":"assistant","content":[{"type":"tool_use","id":"t1","name":"f","input":{}}]},{"role":"user","content":[{"type":"tool_result","tool_use_id":"t1","content":"x"}]}]`,
			`[{"role":"assistant","content":[{"type":"text","text":"X is a letter."}]}]`,
		},
		{
			"OTel GenAI (decision 12)",
			`[{"role":"system","parts":[{"type":"text","content":"Be brief."}]},{"role":"user","parts":[{"type":"text","content":"What is X?"}]}]`,
			`[{"role":"assistant","parts":[{"type":"text","content":"X is a letter."}],"finish_reason":"stop"}]`,
		},
	} {
		for _, keys := range [][2]string{{"input.value", "output.value"}, {"mlflow.spanInputs", "mlflow.spanOutputs"}} {
			t.Run(tc.name+" in "+keys[0], func(t *testing.T) {
				f.recentTurn(t, []harness.KeyValue{harness.Attribute(keys[0], tc.input), harness.Attribute(keys[1], tc.output)}, nil).
					assertTurnText(t, personQ, modelA)
			})
		}
	}
}

// answeredAndPrefill is AC 4 and decisions 4 and 9: an input that ends with a model text and no calls is answered.
func (f *dialectSuite) answeredAndPrefill(t *testing.T) {
	asks := `{"role":"user","content":"` + earlierQuestion + `"}`
	forms := []inputForm{
		attributeForm("AC 4 a text reply answers the question (GenAI)", "gen_ai.input.messages",
			`[{"role":"user","parts":[{"type":"text","content":"OLDQ"}]},{"role":"assistant","parts":[{"type":"text","content":"answer"}]}]`),
		attributeForm("AC 4 a text reply answers the question (bare OpenAI list)", "input.value",
			`[`+asks+`,{"role":"assistant","content":"answer"}]`),
		attributeForm("decision 9 Anthropic prefill in a request", "input.value",
			`{"model":"claude","max_tokens":64,"messages":[`+asks+`,{"role":"assistant","content":"{"}]}`),
		indexedForm("decision 9 prefill in indexed messages", openInferenceKeys, [2]string{"user", earlierQuestion}, [2]string{"assistant", "{"}),
	}
	f.eachForm(t, forms, func(t *testing.T, r ruleTurn) { r.assertNotFound(t, reasonAnswered) })
}

// assistantEventIsHistory is AC 5 and decisions 5 and 10.
func (f *dialectSuite) assistantEventIsHistory(t *testing.T) {
	t.Run("AC 5 an input ending in an assistant event is answered", func(t *testing.T) {
		f.recentTurn(t, nil, []any{
			eventAt("gen_ai.user.message", 1, harness.Attribute("content", earlierQuestion)),
			eventAt("gen_ai.assistant.message", 2, harness.Attribute("content", "OLDA")),
			eventAt("gen_ai.choice", 3, harness.Attribute("message", modelA)),
		}).assertNotFound(t, reasonAnswered)
	})
	t.Run("decision 10 assistant events only: the raw input has the question", func(t *testing.T) {
		f.recentTurn(t, []harness.KeyValue{harness.Attribute("input.value", personQ)}, []any{
			eventAt("gen_ai.assistant.message", 1, harness.Attribute("content", "OLD")),
			eventAt("gen_ai.choice", 2, harness.Attribute("message", modelA)),
		}).assertTurnText(t, personQ, modelA, "OLD")
	})
	t.Run("decision 10 a documented input with only a system message yields to the raw input", func(t *testing.T) {
		f.recentTurn(t, append(ioAttrs(personQ, modelA),
			harness.Attribute("gen_ai.input.messages", `[{"role":"system","parts":[{"type":"text","content":"Be brief."}]}]`)), nil).
			assertTurnText(t, personQ, modelA)
	})
}

// choicesAreJoined is AC 6, decision 6 and rule 17: several choices show joined, in index order whatever the order of arrival.
func (f *dialectSuite) choicesAreJoined(t *testing.T) {
	const want = "Choice zero\nChoice one"
	choice := func(ms, index int, text string) any {
		return eventAt("gen_ai.choice", ms, harness.Attribute("index", index), harness.Attribute("message", text))
	}
	t.Run("events sent out of index order", func(t *testing.T) {
		f.recentTurn(t, []harness.KeyValue{harness.Attribute("input.value", personQ)},
			[]any{choice(1, 1, "Choice one"), choice(2, 0, "Choice zero")}).assertTurnText(t, personQ, want)
	})
	t.Run("chat.completion with two choices out of index order", func(t *testing.T) {
		f.recentTurn(t, ioAttrs(personQ, `{"id":"c","object":"chat.completion","model":"m","choices":[`+
			`{"index":1,"message":{"role":"assistant","content":"Choice one"},"finish_reason":"stop"},`+
			`{"index":0,"message":{"role":"assistant","content":"Choice zero"},"finish_reason":"stop"}]}`), nil).
			assertTurnText(t, personQ, want)
	})
}

// openInference07 is AC 7 and decision 7: indexed rows with no role anywhere give way to the raw values.
func (f *dialectSuite) openInference07(t *testing.T) {
	f.recentTurn(t, append(ioAttrs(personQ, modelA),
		harness.Attribute("llm.input_messages.0.message.content", "Indexed system"),
		harness.Attribute("llm.input_messages.1.message.content", "Indexed user"),
		harness.Attribute("llm.output_messages.0.message.content", "Indexed answer")), nil).
		assertTurnText(t, personQ, modelA, "Indexed system", "Indexed user", "Indexed answer")
}

// thinkingOfEveryCall is AC 8 and decision 8: the reasoning of every own model call, in start order, each once.
func (f *dialectSuite) thinkingOfEveryCall(t *testing.T) {
	thoughts := []string{"First thought.", "Second thought.", "Third thought."}
	var calls [][]harness.KeyValue
	for i, thought := range thoughts {
		calls = append(calls, []harness.KeyValue{
			harness.Attribute("gen_ai.input.messages", `[{"role":"user","parts":[{"type":"text","content":"`+personQ+`"}]}]`),
			harness.Attribute("gen_ai.output.messages", fmt.Sprintf(
				`[{"role":"assistant","parts":[{"type":"reasoning","content":%q},{"type":"text","content":"Step %d"}]}]`, thought, i)),
		})
	}
	r := f.llmTurn(t, "AGENT", nil, calls...)
	detail, chat := r.detail(t, false), r.chat(t)
	harness.Equal(t, "answer in Detail", textOf(detail.Answer), "Step 2")
	for where, got := range map[string]string{"Detail": textOf(detail.Thinking), "the chat": chat.Thinking.text()} {
		last := -1
		for _, thought := range thoughts {
			at := strings.Index(got, thought)
			if strings.Count(got, thought) != 1 || at < last {
				t.Errorf("AC 8 thinking in %s must hold each reasoning once, in start order: %q", where, got)
			}
			last = at
		}
	}
}

// thinkingOfTheRootToo is AC 8 and decision 8: the reasoning of the root joins that of the model calls, in start order (the
// root starts first), each once.
func (f *dialectSuite) thinkingOfTheRootToo(t *testing.T) {
	const rootThought, callThought = "Root thought.", "Call thought."
	reasoned := func(thought, text string) harness.KeyValue {
		return harness.Attribute("gen_ai.output.messages", fmt.Sprintf(
			`[{"role":"assistant","parts":[{"type":"reasoning","content":%q},{"type":"text","content":%q}]}]`, thought, text))
	}
	call := []harness.KeyValue{
		harness.Attribute("gen_ai.input.messages", `[{"role":"user","parts":[{"type":"text","content":"`+personQ+`"}]}]`),
		reasoned(callThought, modelA),
	}
	for _, tc := range []struct {
		name string
		root []harness.KeyValue
	}{
		{"ai.response.reasoning on the root", append(ioAttrs(personQ, modelA), harness.Attribute("ai.response.reasoning", rootThought))},
		{"a root output with reasoning", []harness.KeyValue{harness.Attribute("input.value", personQ), reasoned(rootThought, modelA)}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := f.llmTurn(t, "AGENT", tc.root, call)
			detail, chat := r.detail(t, false), r.chat(t)
			harness.Equal(t, "answer in Detail", textOf(detail.Answer), modelA)
			for where, got := range map[string]string{"Detail": textOf(detail.Thinking), "the chat": chat.Thinking.text()} {
				first, second := strings.Index(got, rootThought), strings.Index(got, callThought)
				if strings.Count(got, rootThought) != 1 || strings.Count(got, callThought) != 1 || first > second {
					t.Errorf("AC 8 thinking in %s must hold the root and then the model call, each once: %q", where, got)
				}
			}
		})
	}
}

// undocumentedReasoningIsNotRead is rule 13: reasoning_details and additional_kwargs inside a GenAI value are not read.
func (f *dialectSuite) undocumentedReasoningIsNotRead(t *testing.T) {
	const hidden = "HIDDENTHOUGHT"
	for _, tc := range []struct{ name, field string }{
		{"reasoning_details", `"reasoning_details":[{"type":"reasoning.text","text":"` + hidden + `"}]`},
		{"additional_kwargs", `"additional_kwargs":{"reasoning_content":"` + hidden + `","reasoning":"` + hidden + `"}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := f.recentTurn(t, []harness.KeyValue{
				harness.Attribute("input.value", personQ),
				harness.Attribute("gen_ai.output.messages", `[{"role":"assistant",`+tc.field+`,"parts":[{"type":"text","content":"`+modelA+`"}]}]`),
			}, nil)
			harness.Equal(t, "thinking in Detail", textOf(r.detail(t, false).Thinking), "")
			harness.Equal(t, "thinking in the chat", r.chat(t).Thinking.text(), "")
			r.assertTurnText(t, personQ, modelA, hidden)
		})
	}
}

// spanOverTheRowCapKeepsTheNewest is AC 7, decision 7 and QA-03: a span with more texts than the row cap keeps its output
// and its newest input messages with their roles, and the oldest go. The question is the newest person message kept,
// never the raw input.value.
func (f *dialectSuite) spanOverTheRowCapKeepsTheNewest(t *testing.T) {
	// one content and one role row each, plus input.value and output.value, are about twice the rows of a span
	const count = 253
	const newest = "Indexed 252"
	var attrs []harness.KeyValue
	for i := range count {
		attrs = append(attrs, harness.Attribute(fmt.Sprintf(openInferenceKeys, i, "content"), fmt.Sprintf("Indexed %d", i)))
	}
	for i := range count {
		attrs = append(attrs, harness.Attribute(fmt.Sprintf(openInferenceKeys, i, "role"), "user"))
	}
	r := f.recentTurn(t, append(attrs, ioAttrs("RAWQUESTION", modelA)...), nil)
	// SQL on purpose, to prove the premise: no read of the API says which rows a span has
	harness.Equal(t, "role rows of the newest and of the oldest message", harness.One[[]int](t, `select array[
		count(*) filter (where key = 'llm.input_messages.252.message.role'),
		count(*) filter (where key = 'llm.input_messages.0.message.role')]::int[]
		from span_text where environment_id = $1`, r.tenant.EnvironmentID), []int{1, 0})
	r.assertQuestionState(t, "stored")
	r.assertTurnText(t, newest, modelA, "RAWQUESTION")
}

// structuredOutputByToolCall is QA-01 with the owner decision on structured output: when the last own model call only
// called a tool and the turn span has its own output.value, that value is the answer, and the judge evaluates the turn.
func (f *dialectSuite) structuredOutputByToolCall(t *testing.T) {
	call := []harness.KeyValue{
		harness.Attribute("gen_ai.input.messages", `[{"role":"user","parts":[{"type":"text","content":"`+personQ+`"}]}]`),
		harness.Attribute("gen_ai.output.messages",
			`[{"role":"assistant","parts":[{"type":"tool_call","id":"t1","name":"final_result","arguments":{}}],"finish_reason":"tool_call"}]`),
	}
	// none of these is a message dump, though they share a key name with one
	for _, tc := range []struct{ name, result string }{
		{"a plain object", `{"letter":"X","position":24}`},
		{"an object with type and data", `{"type":"invoice","data":{"total":12}}`},
		{"an object with text and blocks", `{"text":"Done","blocks":[{"type":"section"}]}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := f.llmTurn(t, "CHAIN", []harness.KeyValue{harness.Attribute("output.value", tc.result)}, call)
			got := r.mcpText(t).Answer
			harness.Equal(t, "QA-01 reason and text of the answer in MCP getTurnText",
				[2]string{deref(got.Reason), deref(got.Text)}, [2]string{"<absent>", tc.result})
			r.assertTurnText(t, personQ, tc.result)
		})
	}
}

// answerWithOnlyToolCalls is QA-01: a step whose own model call only called tools, with no output of its own that reads
// as an answer, has no answer, and every surface says why with the reason tool_calls_only; the judge skips it with
// no_question. A message dump that the reader does not read is no such output.
func (f *dialectSuite) answerWithOnlyToolCalls(t *testing.T) {
	const dump = `{"messages":[{"type":"ai","data":{"content":"","type":"ai",` +
		`"tool_calls":[{"name":"get_weather","args":{},"id":"t1","type":"tool_call"}]}}]}`
	genai := []harness.KeyValue{
		harness.Attribute("gen_ai.input.messages", `[{"role":"user","parts":[{"type":"text","content":"`+personQ+`"}]}]`),
		harness.Attribute("gen_ai.output.messages",
			`[{"role":"assistant","parts":[{"type":"tool_call","id":"t1","name":"get_weather","arguments":{}}],"finish_reason":"tool_call"}]`),
	}
	// one message object alone, with no list around it
	const lcMessage = `{"lc":1,"type":"constructor","id":["langchain","schema","messages","AIMessage"],` +
		`"kwargs":{"content":"","tool_calls":[]}}`
	const dataMessage = `{"type":"ai","data":{"content":""}}`
	indexed := append(indexedForm("", openInferenceKeys, [2]string{"user", personQ}).attrs,
		harness.Attribute("llm.output_messages.0.message.role", "assistant"),
		harness.Attribute("llm.output_messages.0.message.tool_calls.0.tool_call.id", "t1"),
		harness.Attribute("llm.output_messages.0.message.tool_calls.0.tool_call.function.name", "get_weather"),
		harness.Attribute("llm.output_messages.0.message.tool_calls.0.tool_call.function.arguments", "{}"))
	for _, tc := range []struct {
		name       string
		root, call []harness.KeyValue
	}{
		{"nothing else on the turn span", nil, genai},
		{"a LangChain message dump in the turn span output", []harness.KeyValue{harness.Attribute("output.value", dump)}, genai},
		{"a lone LangChain constructor message", []harness.KeyValue{harness.Attribute("output.value", lcMessage)}, genai},
		{"a lone message with a LangChain type and data", []harness.KeyValue{harness.Attribute("output.value", dataMessage)}, genai},
		{"indexed OpenInference output with only a tool call", nil, indexed},
	} {
		t.Run(tc.name, func(t *testing.T) { f.llmTurn(t, "CHAIN", tc.root, tc.call).assertToolCallsOnly(t, personQ) })
	}
}

// assertToolCallsOnly checks the question of the turn and an answer that is not_found with tool_calls_only in Detail, the
// chat and MCP, and a judge that skips the turn with no_question.
func (r ruleTurn) assertToolCallsOnly(t *testing.T, question string) {
	t.Helper()
	chat := read[struct {
		Turns []struct{ Question, Answer foundValue }
	}](t, r, "/chat?traceId="+r.traceID).Turns
	turn := harness.Only(t, chat, "chat turn")
	harness.Equal(t, "question in Detail", textOf(r.detail(t, false).Prompt), question)
	harness.Equal(t, "question in the chat", deref(turn.Question.Text), question)
	for where, got := range map[string]foundValue{
		"Detail":          read[struct{ Answer foundValue }](t, r, "/turns/"+r.ref+"/text").Answer,
		"the chat":        turn.Answer,
		"MCP getTurnText": r.mcpText(t).Answer,
	} {
		harness.Equal(t, "QA-01 state, reason and text of the answer in "+where,
			[3]string{got.State, deref(got.Reason), deref(got.Text)}, [3]string{stateNotFound, reasonToolCallsOnly, ""})
	}
	r.assertJudgeSkips(t, "no_question")
}

// choiceOrderMovesNoOtherEvent is rule 17 with decision 5: ordering the choices leaves an assistant event between them as
// history: it is never part of the answer.
func (f *dialectSuite) choiceOrderMovesNoOtherEvent(t *testing.T) {
	const want, middle = "Choice zero\nChoice one", "MIDDLEHISTORY"
	events := []any{
		eventAt("gen_ai.choice", 2, harness.Attribute("index", 1), harness.Attribute("message", "Choice one")),
		eventAt("gen_ai.assistant.message", 3, harness.Attribute("content", middle)),
		eventAt("gen_ai.choice", 4, harness.Attribute("index", 0), harness.Attribute("message", "Choice zero")),
	}
	t.Run("the raw input has the question", func(t *testing.T) {
		f.recentTurn(t, []harness.KeyValue{harness.Attribute("input.value", personQ)}, events).assertTurnText(t, personQ, want, middle)
	})
	t.Run("the input events end in the assistant message: answered", func(t *testing.T) {
		r := f.recentTurn(t, nil, append([]any{eventAt("gen_ai.user.message", 1, harness.Attribute("content", earlierQuestion))}, events...))
		harness.Equal(t, "answer in Detail", textOf(r.detail(t, false).Answer), want)
		harness.Equal(t, "answer in the chat", r.chat(t).Answer.text(), want)
		r.assertNotFound(t, reasonAnswered)
	})
}

// pendingToolCall is AC 9 (QA-R3): an input ending with one model message with text and a call, with no result yet, keeps
// the question in every indexed and documented format.
func (f *dialectSuite) pendingToolCall(t *testing.T) {
	const question, reply = "Q with a pending call", "Let me check"
	messages := [][2]string{{"user", earlierQuestion}, {"assistant", "OLDA"}, {"user", question}, {"assistant", reply}}
	openInference := indexedForm("OpenInference tool_calls rows", openInferenceKeys, messages...)
	openInference.attrs = append(openInference.attrs,
		harness.Attribute("llm.input_messages.3.message.tool_calls.0.tool_call.id", "t1"),
		harness.Attribute("llm.input_messages.3.message.tool_calls.0.tool_call.function.name", "get_weather"),
		harness.Attribute("llm.input_messages.3.message.tool_calls.0.tool_call.function.arguments", "{}"))
	openLLMetry := indexedForm("OpenLLMetry tool_calls rows", openLLMetryKeys, messages...)
	openLLMetry.attrs = append(openLLMetry.attrs, harness.Attribute("gen_ai.prompt.3.tool_calls.0.name", "get_weather"),
		harness.Attribute("gen_ai.prompt.3.tool_calls.0.id", "t1"), harness.Attribute("gen_ai.prompt.3.tool_calls.0.arguments", "{}"))
	genai := genaiForm("GenAI tool_call part", `{"role":"user","parts":[{"type":"text","content":"`+question+`"}]},`+
		`{"role":"assistant","parts":[{"type":"text","content":"`+reply+`"},{"type":"tool_call","name":"get_weather","id":"t1","arguments":{}}]}`)
	f.eachForm(t, []inputForm{openInference, openLLMetry, genai}, func(t *testing.T, r ruleTurn) { r.assertStoredQuestion(t, question) })
}

// bedrockBlockIsReadWhole is AC 9: a Bedrock ContentBlock list in indexed content reads as a message, the whole block, so
// its text is the question on every surface, never the earlier one.
func (f *dialectSuite) bedrockBlockIsReadWhole(t *testing.T) {
	const content = `[{"text":"QBEDROCK"},{"toolResult":{"toolUseId":"t1","status":"success","content":[{"text":"TOOLRESULT"}]}}]`
	messages := [][2]string{{"user", earlierQuestion}, {"assistant", `[{"toolUse":{"toolUseId":"t1","name":"f","input":{}}}]`}, {"user", content}}
	f.eachForm(t, []inputForm{
		indexedForm("gen_ai.prompt", openLLMetryKeys, messages...),
		indexedForm("OpenInference indexed", openInferenceKeys, messages...),
	}, func(t *testing.T, r ruleTurn) { r.assertStoredQuestion(t, "QBEDROCK") })
}

// valueSizes is the received and kept sizes of a value ("prompt" or "thinking") of the turn text.
func valueSizes(t *testing.T, r ruleTurn, value string, original bool) string {
	t.Helper()
	url := r.tenant.API() + "/turns/" + r.ref + "/text"
	if original {
		url += "?original=true"
	}
	got := harness.OK[struct {
		Prompt, Thinking struct{ Bytes, KeptBytes *int }
	}](t, harness.Get(t, r.f.s, r.cred, url))
	sizes := got.Prompt
	if value == "thinking" {
		sizes = got.Thinking
	}
	show := func(n *int) string {
		if n == nil {
			return "none"
		}
		return fmt.Sprint(*n)
	}
	return "received " + show(sizes.Bytes) + ", kept " + show(sizes.KeptBytes)
}

// assertCutSizes checks that the normal view of a cut value says both sizes, the same as "Show original".
func assertCutSizes(t *testing.T, r ruleTurn, value string) {
	t.Helper()
	shown := valueSizes(t, r, value, false)
	if strings.Contains(shown, "none") {
		t.Errorf("rule 16 the cut %s must say its received and kept sizes: %s", value, shown)
	}
	harness.Equal(t, "rule 16 sizes of "+value+", shown and original", shown, valueSizes(t, r, value, true))
}

// sizesComeFromOnePlace is AC 11 and rule 16 (QA-S1, QA-S2): the received and kept sizes of the question are the same with
// and without "Show original", and the normal view of a cut value says its kept size.
func (f *dialectSuite) sizesComeFromOnePlace(t *testing.T) {
	long := longText("LONG", 70_000)
	t.Run("QA-S1 question not known because of a real cut", func(t *testing.T) {
		list := `[{"role":"user","parts":[{"type":"text","content":"OLDQ"}]},{"role":"user","parts":[{"type":"text","content":"` + long + `"}]}]`
		r := f.oldTurn(t, append(ioAttrs("x", replied), harness.Attribute("gen_ai.input.messages", list)), nil)
		r.assertPromptSize(t, true)
		harness.Equal(t, "AC 11 sizes, shown and original", valueSizes(t, r, "prompt", false), valueSizes(t, r, "prompt", true))
	})
	t.Run("a cut value with no person message", func(t *testing.T) {
		list := `[{"role":"system","parts":[{"type":"text","content":"Be brief."}]},{"role":"assistant","parts":[{"type":"text","content":"` + long + `"}]}]`
		r := f.oldTurn(t, []harness.KeyValue{harness.Attribute("gen_ai.input.messages", list), harness.Attribute("output.value", replied)}, nil)
		r.assertNotFound(t, reasonCutBefore)
		assertCutSizes(t, r, "prompt")
	})
	t.Run("cut thinking", func(t *testing.T) {
		output := `[{"role":"assistant","parts":[{"type":"reasoning","content":"` + long + `"},{"type":"text","content":"A"}]}]`
		r := f.oldTurn(t, []harness.KeyValue{harness.Attribute("input.value", personQ), harness.Attribute("gen_ai.output.messages", output)}, nil)
		assertCutSizes(t, r, "thinking")
		// AC 12 and design A step 5: the head of a string that was cut is kept
		if got := r.detail(t, false).Thinking; !strings.HasPrefix(textOf(got), "LONG") {
			t.Errorf("AC 12 the thinking must be the start of the cut reasoning: state %q, %.60q", got.State, textOf(got))
		}
	})
	t.Run("QA-S2 question whole, another long message cut", func(t *testing.T) {
		form := indexedForm("", openInferenceKeys, [2]string{"system", long}, [2]string{"user", personQ})
		r := f.oldTurn(t, append(form.attrs, harness.Attribute("output.value", replied)), nil)
		r.assertQuestionState(t, "stored")
		harness.Equal(t, "question in Detail", textOf(r.detail(t, false).Prompt), personQ)
		harness.Equal(t, "AC 11 sizes, shown and original", valueSizes(t, r, "prompt", false), valueSizes(t, r, "prompt", true))
	})
}

// langGraphWithOpenInference is AC 14: LangChain traced with OpenInference shows the clean indexed texts, never the JSON.
func (f *dialectSuite) langGraphWithOpenInference(t *testing.T) {
	t.Run("small dump", func(t *testing.T) { f.langGraphTurn(t, "Be brief.") })
	// the LangChain dump of the model call is about 1 MiB: the questions list still shows the last user message
	t.Run("1 MiB dump in input.value", func(t *testing.T) { f.langGraphTurn(t, strings.Repeat("Long system prompt. ", 1<<20/20)) })
}

// langGraphTurn is the turn of AC 14 with the system prompt given inside the LangChain dump of the model call.
func (f *dialectSuite) langGraphTurn(t *testing.T, system string) {
	t.Helper()
	const question, answer = "And what is Y?", "Y is the next letter."
	root := ioAttrs(`{"messages":[{"role":"user","content":"`+question+`"}]}`,
		`{"messages":[{"type":"human","content":"`+question+`"},{"type":"ai","content":"`+answer+`"}]}`)
	call := append(indexedCall(answer, [2]string{"system", "Be brief."}, [2]string{"user", earlierQuestion},
		[2]string{"assistant", "OLDA"}, [2]string{"user", question}),
		ioAttrs(`{"messages":[[{"lc":1,"type":"constructor","id":["langchain","schema","messages","SystemMessage"],"kwargs":{"content":"`+system+`","type":"system"}},{"lc":1,"type":"constructor","id":["langchain","schema","messages","HumanMessage"],"kwargs":{"content":"`+question+`","type":"human"}}]]}`,
			`{"generations":[[{"text":"`+answer+`"}]]}`)...)
	f.llmTurn(t, "CHAIN", root, call).assertTurnText(t, question, answer, "OLDA", `"lc"`, `"generations"`)
}

// canonicalRules runs the cases of the canonical reader, part of TestTurnTextRules.
func (f *dialectSuite) canonicalRules(t *testing.T) {
	t.Run("canonical AC-1 root rule (decision 1)", f.rootRule)
	t.Run("canonical AC-2 SDK dumps (decision 2)", f.sdkDumps)
	t.Run("canonical bare message lists (decisions 11, 12)", f.bareLists)
	t.Run("canonical AC-4 answered and prefill (decisions 4, 9)", f.answeredAndPrefill)
	t.Run("canonical AC-5 assistant events are history (decisions 5, 10)", f.assistantEventIsHistory)
	t.Run("canonical QA-01 a model call that only called tools", f.answerWithOnlyToolCalls)
	t.Run("canonical QA-01 the turn span output answers when the model only called a tool", f.structuredOutputByToolCall)
	t.Run("canonical AC-6 choices are joined (decision 6)", f.choicesAreJoined)
	t.Run("canonical AC-7 OpenInference 0.7 shows raw (decision 7)", f.openInference07)
	t.Run("canonical AC-8 thinking of every model call (decision 8)", f.thinkingOfEveryCall)
	t.Run("canonical AC-8 thinking of the root too (decision 8)", f.thinkingOfTheRootToo)
	t.Run("canonical rule 13 undocumented reasoning fields are not read", f.undocumentedReasoningIsNotRead)
	t.Run("canonical AC-7 the row cap keeps the newest messages (QA-03)", f.spanOverTheRowCapKeepsTheNewest)
	t.Run("canonical rule 17 the choice order moves no other event", f.choiceOrderMovesNoOtherEvent)
	t.Run("canonical AC-9 QA-R3 a pending tool call keeps the question", f.pendingToolCall)
	t.Run("canonical AC-9 Bedrock ContentBlock read whole", f.bedrockBlockIsReadWhole)
	t.Run("canonical AC-11 sizes from one place", f.sizesComeFromOnePlace)
	t.Run("canonical AC-14 LangGraph with OpenInference", f.langGraphWithOpenInference)
}
