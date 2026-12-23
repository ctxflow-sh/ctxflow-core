package analytics

import (
	"slices"
	"strings"
)

// The plain text of a question or an answer that was recorded as chat messages in JSON: the last message of the person
// is the question, the text of the model is the answer and its reasoning is the thinking. A value is read as messages
// only when all of it has the form of a known message format: the GenAI conventions (`parts`), the chat, responses and
// messages APIs, Gemini and the frameworks that wrap them. Anything else stays as it came. The attributes that by
// definition hold messages are read with less doubt than the generic ones. Pure.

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
	messages, ok := readDocument(parsed, !messageKey(key))
	return messageValue{messages: messages, cut: truncated}, ok && (len(messages) > 0 || truncated)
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
	messages, ok := readMessageValue(key, value, truncated)
	if !ok {
		return value
	}
	if text, ok := role(messages); ok {
		return text
	}
	return value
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
	candidatesKeys = []string{"candidates", "usageMetadata", "usage_metadata", "modelVersion", "model_version", "responseId", "response_id", "promptFeedback", "prompt_feedback"}
	candidateKeys  = []string{"content", "index", "finishReason", "finish_reason", "safetyRatings", "safety_ratings", "citationMetadata", "avgLogprobs", "groundingMetadata", "tokenCount"}
	contentsKeys   = []string{"contents", "model", "systemInstruction", "system_instruction", "generationConfig", "generation_config", "config", "tools", "toolConfig", "tool_config", "safetySettings", "safety_settings"}
	wrapperKeys    = []string{"message", "raw", "delta", "logprobs", "additional_kwargs"}
)

// readDocument is the messages a whole value is; ok is false when it is something else.
func readDocument(v any, strict bool) ([]message, bool) {
	switch v := v.(type) {
	case []any:
		if blocks, ok := readBlocks(v); ok {
			return blocks, true
		}
		return readList(v, "", strict)
	case map[string]any:
		return readEnvelope(v, strict)
	}
	return nil, false
}

// readBlocks reads the content blocks of one reply of the model that come with no message around them.
func readBlocks(list []any) ([]message, bool) {
	m := message{role: "assistant"}
	for _, item := range list {
		part, ok := item.(map[string]any)
		if !ok || part["role"] != nil {
			return nil, false
		}
		switch partKind(part) {
		case "text", "thinking", "redacted_thinking", "tool_use":
		default:
			return nil, false
		}
		if !m.addPart(part, true) {
			return nil, false
		}
	}
	return []message{m}, len(list) > 0
}

// readList reads a list of messages, among them the items of the responses API. role is that of an item that names none.
func readList(list []any, role string, strict bool) ([]message, bool) {
	out := []message{}
	for _, item := range list {
		o, isObject := item.(map[string]any)
		if !isObject {
			return nil, false
		}
		m, ok := readItem(o, role, strict)
		switch {
		case ok:
			out = append(out, m)
		// The item cut before it said what it is says nothing.
		case !isCut(o):
			return nil, false
		}
	}
	return out, true
}

// readItem is a message, or a reasoning or call item of the responses API.
func readItem(o map[string]any, role string, strict bool) (message, bool) {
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
	if list, ok := o["choices"].([]any); ok && (o["object"] == "chat.completion" || fits(completionKeys)) {
		return readEach(list, "message", "assistant", choiceKeys, strict)
	}
	if list, ok := o["candidates"].([]any); ok && fits(candidatesKeys) {
		return readEach(list, "content", "model", candidateKeys, strict)
	}
	if list, ok := o["contents"].([]any); ok && fits(contentsKeys) {
		return readList(list, "user", strict)
	}
	if list, ok := o["output"].([]any); ok && (o["object"] == "response" || fits([]string{"output"})) {
		return readList(list, "", strict)
	}
	if inner, ok := o["message"].(map[string]any); ok && fits(wrapperKeys) {
		m, ok := readMessage(inner, "", strict)
		return []message{m}, ok
	}
	m, ok := readMessage(o, "", strict)
	return []message{m}, ok
}

// readEach reads the message under member of every choice or candidate.
func readEach(list []any, member, role string, keys []string, strict bool) ([]message, bool) {
	out := []message{}
	for _, item := range list {
		o, isObject := item.(map[string]any)
		if !isObject || (strict && !onlyKeys(o, keys)) {
			return nil, false
		}
		inner, ok := o[member].(map[string]any)
		if !ok {
			if isCut(o) {
				continue
			}
			return nil, false
		}
		m, ok := readMessage(inner, role, strict)
		if !ok && !isCut(inner) {
			return nil, false
		}
		if ok {
			out = append(out, m)
		}
	}
	return out, true
}
