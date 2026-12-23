package analytics

import (
	"encoding/json"
	"slices"
	"strings"
)

// Plain text of a turn. Libraries store the input and the output of a span in their own structure: a list of messages
// with parts, a prompt object, named inputs, a JSON-quoted string. The reader parses these shapes at read time into
// messages (role and text) and shows the text of one of them. A value with no recognised structure is shown as stored.

// plainKind says which text of the parsed messages a stored text is shown as.
type plainKind int

const (
	plainNone     plainKind = iota // as stored
	plainQuestion                  // the text of the last user message
	plainAnswer                    // the text of the last assistant message that has text
	plainTool                      // the input or result of a tool call: the arguments, or the text of a result
)

// chatMessage is a message of a stored text. role is empty when the structure does not say it.
type chatMessage struct {
	role string
	text string
}

// preferredInputKeys are the names an object of named inputs gives its question, in priority order.
var preferredInputKeys = []string{"question", "prompt", "query", "input", "message", "user_input", "text", "content"}

// textTypes are the types of a content part that holds text.
var textTypes = []string{"", "text", "input_text", "output_text"}

// decodeStructured is the JSON value of a stored text when it is an object, a list or a string; anything else (a number,
// a boolean, null, text that is not JSON) is not a structure.
func decodeStructured(raw string) (any, bool) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || !strings.ContainsAny(trimmed[:1], `{["`) {
		return nil, false
	}
	var v any
	if err := json.Unmarshal([]byte(trimmed), &v); err != nil {
		return nil, false
	}
	return v, true
}

// parseMessages is the messages a stored text holds, and whether it has a structure. speaker is the role the text is
// stored under (an event or an indexed message), empty when the text says it itself.
func parseMessages(raw, speaker string) ([]chatMessage, bool) {
	v, ok := decodeStructured(raw)
	if !ok {
		return []chatMessage{{role: speaker, text: raw}}, false
	}
	msgs := messagesOf(v, speaker)
	if msgs == nil {
		return []chatMessage{{role: speaker, text: raw}}, false
	}
	return msgs, true
}

// messagesOf reads the shapes of messages; nil when v is none of them.
func messagesOf(v any, speaker string) []chatMessage {
	switch t := v.(type) {
	case string:
		return []chatMessage{{role: speaker, text: t}}
	case []any:
		if msgs, ok := messageList(t); ok {
			return msgs
		}
		if text, ok := contentText(t, false); ok {
			return []chatMessage{{role: speaker, text: text}}
		}
	case map[string]any:
		return messagesOfObject(t, speaker)
	}
	return nil
}

// messageList reads a list of `{role, parts}` or `{role, content}` messages.
func messageList(list []any) ([]chatMessage, bool) {
	var out []chatMessage
	for _, e := range list {
		m, ok := e.(map[string]any)
		if !ok {
			return nil, false
		}
		if msg, ok := langChainMessage(m); ok {
			out = append(out, msg)
			continue
		}
		role, ok := m["role"].(string)
		if !ok {
			return nil, false
		}
		content, has := m["parts"]
		if !has {
			content, has = m["content"]
		}
		if !has {
			return nil, false
		}
		text, ok := contentText(content, false)
		if !ok {
			return nil, false
		}
		out = append(out, chatMessage{role: role, text: text})
	}
	return out, len(out) > 0
}

// langChainRoles maps the type of a serialized LangChain message to a role.
var langChainRoles = map[string]string{"human": "user", "ai": "assistant", "system": "system", "tool": "tool", "function": "tool"}

// langChainClassRoles maps the class name of a constructor-serialized LangChain message to a role.
var langChainClassRoles = map[string]string{"HumanMessage": "user", "AIMessage": "assistant", "AIMessageChunk": "assistant", "SystemMessage": "system", "ToolMessage": "tool"}

// langChainMessage reads a serialized LangChain message: `{type, data: {content}}`, or the constructor form
// `{lc, type: "constructor", id: [..., class], kwargs: {content}}`.
func langChainMessage(m map[string]any) (chatMessage, bool) {
	typ, _ := m["type"].(string)
	if data, ok := m["data"].(map[string]any); ok {
		if role, known := langChainRoles[typ]; known {
			text, ok := contentText(data["content"], false)
			return chatMessage{role: role, text: text}, ok
		}
	}
	kwargs, ok := m["kwargs"].(map[string]any)
	ids, _ := m["id"].([]any)
	if !ok || typ != "constructor" || len(ids) == 0 {
		return chatMessage{}, false
	}
	class, _ := ids[len(ids)-1].(string)
	if role, known := langChainClassRoles[class]; known {
		text, ok := contentText(kwargs["content"], false)
		return chatMessage{role: role, text: text}, ok
	}
	return chatMessage{}, false
}

// messagesOfObject reads the objects that hold messages: one message, `{messages}` (with an optional `system` and
// `prompt`), a chat completion `{choices}`, a call `{args, kwargs}` and named inputs.
func messagesOfObject(m map[string]any, speaker string) []chatMessage {
	if list, ok := messageList([]any{m}); ok {
		return list
	}
	var out []chatMessage
	if system, ok := m["system"].(string); ok {
		out = append(out, chatMessage{role: "system", text: system})
	}
	if list, ok := m["messages"].([]any); ok {
		msgs, ok := messageList(list)
		if !ok {
			return nil
		}
		out = append(out, msgs...)
	}
	if prompt, ok := m["prompt"].(string); ok && (len(out) > 0 || len(m) == 1) {
		out = append(out, chatMessage{role: "user", text: prompt})
	}
	if len(out) > 0 {
		return out
	}
	if choices, ok := m["choices"].([]any); ok {
		return choiceMessages(choices)
	}
	if text, ok := callText(m); ok {
		return []chatMessage{{role: speaker, text: text}}
	}
	if text, ok := namedText(m); ok {
		return []chatMessage{{role: speaker, text: text}}
	}
	return nil
}

// choiceMessages reads the choices of a chat completion: the message of each is an assistant message.
func choiceMessages(choices []any) []chatMessage {
	var out []chatMessage
	for _, c := range choices {
		choice, _ := c.(map[string]any)
		message, ok := choice["message"].(map[string]any)
		if !ok {
			return nil
		}
		text, _ := contentText(message["content"], false)
		out = append(out, chatMessage{role: "assistant", text: text})
	}
	return out
}

// callText is the text of the arguments of a call stored as `{args, kwargs}`: the strings of both, in order.
func callText(m map[string]any) (string, bool) {
	args, hasArgs := m["args"].([]any)
	kwargs, hasKwargs := m["kwargs"].(map[string]any)
	present := 0
	for _, has := range []bool{hasArgs, hasKwargs} {
		if has {
			present++
		}
	}
	if present == 0 || len(m) != present {
		return "", false
	}
	var texts []string
	for _, a := range args {
		if s, ok := a.(string); ok && s != "" {
			texts = append(texts, s)
		}
	}
	if s, ok := namedText(kwargs); ok {
		texts = append(texts, s)
	}
	return strings.Join(texts, "\n"), len(texts) > 0
}

// namedText is the text of an object of named inputs: the value of a name that stands for the question, or the only
// value of an object with one entry.
func namedText(m map[string]any) (string, bool) {
	for _, k := range preferredInputKeys {
		if s, ok := m[k].(string); ok && s != "" {
			return s, true
		}
	}
	if len(m) == 1 {
		for _, v := range m {
			s, ok := v.(string)
			return s, ok && s != ""
		}
	}
	return "", false
}

// contentText is the text of the content of a message: a string, or a list of parts of which the text ones are joined
// with a newline. Parts of another kind (tool calls) have no text. With results, the result of a tool is text too.
func contentText(v any, results bool) (string, bool) {
	switch t := v.(type) {
	case nil:
		return "", true
	case string:
		return t, true
	case map[string]any:
		return partText(t, results)
	case []any:
		var texts []string
		for _, e := range t {
			if s, ok := e.(string); ok {
				texts = append(texts, s)
				continue
			}
			part, ok := e.(map[string]any)
			if !ok {
				return "", false
			}
			if s, ok := partText(part, results); ok && s != "" {
				texts = append(texts, s)
			}
		}
		return strings.Join(texts, "\n"), true
	}
	return "", false
}

// partText is the text of one part of a content, ok when it is a part.
func partText(p map[string]any, results bool) (string, bool) {
	if typ, _ := p["type"].(string); results && typ == "tool_call_response" {
		return contentText(p["response"], true)
	}
	if result, ok := p["toolResult"].(map[string]any); ok {
		if !results {
			return "", true
		}
		return contentText(result["content"], true)
	}
	typ, _ := p["type"].(string)
	if !slices.Contains(textTypes, typ) {
		return "", true
	}
	for _, k := range []string{"text", "content"} {
		if s, ok := p[k].(string); ok {
			return s, true
		}
	}
	_, isTool := p["toolUse"]
	return "", isTool || typ != ""
}

// lastText is the trimmed text of the last message that match accepts and that has text.
func lastText(msgs []chatMessage, match func(role string) bool) (string, bool) {
	for _, m := range slices.Backward(msgs) {
		if text := strings.TrimSpace(m.text); text != "" && match(m.role) {
			return text, true
		}
	}
	return "", false
}

// pickMessage is the text a kind shows from the messages of a turn text.
func pickMessage(kind plainKind, msgs []chatMessage) (string, bool) {
	if kind == plainAnswer {
		return lastText(msgs, func(role string) bool { return !slices.Contains([]string{"user", "system", "developer", "tool"}, role) })
	}
	if kind != plainQuestion {
		return "", false
	}
	if text, ok := lastText(msgs, func(role string) bool { return role == "user" }); ok {
		return text, true
	}
	if slices.ContainsFunc(msgs, func(m chatMessage) bool { return m.role != "" }) {
		return "", false
	}
	return lastText(msgs, func(string) bool { return true })
}

// plainText is the text of a stored value as a kind shows it; the stored value when it has no recognised structure.
func plainText(kind plainKind, raw string) string {
	if kind == plainTool {
		return toolText(raw)
	}
	if text, ok := plainValue(kind, raw); ok {
		return text
	}
	return strings.TrimSpace(raw)
}

// plainValue is the user or assistant text of a stored value; false when it has none: no recognised structure, or no text in it.
func plainValue(kind plainKind, raw string) (string, bool) {
	msgs, structured := parseMessages(raw, "")
	if !structured {
		return "", false
	}
	return pickMessage(kind, msgs)
}

// hasPlainText reports whether a stored value holds the text of a kind. A value with no structure holds text unless it is
// empty (an empty object, empty args, null): an unrecognised value is shown as stored.
func hasPlainText(kind plainKind, raw string) bool {
	if _, ok := plainValue(kind, raw); ok {
		return true
	}
	if _, structured := parseMessages(raw, ""); structured {
		return false
	}
	switch strings.TrimSpace(raw) {
	case "", "null", "{}", "[]", `""`:
		return false
	}
	if v, ok := decodeStructured(raw); ok {
		if m, isMap := v.(map[string]any); isMap && isEmptyCall(m) {
			return false
		}
	}
	return true
}

// isEmptyCall reports whether m is `{args, kwargs}` with nothing in it.
func isEmptyCall(m map[string]any) bool {
	_, ok := callText(m)
	_, hasArgs := m["args"]
	return hasArgs && !ok
}

// toolText is the input or result of a tool call: a JSON-quoted string without its quotes, a list of text parts as its
// text; any other value (the arguments) as stored.
func toolText(raw string) string {
	v, ok := decodeStructured(raw)
	if !ok {
		return raw
	}
	switch t := v.(type) {
	case string:
		return t
	case []any:
		if len(t) > 0 && slices.IndexFunc(t, func(e any) bool { return !isResultPart(e) }) < 0 {
			if text, ok := contentText(t, true); ok {
				return text
			}
		}
	}
	return raw
}

// isResultPart reports whether a list element is a part that holds the text of a tool result.
func isResultPart(e any) bool {
	p, ok := e.(map[string]any)
	if !ok {
		return false
	}
	_, text := p["text"].(string)
	_, result := p["toolResult"]
	return text || result
}

// plainAssembledHas reports whether the parts of an assembled text hold the text of a kind.
func plainAssembledHas(kind plainKind, speakers, contents []string) bool {
	if _, ok := assembledPlain(kind, speakers, contents); ok {
		return true
	}
	for i, c := range contents {
		if _, structured := parseMessages(c, speakers[i]); structured || speakers[i] != "" {
			return false
		}
	}
	return slices.ContainsFunc(contents, func(c string) bool { return hasPlainText(kind, c) })
}

// assembledPlain is the plain text of the parts of an assembled text (an event or an indexed message each: the content
// and the role it is stored under); false when there is none recognised.
func assembledPlain(kind plainKind, speakers, contents []string) (string, bool) {
	if kind == plainTool {
		texts := make([]string, len(contents))
		for i, c := range contents {
			texts[i] = toolText(c)
		}
		return strings.Join(texts, "\n\n"), true
	}
	var msgs []chatMessage
	recognised := false
	for i, c := range contents {
		parsed, structured := parseMessages(c, speakers[i])
		msgs = append(msgs, parsed...)
		recognised = recognised || structured || speakers[i] != ""
	}
	if !recognised {
		return "", false
	}
	return pickMessage(kind, msgs)
}
