package analytics

import (
	"cmp"
	"encoding/json"
	"slices"
	"strings"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/semconv"
)

// One tolerant reader for each documented vocabulary of the source tables (see semconv.SourceOf): a list of messages,
// the prompt object of the Vercel AI SDK, the requests and responses of OpenAI and Anthropic, and the content of one
// message. No shape of another framework is guessed. Pure.

// readList is the messages of a list: one message when all of it is content blocks, else one per item.
func readList(list []any) []message {
	if len(list) > 0 && everyObject(list, isBlock) {
		var m message
		m.addContent(list)
		return []message{m}
	}
	return readItems(list)
}

// readItems is the messages of the items of a list, one per item that is a message.
func readItems(list []any) []message {
	var out []message
	for _, item := range list {
		o, _ := item.(map[string]any)
		if m, ok := readMessage(o); ok {
			out = append(out, m)
		}
	}
	return out
}

// readMessages is the messages of the value of a key that holds them: a list, an object with that list in `messages`, or
// one message. isList is true when the value holds a list, which can lack its last ones when it was cut.
func readMessages(v any) (out []message, isList bool) {
	switch v := v.(type) {
	case []any:
		return readList(v), true
	case map[string]any:
		if list, ok := v["messages"].([]any); ok {
			return readList(list), true
		}
		if m, ok := readMessage(v); ok {
			return []message{m}, false
		}
		return nil, isCut(v)
	}
	return nil, false
}

// readMessage is the message an object is, in a chat format or as an item of the responses API; ok is false when it is
// none. One with no role keeps none.
func readMessage(o map[string]any) (message, bool) {
	role, _ := o["role"].(string)
	m := message{role: strings.ToLower(role)}
	if m.role == "" {
		switch partKind(o) {
		case "reasoning":
			m.role = "assistant"
			m.addThinking(o)
			return m, true
		case "function_call":
			m.role, m.calls = "assistant", true
			return m, true
		case "function_call_output":
			m.role, m.calls, m.results = "tool", true, true
			return m, true
		}
		if !slices.ContainsFunc([]string{"content", "parts", "tool_calls", "function_call", "refusal"}, func(key string) bool { return o[key] != nil }) {
			m.role, m.calls = "assistant", true
			return m, startsCall(o)
		}
	}
	m.addText(stringOf(o, "refusal"))
	m.addContent(o["parts"])
	m.addContent(o["content"])
	calls, _ := o["tool_calls"].([]any)
	m.calls = m.calls || len(calls) > 0 || o["function_call"] != nil || startsCall(o)
	m.callLines = callLinesOf(o)
	return m, true
}

// readPrompt reads the prompt object of the Vercel AI SDK: a `system` text, `messages` and a `prompt` text.
func readPrompt(o map[string]any) []message {
	var out []message
	fixed := func(role, key string) {
		if text, ok := o[key].(string); ok {
			m := message{role: role}
			m.addText(text)
			out = append(out, m)
		}
	}
	fixed("system", "system")
	list, _ := o["messages"].([]any)
	out = append(out, readList(list)...)
	fixed("user", "prompt")
	return out
}

// readRequest is the messages of a request of OpenAI (`messages`, or the responses API) or Anthropic (`system` and
// `messages`); ok is false for any other value. One that names no `model` and no `system` is read only when its list is
// one of chat messages (see readBareList). A cut one may have lost the members that come after its messages.
func readRequest(v any, cut bool) (out []message, ok bool) {
	o, _ := v.(map[string]any)
	if o["messages"] == nil {
		return readResponsesRequest(o, cut)
	}
	list, _ := o["messages"].([]any)
	if o["model"] == nil && o["system"] == nil && !cut {
		if o["object"] != nil {
			return nil, false
		}
		return readBareList(list)
	}
	roled := func(o map[string]any) bool { _, has := o["role"].(string); return has }
	if o["object"] != nil || !slices.ContainsFunc(list, func(item any) bool {
		m, _ := item.(map[string]any)
		return roled(m)
	}) || !everyObject(list, func(m map[string]any) bool { return roled(m) || isCut(m) }) {
		return nil, false
	}
	if system := o["system"]; system != nil {
		m := message{role: "system"}
		m.addContent(system)
		out = append(out, m)
	}
	return append(out, readList(list)...), true
}

// readSingle is the message an object is when it is all of a value: an OpenAI message (`role` and `content`), with no
// request and no response around it.
func readSingle(o map[string]any) ([]message, bool) {
	if o["role"] == nil || o["messages"] != nil || o["input"] != nil || o["model"] != nil || o["object"] != nil {
		return nil, false
	}
	return readBareList([]any{o})
}

// readResponsesRequest is the messages of a request of the OpenAI responses API: `model` and an `input` that is the
// text of the person or a list of input items (messages, and typed items such as a function call), with `instructions`
// as the system message.
func readResponsesRequest(o map[string]any, cut bool) (out []message, ok bool) {
	if o["object"] != nil || (o["model"] == nil && !cut) {
		return nil, false
	}
	fixed := func(role, key string) {
		if text, isText := o[key].(string); isText {
			m := message{role: role}
			m.addText(text)
			out = append(out, m)
		}
	}
	fixed("system", "instructions")
	switch input := o["input"].(type) {
	case string:
		fixed("user", "input")
	case []any:
		items := readItems(input)
		if len(items) == 0 || !everyObject(input, isInputItem) {
			return nil, false
		}
		out = append(out, items...)
	default:
		return nil, false
	}
	return out, true
}

// isInputItem is whether an object is an input item of the responses API: it says a role or a type.
func isInputItem(o map[string]any) bool {
	_, roled := o["role"].(string)
	return roled || partKind(o) != "" || isCut(o)
}

var (
	bareRoles = []string{"system", "developer", "user", "assistant", "tool", "function"}
	roleless  = []string{"function_call", "function_call_output", "reasoning"}
)

// readBareList is the messages of a list of OpenAI chat, Anthropic or OTel GenAI messages, or of responses items, with
// no request around it; ok is false for any other list, such as the dumps of a framework, which say a type, their own
// members or other roles, and for one with nothing that can be read. The last message of a cut one may have lost what
// says so.
func readBareList(list []any) ([]message, bool) {
	whole := 0
	ok := everyObject(list, func(m map[string]any) bool {
		if isCut(m) {
			return true
		}
		whole++
		return isBareMessage(m)
	})
	if !ok || whole == 0 {
		return nil, false
	}
	out := readList(list)
	return out, saySomething(out)
}

func isBareMessage(m map[string]any) bool {
	role, _ := m["role"].(string)
	// Of the items of the responses API, a message says its `type` beside its role, and a tool call, its result and a
	// thought have a type and no role.
	switch kind := m["type"]; {
	case hasForeignMember(m):
		return false
	case role == "" && slices.Contains(roleless, partKind(m)):
		return true
	case kind != nil && kind != "message":
		return false
	}
	if !slices.Contains(bareRoles, role) {
		return false
	}
	// A GenAI message says what it holds in typed parts.
	if m["parts"] != nil {
		parts, ok := m["parts"].([]any)
		return ok && allTyped(parts)
	}
	switch content := m["content"].(type) {
	case string:
		return true
	case []any:
		return allTyped(content)
	case nil:
		return m["tool_calls"] != nil || m["function_call"] != nil || m["refusal"] != nil
	}
	return false
}

// hasForeignMember is whether an object has a member that only the message dumps of a framework have.
func hasForeignMember(m map[string]any) bool {
	return slices.ContainsFunc([]string{"lc", "kwargs", "additional_kwargs", "response_metadata", "blocks"},
		func(key string) bool { return m[key] != nil })
}

// isMessageDump is whether a value holds messages as a framework dumps them, such as LangChain and LangGraph do: one
// message of LangChain, a list of messages of a framework, or an object with such a list in `messages`. Such a value is
// never read as messages; any other is the data of the application.
func isMessageDump(value string, cut bool) bool {
	v, _, decoded := decodeJSON(value, cut)
	if !decoded {
		return false
	}
	if o, ok := v.(map[string]any); ok {
		if o["messages"] == nil {
			// With no list around it, only what LangChain itself serializes is taken for a message.
			return o["lc"] != nil || isTypedData(o)
		}
		v = o["messages"]
	}
	list, _ := v.([]any)
	whole := 0
	return everyObject(list, func(m map[string]any) bool {
		if isCut(m) {
			return true
		}
		whole++
		return hasForeignMember(m) || isTypedData(m)
	}) && whole > 0
}

// langChainTypes are the types of the messages of LangChain, which it dumps beside their `data`.
var langChainTypes = []string{"human", "ai", "system", "tool", "function", "chat"}

// isTypedData is whether an object is a message as LangChain dumps it: its type beside its `data`.
func isTypedData(m map[string]any) bool {
	kind, _ := m["type"].(string)
	_, data := m["data"].(map[string]any)
	return data && slices.Contains(langChainTypes, kind)
}

// allTyped is whether every block of a list says its type, but for one the value was cut in.
func allTyped(blocks []any) bool {
	return len(blocks) == 0 || everyObject(blocks, func(block map[string]any) bool { _, typed := block["type"].(string); return typed || isCut(block) })
}

// readResponse is the messages of a response of OpenAI (`chat.completion`, or the responses API) or Anthropic (a
// `message`), the choices of one in index order; ok is false for any other value.
func readResponse(v any) ([]message, bool) {
	o, _ := v.(map[string]any)
	switch {
	case o["object"] == "chat.completion":
		choices, _ := o["choices"].([]any)
		index := func(item any) float64 {
			c, _ := item.(map[string]any)
			at, _ := c["index"].(float64)
			return at
		}
		choices = slices.Clone(choices)
		slices.SortStableFunc(choices, func(a, b any) int { return cmp.Compare(index(a), index(b)) })
		replies := make([]any, len(choices))
		for i, item := range choices {
			c, _ := item.(map[string]any)
			replies[i] = c["message"]
		}
		return readItems(replies), choices != nil
	case o["object"] == "response":
		list, ok := o["output"].([]any)
		return readItems(list), ok
	case o["type"] == "message" && o["role"] != nil:
		m, _ := readMessage(o)
		return []message{m}, isList(o["content"])
	}
	return nil, false
}

// content is the content of one message, read.
type content struct {
	msgs []message
	// open is true for a list of messages cut before its end, and plain for a value taken as one text.
	open, plain bool
}

// readContent is the content of one message stored as a text: a text (also one encoded as a JSON string), content
// blocks, chat messages, or, in the body of an event, a message with no role. Anything else is a text as it is stored.
func readContent(value string, cut, event bool) content {
	text := func(s string) content {
		var m message
		m.addText(s)
		return content{msgs: []message{m}, plain: true}
	}
	if quoted, ok := quotedString(value, cut); ok {
		return text(quoted)
	}
	v, complete, ok := decodeJSON(value, cut)
	if !ok {
		return text(value)
	}
	switch v := v.(type) {
	case []any:
		switch {
		case len(v) == 0:
			return content{}
		case everyObject(v, func(o map[string]any) bool { return isBlock(o) || startsBlock(o) }):
			return content{msgs: readList(v)}
		case isChat(v):
			return content{msgs: readList(v), open: !complete}
		}
	case map[string]any:
		if len(v) == 0 {
			return content{}
		}
		if m, ok := readMessage(v); ok && (isChatMessage(v) || (event && hasPayload(v))) {
			return content{msgs: []message{m}}
		}
	}
	return text(value)
}

var chatRoles = []string{"user", "human", "assistant", "model", "ai", "system", "developer", "tool", "function"}

// isChatMessage is whether an object is a chat message for certain: a role of the formats and something said.
func isChatMessage(o map[string]any) bool {
	role, _ := o["role"].(string)
	return slices.Contains(chatRoles, strings.ToLower(role)) && hasPayload(o)
}

func hasPayload(o map[string]any) bool {
	return slices.ContainsFunc([]string{"content", "parts", "tool_calls"}, func(key string) bool { return o[key] != nil })
}

// isChat is whether a list is one of chat messages, the last of which may be cut before it says so.
func isChat(list []any) bool {
	return everyObject(list, func(o map[string]any) bool { return isChatMessage(o) || isCut(o) }) &&
		slices.ContainsFunc(list, func(item any) bool {
			o, _ := item.(map[string]any)
			return isChatMessage(o)
		})
}

// readValue is the value of a whole-text key as messages, by the vocabulary of the key; ok is false when the value is
// one to show as it is stored. open is true for a list of messages cut before its end.
func readValue(key, value string, truncated bool, role semconv.TextRole) (out []message, open, ok bool) {
	source := semconv.SourceOf(key)
	switch source.Vocabulary {
	case semconv.VocabularyText:
		m := message{role: source.Speaker}
		m.addText(unquoted(value, truncated))
		return []message{m}, false, true
	case semconv.VocabularyRaw:
		return nil, false, false
	case semconv.VocabularyMessages, semconv.VocabularyPrompt, semconv.VocabularyDump, semconv.VocabularyBareList:
	}
	v, complete, decoded := decodeJSON(value, truncated || (source.Vocabulary != semconv.VocabularyDump && source.Vocabulary != semconv.VocabularyBareList))
	if !decoded {
		// A value of messages that starts as JSON and cannot be read holds none.
		return nil, false, source.ByDefinition && looksJSON(value)
	}
	var isList bool
	list, bare := v.([]any)
	switch {
	case source.Vocabulary == semconv.VocabularyPrompt:
		out, isList, ok = readPromptValue(v)
	case source.Vocabulary == semconv.VocabularyMessages:
		out, isList = readMessages(v)
		ok = source.ByDefinition || saySomething(out)
	case bare:
		out, ok = readBareList(list)
		isList = true
	case source.Vocabulary == semconv.VocabularyBareList:
		return nil, false, false
	default:
		out, ok = readDocument(v, truncated, role)
		isList = true
	}
	return out, ok && truncated && !complete && isList, ok
}

// readDocument is the messages of an object in a generic key: one message, else a request in an input and a response
// in an output; ok is false for any other value.
func readDocument(v any, cut bool, role semconv.TextRole) ([]message, bool) {
	if o, ok := v.(map[string]any); ok {
		if out, ok := readSingle(o); ok {
			return out, true
		}
	}
	if role == semconv.TextInput {
		return readRequest(v, cut)
	}
	return readResponse(v)
}

// readPromptValue reads the value of the prompt attribute: the prompt object, or its list of messages (what is left of it
// when only its end was read). Any other value is none.
func readPromptValue(v any) (out []message, isList, ok bool) {
	switch v := v.(type) {
	case []any:
		out = readList(v)
	case map[string]any:
		out = readPrompt(v)
	}
	return out, true, saySomething(out)
}

// saySomething is whether a message holds a text, a thought, or a tool call or result.
func saySomething(messages []message) bool {
	return slices.ContainsFunc(messages, func(m message) bool {
		return len(m.text) > 0 || len(m.thinking) > 0 || m.calls || m.results
	})
}

// unquoted is the string a value is when all of it is a JSON-encoded string, else the value.
func unquoted(value string, cut bool) string {
	if text, ok := quotedString(value, cut); ok {
		return text
	}
	return value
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

// everyObject is whether the list has items and each is an object that matches.
func everyObject(list []any, matches func(map[string]any) bool) bool {
	return len(list) > 0 && !slices.ContainsFunc(list, func(item any) bool {
		o, ok := item.(map[string]any)
		return !ok || !matches(o)
	})
}

func isList(v any) bool {
	_, ok := v.([]any)
	return ok
}
