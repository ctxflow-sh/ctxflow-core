package analytics

import (
	"cmp"
	"encoding/json"
	"slices"
	"strings"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/semconv"
)

// The plain text of a question or an answer that was recorded as chat messages in JSON: the last message of the person
// is the question (see asked for when it is not known), the text of the model is the answer and its reasoning is the
// thinking.
//
// An attribute that holds messages by definition and starts as JSON is always read as them, leniently, as far as it can
// be decoded: what is not known is skipped, and with no text for the role the text is empty. It is never shown raw.
//
// Any other value (output.value, input.value) is read only when its root is a known envelope (see isEnvelope), leniently,
// or when all of it has the exact form of messages: a list of messages or typed parts, a request with `messages` or
// `contents`, or one message. Even then it is messages only when the read skipped nothing and gives text for the role, or
// a tool call in the replies. Anything else stays as it came and gives no thinking.
//
// Accepted limits: data of an application with the form of messages (only `{"messages": [...]}`, or a list of chat roles
// and contents) is read as messages. Some dumps of SDKs stay raw: a Gemini reply blocked for safety, a LlamaIndex one
// without `delta` or with no `blocks`, an Anthropic one with no content, a value past the size cap whose marks were cut.
// A role outside the convention gives no text. A reasoning part beside a text part is the thinking. Pure.

const stateNoText, stateTruncated, stateNotReceived = "no_text", "truncated", "not_received"

// messageKey is whether the attribute holds messages by definition.
func messageKey(key string) bool {
	return key == "gen_ai.input.messages" || key == "gen_ai.output.messages" || key == "gen_ai.choice.message"
}

// completionKey is whether the attribute holds what the model wrote by definition, though not always as messages.
func completionKey(key string) bool {
	if k, ok := semconv.ParseIndexedMessageKey(key); ok {
		return k.Role == semconv.TextOutput && k.Field == semconv.MessageContent
	}
	normalized := semconv.NormalizeKey(key)
	return normalized == "gen_ai.completion" || normalized == "gen_ai.assistant.message.content"
}

// outputKey is whether the attribute holds, or may hold, what the model wrote.
func outputKey(key string) bool {
	return completionKey(key) || slices.Contains(semconv.TextKeys(semconv.TextOutput), semconv.NormalizeKey(key))
}

// reasonsAsReply is whether the lenient read of an output stands for it: it holds reasoning and, unless the attribute is
// a completion by definition, nothing else that could be data of an application.
func reasonsAsReply(messages []message, completion bool) bool {
	other := func(m message) bool { return m.unknown || len(m.text) > 0 }
	return slices.ContainsFunc(messages, message.reasons) && (completion || !slices.ContainsFunc(messages, other))
}

// messageValue is a stored value read as messages.
type messageValue struct {
	messages []message
	// cut is true when the value ends before its JSON does.
	cut bool
	// generic is true for the value of an attribute that only may hold messages, and unknown when its read skipped
	// something.
	generic, unknown bool
	// run is true for a value that holds all the messages of a run, its replies too, not only what was sent to the model.
	run bool
}

// readMessageValue is the messages of the value of an attribute; ok is false when it holds none. truncated says the value
// was cut when it was stored.
func readMessageValue(key, value string, truncated, event bool) (out messageValue, ok bool) {
	named := messageKey(key)
	if !looksJSON(value) {
		return messageValue{}, false
	}
	out = messageValue{cut: truncated, generic: !named, run: semconv.NormalizeKey(key) == "pydantic_ai.all_messages"}
	parsed, decoded := decodeJSON(value, truncated || named)
	if !decoded {
		return out, named
	}
	envelope := isEnvelope(parsed)
	strict, forms := !named && !envelope, formsOf(key, event)
	messages, ok := readChat(parsed, strict, forms)
	// Reasoning is never a text: an output that is not in the exact form of messages, and holds some, is read leniently.
	if strict && (!ok || len(messages) == 0) && outputKey(key) {
		if lenient, read := readDocument(parsed, false, forms); read && reasonsAsReply(lenient, completionKey(key)) {
			messages, ok, out.generic = lenient, true, false
		}
	}
	if ok {
		out.messages = messages
	}
	out.unknown = slices.ContainsFunc(out.messages, func(m message) bool { return m.unknown })
	return out, named || (ok && len(messages) > 0)
}

// readChat is readDocument, without a strict list in which no message names a role: it is not one of chat messages for
// certain, unless the key says it.
func readChat(v any, strict bool, forms keyForms) ([]message, bool) {
	messages, ok := readDocument(v, strict, forms)
	named := func(m message) bool { return m.role != "" }
	if strict && !forms.prompt && len(messages) > 0 && !slices.ContainsFunc(messages, named) {
		return nil, false
	}
	return messages, ok
}

// stands is whether a text read for a role is that of the value: always for an attribute of messages; for any other,
// only when nothing was skipped and there is a text, or the model called a tool.
func (v messageValue) stands(text string) bool {
	called := func() bool { return slices.ContainsFunc(v.replies(), func(m message) bool { return m.calls }) }
	return !v.generic || (!v.unknown && (text != "" || called()))
}

// asked is what a list of input messages says of its question.
type asked struct {
	// message is the one that decides it, when one is found.
	message message
	found   bool
	// unknown is true when the latest message of the person is not in the list.
	unknown bool
}

// cutList is whether the value is a list of messages that ends before its JSON does: later ones may be lost.
func (v messageValue) cutList() bool {
	return v.cut && (len(v.messages) != 1 || !v.messages[0].blocks)
}

// asked looks for the question from the last message back. It is not known when the list was cut, or when a final reply
// follows the last message of the person: what the reply answers is then another one.
func (v messageValue) asked() asked {
	if v.cutList() {
		return asked{found: true, unknown: true}
	}
	for i, m := range slices.Backward(v.messages) {
		switch {
		case m.lost:
			return asked{message: m, found: true, unknown: true}
		case m.decides():
			return asked{message: m, found: true, unknown: !v.run && answered(v.messages[i+1:])}
		}
	}
	return asked{}
}

// answered is whether the messages hold a final reply of the model: one with a text that asks for no tool. A call is seen
// in the reply itself or, where the stored texts do not keep it, in what follows the reply.
func answered(messages []message) bool {
	for i, m := range messages {
		if m.fromModel() && !m.calls && len(m.text) > 0 && (i+1 == len(messages) || !messages[i+1].ofTool()) {
			return true
		}
	}
	return false
}

// question is the text written in the message that decides it, empty when none does or it is not known; ok is false when
// the value stays as it is.
func (v messageValue) question() (text string, ok bool) {
	a := v.asked()
	if a.found && !a.unknown {
		text = strings.TrimSpace(strings.Join(a.message.written(), "\n"))
	}
	// Messages with nothing written by the person give an empty question, not a value that holds no messages.
	return text, a.unknown || v.stands(text) || (!v.unknown && len(v.messages) > 0)
}

// replies is the messages of the model after the last message of the person.
func (v messageValue) replies() []message {
	var out []message
	for _, m := range v.messages {
		switch {
		case m.decides():
			out = nil
		case m.fromModel():
			out = append(out, m)
		}
	}
	return out
}

// answer is what the model wrote for the person, which can be nothing; ok is false when the value stays as it is. A reply
// that only reasons has an empty answer: the value is never shown as one.
func (v messageValue) answer() (text string, ok bool) {
	var texts []string
	for _, m := range v.replies() {
		texts = append(texts, m.text...)
	}
	text = strings.TrimSpace(strings.Join(texts, "\n"))
	// A reply that only calls tools says which ones.
	if text == "" {
		var lines []string
		for _, m := range v.replies() {
			lines = append(lines, m.callLines...)
		}
		text = strings.Join(lines, "\n")
	}
	reasoned := !v.unknown && slices.ContainsFunc(v.replies(), message.reasons)
	return text, v.stands(text) || reasoned
}

// thinking is the reasoning of the model, part by part.
func (v messageValue) thinking() []string {
	if _, ok := v.answer(); !ok {
		return nil
	}
	var out []string
	for _, m := range v.replies() {
		out = append(out, m.thinking...)
	}
	return out
}

// readRole is the text of a role in the value of an attribute: the value itself when it stays as it is.
func readRole(key, value string, truncated, event bool, role func(messageValue) (string, bool)) string {
	// A text that was JSON-encoded as a string is the string.
	if quoted, ok := quotedString(value, truncated); ok {
		return quoted
	}
	if messages, ok := readMessageValue(key, value, truncated, event); ok {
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
func readDocument(v any, strict bool, forms keyForms) ([]message, bool) {
	switch v := v.(type) {
	case []any:
		if blocks, ok := readBlocks(v, strict, forms); ok {
			return blocks, true
		}
		return readList(v, "", strict, forms)
	case map[string]any:
		return readEnvelope(v, strict, forms)
	}
	return nil, false
}

// readBlocks reads the content blocks of one message that come with no message around them, as a reply of the model (a
// stored speaker replaces that role). strict takes only the kinds of block the form has; else one of them is enough.
func readBlocks(list []any, strict bool, forms keyForms) ([]message, bool) {
	m := message{role: "assistant", blocks: true}
	known := 0
	for _, item := range list {
		part, ok := item.(map[string]any)
		if !ok || part["role"] != nil || typeRole(part) != "" {
			return nil, false
		}
		// Read where the text blocks of Strands are, and by every lenient read.
		if (!strict || forms.textBlocks) && m.addReplyBlock(part) {
			known++
			continue
		}
		block := isBlock(part, forms)
		if block {
			known++
		}
		if (strict && !block) || !m.addPart(part, strict) {
			return nil, false
		}
	}
	return []message{m}, known > 0
}

// isBlock is whether a part is of a kind a list of content blocks is known by.
func isBlock(part map[string]any, forms keyForms) bool {
	switch kind := partKind(part); kind {
	case "text", "reasoning", "thinking", "redacted_thinking", "tool_use":
		return true
	case "":
		// The content blocks of Strands: `{"text": ...}` and nothing else.
		return forms.textBlocks && isTextBlock(part)
	default:
		// The content of one message may also hold media and the results of tools.
		return forms.content && (kind == "input_text" || mediaParts[kind] != "" || slices.Contains(resultParts, kind))
	}
}

// readList reads a list of messages, among them the items of the responses API. role is that of an item that names none.
func readList(list []any, role string, strict bool, forms keyForms) ([]message, bool) {
	out := []message{}
	for _, item := range list {
		o, isObject := item.(map[string]any)
		m, ok := readItem(o, role, strict, forms)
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
func readItem(o map[string]any, role string, strict bool, forms keyForms) (message, bool) {
	// A LangChain object serialized as its constructor.
	if arguments, ok := o["kwargs"].(map[string]any); ok && o["type"] == "constructor" {
		o = arguments
	}
	if (o["role"] != nil && o["role"] != "") || typeRole(o) != "" {
		return readMessageOrCall(o, role, strict)
	}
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
	// An input message with no role stays with none: it is neither of the person nor a reply.
	if forms.input && role == "" && isUnroled(o, strict) {
		return message{}, true
	}
	// Read leniently, a message with no role is one of the model, so that its reasoning is not shown as text.
	if !strict && (o["parts"] != nil || o["content"] != nil || o["blocks"] != nil || isBareReply(o)) {
		role = cmp.Or(role, "assistant")
	}
	return readMessageOrCall(o, role, strict)
}

// isUnroled is whether an object is a message written with no role. One cut in a tool call is a reply that calls.
func isUnroled(o map[string]any, strict bool) bool {
	has := func(key string) bool { return o[key] != nil }
	if strict {
		return onlyKeys(o, messageKeys) && slices.ContainsFunc(payloadKeys, has)
	}
	return !startsCall(o) && (has("parts") || has("content") || has("blocks") || isBareReply(o))
}

// readMessageOrCall is readMessage; read leniently, an object cut in a tool call is a reply that calls, whatever else it
// holds.
func readMessageOrCall(o map[string]any, role string, strict bool) (message, bool) {
	m, ok := readMessage(o, role, strict)
	if !ok && !strict && startsCall(o) {
		return message{role: "assistant", calls: true}, true
	}
	return m, ok
}

// isBareReply is whether an object is a reply with no role and no content: it reasons or calls a tool, and has no key
// but those of a message, so that data of an application with a `reasoning` member stays as it is.
func isBareReply(o map[string]any) bool {
	has := func(key string) bool { return o[key] != nil }
	return onlyKeys(o, messageKeys, responseKeys) &&
		(slices.ContainsFunc(payloadKeys, has) || has("reasoning_details"))
}

// readEnvelope reads an object: a request that holds messages or one message, and leniently any envelope.
func readEnvelope(o map[string]any, strict bool, forms keyForms) ([]message, bool) {
	if messages, ok := readPrompt(o, strict, forms); ok {
		return messages, true
	}
	fits := func(keys []string) bool { return !strict || onlyKeys(o, keys) }
	if list, ok := o["messages"].([]any); ok && fits(requestKeys) {
		return readList(list, "", strict, forms)
	}
	if list, ok := o["contents"].([]any); ok && fits(contentsKeys) {
		return readList(list, "user", strict, forms)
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
		return readList(list, "", false, forms)
	}
	if lists, ok := o["generations"].([]any); ok {
		return readGenerations(lists), true
	}
	for _, key := range []string{"response", "message"} {
		if inner, ok := o[key].(map[string]any); ok {
			o = inner
		}
	}
	m, ok := readItem(o, "", false, forms)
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
		if m, ok := readItem(inner, role, false, keyForms{}); ok {
			out = append(out, m)
		}
	}
	return out
}

// quotedString is the string a value is when all of it is a JSON-encoded string. A value cut before its end is read as far
// as it goes.
func quotedString(value string, cut bool) (string, bool) {
	trimmed := strings.TrimSpace(value)
	if !strings.HasPrefix(trimmed, `"`) {
		return "", false
	}
	var text string
	if err := json.Unmarshal([]byte(trimmed), &text); err == nil {
		return text, true
	}
	if !cut {
		return "", false
	}
	// A string that was cut has no closing quote: it runs to the end of the value.
	body := trimmed[1:]
	for i := 0; i < len(body); i++ {
		switch body[i] {
		case '\\':
			i++
		case '"':
			return "", false
		}
	}
	if strings.HasSuffix(body, `\`) && !strings.HasSuffix(body, `\\`) {
		body = body[:len(body)-1]
	}
	if err := json.Unmarshal([]byte(`"`+body+`"`), &text); err != nil {
		return "", false
	}
	return text, true
}

// readPrompt reads the prompt object of the Vercel AI SDK: a `system` text, `messages` and a `prompt` text, with no other
// key. It is a prompt when it has a `prompt` or a `system` text; a `messages` list alone is a request.
func readPrompt(o map[string]any, strict bool, forms keyForms) ([]message, bool) {
	if !forms.prompt {
		return nil, false
	}
	system, hasSystem := o["system"].(string)
	prompt, hasPrompt := o["prompt"].(string)
	if (!hasSystem && !hasPrompt) || !onlyKeys(o, []string{"system", "prompt", "messages"}) {
		return nil, false
	}
	var out []message
	if hasSystem {
		m := message{role: "system"}
		add(&m.text, system)
		out = append(out, m)
	}
	if list, ok := o["messages"].([]any); ok {
		messages, ok := readList(list, "", strict, forms)
		if !ok {
			return nil, false
		}
		out = append(out, messages...)
	}
	if hasPrompt {
		m := message{role: "user"}
		add(&m.text, prompt)
		out = append(out, m)
	}
	return out, true
}

// isTextBlock is whether a part is a content block of Strands that only has a text.
func isTextBlock(part map[string]any) bool {
	_, isText := part["text"].(string)
	return isText && len(part) == 1
}

// keyForms are the forms that only some attributes have: the content blocks of Strands (an untyped list of `{text}`),
// in the texts of its events; the content of one message, in those and in indexed messages; the prompt object of the
// Vercel AI SDK, in its keys; and input is true for an input, where a message may have no role.
type keyForms struct{ textBlocks, content, prompt, input bool }

func formsOf(key string, event bool) keyForms {
	textBlocks := event && (semconv.IsEventTextKey(semconv.TextInput, key) || semconv.IsEventTextKey(semconv.TextOutput, key))
	indexed, isIndexed := semconv.ParseIndexedMessageKey(key)
	return keyForms{
		textBlocks: textBlocks,
		content:    textBlocks || (isIndexed && indexed.Field == semconv.MessageContent),
		prompt:     slices.Contains([]string{"ai.prompt", "ai.prompt.messages"}, semconv.NormalizeKey(key)),
		input:      semconv.IsEventTextKey(semconv.TextInput, key) || slices.Contains(semconv.TextKeys(semconv.TextInput), semconv.NormalizeKey(key)),
	}
}
