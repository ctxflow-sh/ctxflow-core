package analytics

import (
	"cmp"
	"slices"
	"strings"
)

// The plain text of a question or an answer that was recorded as chat messages in JSON: the last message of the person
// is the question, the text of the model is the answer and its reasoning is the thinking.
//
// An attribute that holds messages by definition is read leniently: what is not known is ignored. Any other value is read
// only when its root is a known envelope (see isEnvelope), then leniently too, or when all of it has the exact form of
// messages: a list of messages or typed parts, a request with `messages` or `contents`, or one message. Anything else
// stays as it came, whatever words it holds.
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
	messages, ok := readDocument(parsed, !messageKey(key) && !isEnvelope(parsed))
	out = messageValue{messages: messages, cut: truncated}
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

// readRole is the text of a role in the value of an attribute: the value itself when it stays as it is.
func readRole(key, value string, truncated bool, role func(messageValue) (string, bool)) string {
	if messages, ok := readMessageValue(key, value, truncated); ok {
		if text, ok := role(messages); ok {
			return text
		}
	}
	return value
}

// The keys a request can have besides its messages, and a call item of the responses API.
var (
	requestKeys = []string{
		"messages", "model", "system", "temperature", "top_p", "top_k", "max_tokens", "max_completion_tokens", "n", "stream",
		"stream_options", "stop", "stop_sequences", "presence_penalty", "frequency_penalty", "logit_bias", "logprobs", "top_logprobs",
		"user", "tools", "tool_choice", "parallel_tool_calls", "response_format", "seed", "reasoning_effort", "reasoning", "metadata",
		"store", "thinking", "service_tier", "modalities", "audio", "prediction",
	}
	contentsKeys = []string{"contents", "model", "systemInstruction", "system_instruction", "generationConfig", "generation_config", "config", "tools", "toolConfig", "tool_config", "safetySettings", "safety_settings"}
	callItemKeys = []string{"type", "id", "call_id", "name", "arguments", "output", "status"}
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
		case "text", "reasoning", "thinking", "redacted_thinking", "tool_use":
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
	if o["role"] == nil && typeRole(o) == "" {
		switch partKind(o) {
		case "reasoning":
			m := message{role: "assistant"}
			if !isCut(o) {
				m.addThinkingPart(o)
			}
			return m, !strict || onlyKeys(o, thinkingPartKeys)
		case "function_call", "function_call_output":
			return message{role: "assistant", calls: true}, !strict || onlyKeys(o, callItemKeys)
		}
		// Read leniently, a message with no role is one of the model, so that its reasoning is not shown as text.
		if !strict && (o["parts"] != nil || o["content"] != nil || o["blocks"] != nil) {
			role = cmp.Or(role, "assistant")
		}
	}
	return readMessage(o, role, strict)
}

// readEnvelope reads an object: a request that holds messages or one message, and leniently any envelope.
func readEnvelope(o map[string]any, strict bool) ([]message, bool) {
	fits := func(keys []string) bool { return !strict || onlyKeys(o, keys) }
	if list, ok := o["messages"].([]any); ok && fits(requestKeys) {
		return readList(list, "", strict)
	}
	if list, ok := o["contents"].([]any); ok && fits(contentsKeys) {
		return readList(list, "user", strict)
	}
	if strict {
		m, ok := readMessage(o, "", true)
		return []message{m}, ok
	}
	if list, ok := o["choices"].([]any); ok {
		return readEach(list, "message", "assistant"), true
	}
	if list, ok := o["candidates"].([]any); ok {
		return readEach(list, "content", "model"), true
	}
	if list, ok := o["output"].([]any); ok {
		return readList(list, "", false)
	}
	if lists, ok := o["generations"].([]any); ok {
		return readGenerations(lists), true
	}
	for _, key := range []string{"response", "message"} {
		if inner, ok := o[key].(map[string]any); ok {
			o = inner
		}
	}
	m, ok := readItem(o, "", false)
	return []message{m}, ok
}

// readGenerations reads an LLMResult of LangChain: a list of generations per prompt.
func readGenerations(lists []any) []message {
	var out []message
	for _, list := range lists {
		generations, _ := list.([]any)
		out = append(out, readEach(generations, "message", "assistant")...)
	}
	return out
}

// readEach reads, leniently, the message under member of every choice, candidate or generation.
func readEach(list []any, member, role string) []message {
	out := []message{}
	for _, item := range list {
		o, _ := item.(map[string]any)
		inner, _ := o[member].(map[string]any)
		if m, ok := readItem(inner, role, false); ok {
			out = append(out, m)
		}
	}
	return out
}
