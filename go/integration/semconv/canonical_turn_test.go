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
		{"a documented side of the root comes first", []harness.KeyValue{
			harness.Attribute("gen_ai.input.messages", `[{"role":"user","parts":[{"type":"text","content":"`+personQ+`"}]}]`),
			harness.Attribute("gen_ai.output.messages", `[{"role":"assistant","parts":[{"type":"text","content":"`+modelA+`"}]}]`),
		}, templated, personQ, modelA},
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

// bareLists is decisions 11 (OpenAI and Anthropic lists) and 12 (OTel GenAI lists) in generic keys.
func (f *dialectSuite) bareLists(t *testing.T) {
	for _, tc := range []struct{ name, input, output string }{
		{
			"OpenAI (decision 11)",
			`[{"role":"system","content":"Be brief."},{"role":"user","content":"What is X?"},{"role":"assistant","content":null,"tool_calls":[{"id":"c1","type":"function","function":{"name":"f","arguments":"{}"}}]},{"role":"tool","tool_call_id":"c1","content":"x"}]`,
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
	f.eachForm(t, forms, func(t *testing.T, r ruleTurn) { r.assertNoQuestion(t, "truncated", "text_cut") })
}

// assistantEventIsHistory is AC 5 and decisions 5 and 10.
func (f *dialectSuite) assistantEventIsHistory(t *testing.T) {
	t.Run("AC 5 an input ending in an assistant event is answered", func(t *testing.T) {
		f.recentTurn(t, nil, []any{
			eventAt("gen_ai.user.message", 1, harness.Attribute("content", earlierQuestion)),
			eventAt("gen_ai.assistant.message", 2, harness.Attribute("content", "OLDA")),
			eventAt("gen_ai.choice", 3, harness.Attribute("message", modelA)),
		}).assertNoQuestion(t, "truncated", "text_cut")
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

// bedrockBlockIsWholeOrNothing is AC 9: a Bedrock ContentBlock list in indexed content reads as a message, or as stored;
// never a part of it, and never the earlier question.
func (f *dialectSuite) bedrockBlockIsWholeOrNothing(t *testing.T) {
	const content = `[{"text":"QBEDROCK"},{"toolResult":{"toolUseId":"t1","status":"success","content":[{"text":"TOOLRESULT"}]}}]`
	messages := [][2]string{{"user", earlierQuestion}, {"assistant", `[{"toolUse":{"toolUseId":"t1","name":"f","input":{}}}]`}, {"user", content}}
	f.eachForm(t, []inputForm{
		indexedForm("gen_ai.prompt", openLLMetryKeys, messages...),
		indexedForm("OpenInference indexed", openInferenceKeys, messages...),
	}, func(t *testing.T, r ruleTurn) {
		for where, got := range map[string]string{"Detail": textOf(r.detail(t, false).Prompt), "the chat": r.chat(t).Question.text()} {
			if got != "QBEDROCK" && got != content {
				t.Errorf("AC 9 the question in %s must be the text of the message or the stored value: %q", where, got)
			}
		}
	})
}

// sizesComeFromOnePlace is AC 11 and rule 16 (QA-S1, QA-S2): the received and kept sizes of the question are the same with
// and without "Show original", and the normal view of a cut value says its kept size.
func (f *dialectSuite) sizesComeFromOnePlace(t *testing.T) {
	long := longText("LONG", 70_000)
	sizes := func(t *testing.T, r ruleTurn, original bool) string {
		t.Helper()
		url := r.tenant.API() + "/turns/" + r.ref + "/text"
		if original {
			url += "?original=true"
		}
		got := harness.OK[struct {
			Prompt struct{ Bytes, KeptBytes *int }
		}](t, harness.Get(t, r.f.s, r.cred, url)).Prompt
		show := func(n *int) string {
			if n == nil {
				return "none"
			}
			return fmt.Sprint(*n)
		}
		return "received " + show(got.Bytes) + ", kept " + show(got.KeptBytes)
	}
	t.Run("QA-S1 question not known because of a real cut", func(t *testing.T) {
		list := `[{"role":"user","parts":[{"type":"text","content":"OLDQ"}]},{"role":"user","parts":[{"type":"text","content":"` + long + `"}]}]`
		r := f.oldTurn(t, append(ioAttrs("x", replied), harness.Attribute("gen_ai.input.messages", list)), nil)
		r.assertPromptSize(t, true)
		harness.Equal(t, "AC 11 sizes, shown and original", sizes(t, r, false), sizes(t, r, true))
	})
	t.Run("QA-S2 question whole, another long message cut", func(t *testing.T) {
		form := indexedForm("", openInferenceKeys, [2]string{"system", long}, [2]string{"user", personQ})
		r := f.oldTurn(t, append(form.attrs, harness.Attribute("output.value", replied)), nil)
		r.assertQuestionState(t, "stored")
		harness.Equal(t, "question in Detail", textOf(r.detail(t, false).Prompt), personQ)
		harness.Equal(t, "AC 11 sizes, shown and original", sizes(t, r, false), sizes(t, r, true))
	})
}

// langGraphWithOpenInference is AC 14: LangChain traced with OpenInference shows the clean indexed texts, never the JSON.
func (f *dialectSuite) langGraphWithOpenInference(t *testing.T) {
	const question, answer = "And what is Y?", "Y is the next letter."
	root := ioAttrs(`{"messages":[{"role":"user","content":"`+question+`"}]}`,
		`{"messages":[{"type":"human","content":"`+question+`"},{"type":"ai","content":"`+answer+`"}]}`)
	call := append(indexedCall(answer, [2]string{"system", "Be brief."}, [2]string{"user", earlierQuestion},
		[2]string{"assistant", "OLDA"}, [2]string{"user", question}),
		ioAttrs(`{"messages":[[{"lc":1,"type":"constructor","id":["langchain","schema","messages","HumanMessage"],"kwargs":{"content":"`+question+`","type":"human"}}]]}`,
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
	t.Run("canonical AC-6 choices are joined (decision 6)", f.choicesAreJoined)
	t.Run("canonical AC-7 OpenInference 0.7 shows raw (decision 7)", f.openInference07)
	t.Run("canonical AC-8 thinking of every model call (decision 8)", f.thinkingOfEveryCall)
	t.Run("canonical AC-9 QA-R3 a pending tool call keeps the question", f.pendingToolCall)
	t.Run("canonical AC-9 Bedrock ContentBlock whole or nothing", f.bedrockBlockIsWholeOrNothing)
	t.Run("canonical AC-11 sizes from one place", f.sizesComeFromOnePlace)
	t.Run("canonical AC-14 LangGraph with OpenInference", f.langGraphWithOpenInference)
}
