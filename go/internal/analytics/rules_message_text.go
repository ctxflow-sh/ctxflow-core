package analytics

import (
	"slices"
	"strings"
)

// The plain text of a question or an answer that was recorded as chat messages in JSON: the last message of the person
// is the question, the text of the model is the answer and its reasoning is the thinking.
//
// There are two levels of certainty. A value is certainly messages when its attribute holds messages by definition or it
// carries a mark only a chat format writes (see isFormatMark): then keys and items that are not known are ignored.
// Without a mark, it is read as messages only when all of it has the form of a known format: the GenAI conventions
// (`parts`), the chat, responses and messages APIs, Gemini, Vercel and the frameworks that wrap them. Anything else stays
// as it came, except an answer that holds reasoning and cannot be read, which is not shown.
//
// Limit: data of an application that is only `{"messages": [...]}`, or a list of objects with a chat role and content,
// cannot be told from messages and is read as messages. Pure.

const stateNoText, stateTruncated = "no_text", "truncated"

// messageKey is whether the attribute holds messages by definition.
func messageKey(key string) bool {
	return key == "gen_ai.input.messages" || key == "gen_ai.output.messages"
}

// messageValue is a stored value read as messages.
type messageValue struct {
	messages []message
	// reasoning is true when the value holds reasoning, read or not.
	reasoning bool
	// cut is true when the value ends before its JSON does.
	cut bool
}

// readMessageValue is the messages of the value of an attribute; ok is false when it holds none. truncated says the value
// was cut when it was stored.
func readMessageValue(key, value string, truncated bool) (out messageValue, ok bool) {
	parsed, ok := decodeJSON(value, truncated)
	if !ok {
		// A value that by definition holds messages and was cut before any of them is still no text to show.
		return messageValue{cut: true}, truncated && messageKey(key)
	}
	strict := !messageKey(key) && !holds(parsed, isFormatMark)
	messages, ok := readDocument(parsed, strict)
	out = messageValue{messages: messages, cut: truncated, reasoning: holds(parsed, isReasoning)}
	return out, ok && (len(messages) > 0 || truncated)
}

// question is the text of the last message of the person; ok is false when the value stays as it is.
func (v messageValue) question() (text string, ok bool) {
	for i, m := range slices.Backward(v.messages) {
		if !m.fromPerson() {
			continue
		}
		// In a cut history, a final reply after the message shows that a later one was lost with the end.
		if v.cut && slices.ContainsFunc(v.messages[i+1:], func(r message) bool { return r.fromModel() && !r.calls && len(r.text) > 0 }) {
			return "", true
		}
		return strings.Join(m.text, "\n"), true
	}
	return "", v.cut
}

// replies is the messages of the model after the last message of the person.
func (v messageValue) replies() []message {
	var out []message
	for _, m := range v.messages {
		switch {
		case m.fromPerson():
			out = nil
		case m.fromModel():
			out = append(out, m)
		}
	}
	return out
}

// answer is what the model wrote for the person, which can be nothing; ok is false when the value stays as it is.
func (v messageValue) answer() (text string, ok bool) {
	replies := v.replies()
	var texts []string
	for _, m := range replies {
		texts = append(texts, m.text...)
	}
	return strings.Join(texts, "\n"), len(replies) > 0 || v.cut
}

// thinking is the reasoning of the model, part by part.
func (v messageValue) thinking() []string {
	var out []string
	for _, m := range v.replies() {
		out = append(out, m.thinking...)
	}
	return out
}

// readQuestion is the question in the value of an attribute: the value itself when it stays as it is.
func readQuestion(key, value string, truncated bool) string {
	if messages, ok := readMessageValue(key, value, truncated); ok {
		if text, ok := messages.question(); ok {
			return text
		}
	}
	return value
}

// readAnswer is the answer in the value of an attribute: the value itself when it stays as it is. shown is false for a
// value that holds reasoning and cannot be read: showing it would show the reasoning as the answer.
func readAnswer(key, value string, truncated bool) (text string, shown bool) {
	messages, ok := readMessageValue(key, value, truncated)
	if ok {
		if text, ok := messages.answer(); ok {
			return text, true
		}
	}
	if messages.reasoning {
		return "", false
	}
	return value, true
}

// The envelopes: the objects that hold messages, each with the keys its format has. A value that names its format with
// `object` can have any other key.
var (
	requestKeys = []string{
		"messages", "model", "system", "temperature", "top_p", "top_k", "max_tokens", "max_completion_tokens", "n", "stream",
		"stream_options", "stop", "stop_sequences", "presence_penalty", "frequency_penalty", "logit_bias", "logprobs", "top_logprobs",
		"user", "tools", "tool_choice", "parallel_tool_calls", "response_format", "seed", "reasoning_effort", "reasoning", "metadata",
		"store", "thinking", "service_tier", "modalities", "audio", "prediction",
	}
	completionKeys = []string{"choices", "id", "object", "created", "model", "usage", "system_fingerprint", "service_tier"}
	choiceKeys     = []string{"message", "index", "finish_reason", "logprobs", "content_filter_results"}
	candidatesKeys = []string{"candidates", "usageMetadata", "usage_metadata", "modelVersion", "model_version", "responseId", "response_id", "promptFeedback", "prompt_feedback", "sdk_http_response", "create_time", "automatic_function_calling_history"}
	candidateKeys  = []string{"content", "index", "finishReason", "finish_reason", "safetyRatings", "safety_ratings", "citationMetadata", "avgLogprobs", "groundingMetadata", "tokenCount"}
	contentsKeys   = []string{"contents", "model", "systemInstruction", "system_instruction", "generationConfig", "generation_config", "config", "tools", "toolConfig", "tool_config", "safetySettings", "safety_settings"}
	wrapperKeys    = []string{"message", "raw", "delta", "logprobs", "additional_kwargs"}
	agentKeys      = []string{"response", "structured_response", "current_agent_name", "raw", "tool_calls", "retry_messages"}
)

// readDocument is the messages a whole value is; ok is false when it is something else.
func readDocument(v any, strict bool) ([]message, bool) {
	switch v := v.(type) {
	case []any:
		if blocks, ok := readBlocks(v, strict); ok {
			return blocks, true
		}
		return readList(v, "", strict)
	case map[string]any:
		return readEnvelope(v, strict)
	}
	return nil, false
}

// readBlocks reads the content blocks of one reply of the model that come with no message around them. strict takes
// only the kinds of block the messages API writes; else one of them is enough.
func readBlocks(list []any, strict bool) ([]message, bool) {
	m := message{role: "assistant"}
	known := 0
	for _, item := range list {
		part, ok := item.(map[string]any)
		if !ok || part["role"] != nil || typeRole(part) != "" {
			return nil, false
		}
		switch partKind(part) {
		case "text", "thinking", "redacted_thinking", "tool_use":
			known++
		default:
			if strict {
				return nil, false
			}
		}
		if !m.addPart(part, strict) {
			return nil, false
		}
	}
	return []message{m}, known > 0
}

// readList reads a list of messages, among them the items of the responses API. role is that of an item that names none.
func readList(list []any, role string, strict bool) ([]message, bool) {
	out := []message{}
	for _, item := range list {
		o, isObject := item.(map[string]any)
		m, ok := readItem(o, role, strict)
		switch {
		case ok:
			out = append(out, m)
		// The item cut before it said what it is says nothing.
		case strict && (!isObject || !isCut(o)):
			return nil, false
		}
	}
	return out, true
}

// readItem is a message, or a reasoning or call item of the responses API.
func readItem(o map[string]any, role string, strict bool) (message, bool) {
	// A LangChain object serialized as its constructor.
	if arguments, ok := o["kwargs"].(map[string]any); ok && o["type"] == "constructor" {
		o = arguments
	}
	if o["role"] == nil {
		switch partKind(o) {
		case "reasoning":
			m := message{role: "assistant"}
			if !isCut(o) {
				m.addThinkingPart(o)
			}
			return m, true
		case "function_call", "function_call_output":
			return message{role: "assistant", calls: true}, true
		}
	}
	return readMessage(o, role, strict)
}

// readEnvelope reads an object: one that holds messages, or one message.
func readEnvelope(o map[string]any, strict bool) ([]message, bool) {
	fits := func(keys []string) bool { return !strict || onlyKeys(o, keys) }
	if list, ok := o["messages"].([]any); ok && fits(requestKeys) {
		return readList(list, "", strict)
	}
	if list, ok := o["choices"].([]any); ok && fits(completionKeys) {
		return readEach(list, "message", "assistant", choiceKeys, strict)
	}
	if list, ok := o["candidates"].([]any); ok && fits(candidatesKeys) {
		return readEach(list, "content", "model", candidateKeys, strict)
	}
	if list, ok := o["contents"].([]any); ok && fits(contentsKeys) {
		return readList(list, "user", strict)
	}
	if list, ok := o["output"].([]any); ok && fits([]string{"output"}) {
		return readList(list, "", strict)
	}
	if lists, ok := o["generations"].([]any); ok && !strict {
		return readGenerations(lists), true
	}
	return readOne(o, strict)
}

// readOne reads an object that holds one message, or is one.
func readOne(o map[string]any, strict bool) ([]message, bool) {
	fits := func(keys []string) bool { return !strict || onlyKeys(o, keys) }
	if response, ok := o["response"].(map[string]any); ok && fits(agentKeys) {
		m, ok := readItem(response, "", strict)
		return []message{m}, ok
	}
	if inner, ok := o["message"].(map[string]any); ok && fits(wrapperKeys) {
		m, ok := readMessage(inner, "", strict)
		return []message{m}, ok
	}
	m, ok := readItem(o, "", strict)
	return []message{m}, ok
}

// readGenerations reads an LLMResult of LangChain: a list of generations per prompt.
func readGenerations(lists []any) []message {
	var out []message
	for _, list := range lists {
		generations, _ := list.([]any)
		messages, _ := readEach(generations, "message", "assistant", nil, false)
		out = append(out, messages...)
	}
	return out
}

// readEach reads the message under member of every choice or candidate.
func readEach(list []any, member, role string, keys []string, strict bool) ([]message, bool) {
	out := []message{}
	for _, item := range list {
		o, isObject := item.(map[string]any)
		if strict && (!isObject || !onlyKeys(o, keys)) {
			return nil, false
		}
		inner, ok := o[member].(map[string]any)
		if !ok {
			if strict && !isCut(o) {
				return nil, false
			}
			continue
		}
		m, ok := readItem(inner, role, strict)
		switch {
		case ok:
			out = append(out, m)
		case strict && !isCut(inner):
			return nil, false
		}
	}
	return out, true
}
