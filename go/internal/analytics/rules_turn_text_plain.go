package analytics

import (
	"encoding/json"
	"slices"
	"strings"
)

// Plain text of a turn. Libraries store the input and the output of a span in their own documented structure: a list of
// messages with parts, a list of chat messages, a prompt object (Vercel AI SDK), content blocks (Strands), a JSON-quoted
// string. The reader parses exactly these shapes at read time into messages (role and text) and shows the text of one of
// them. Any other value is shown as stored.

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
	// result is set when the message carries the result of a tool.
	result bool
	// calls is one line per tool call the message requests, in the documented shapes: an OTel GenAI `tool_call` part, or a
	// chat `tool_calls` entry.
	calls []string
}

// answer is the text of a message, or, when it has none, its tool calls one per line.
func (m chatMessage) answer() string {
	if text := strings.TrimSpace(m.text); text != "" {
		return text
	}
	return strings.Join(m.calls, "\n")
}

// callLine is the line of one requested tool call, and false when its arguments cannot be encoded. The arguments are
// compact JSON; a JSON-encoded string is decoded first.
func callLine(name string, args any, hasArgs bool) (string, bool) {
	if !hasArgs {
		return "Tool call requested: " + name, true
	}
	if s, ok := args.(string); ok {
		var decoded any
		if json.Unmarshal([]byte(s), &decoded) == nil {
			args = decoded
		}
	}
	var buf strings.Builder
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if enc.Encode(args) != nil {
		return "", false
	}
	return "Tool call requested: " + name + " " + strings.TrimSpace(buf.String()), true
}

// toolCalls reads the tool calls of a message, each shape only in its own format: `tool_call` parts in an OTel GenAI
// `parts` message, `tool_calls` entries (`type: "function"`) in a chat `content` message. It is false, and the message is
// not read, when a tool call is in the other format's place, when an entry is not valid or when a call cannot be encoded.
func toolCalls(m map[string]any, content any, format contentFormat) ([]string, bool) {
	list, _ := content.([]any)
	// A missing key, null and an empty list mean no calls; any other value that is not a list is not read.
	calls, isList := m["tool_calls"].([]any)
	if m["tool_calls"] != nil && !isList {
		return nil, false
	}
	switch format {
	case partsFormat:
		if len(calls) > 0 {
			return nil, false
		}
		return partCalls(list)
	case chatFormat:
		if slices.ContainsFunc(list, isToolCallPart) {
			return nil, false
		}
		return chatCalls(calls)
	case blocksFormat:
		// Strands content blocks are not a message: they never come through messageList.
	}
	return nil, true
}

// isToolCallPart reports whether a part is of the type `tool_call`.
func isToolCallPart(e any) bool {
	p, _ := e.(map[string]any)
	return p["type"] == "tool_call"
}

// partCalls is the lines of the `tool_call` parts of a `parts` list; false when one is not valid.
func partCalls(list []any) ([]string, bool) {
	var out []string
	for _, e := range list {
		if !isToolCallPart(e) {
			continue
		}
		p, _ := e.(map[string]any)
		name, _ := p["name"].(string)
		args, hasArgs := p["arguments"]
		line, ok := callLine(name, args, hasArgs)
		if name == "" || !ok {
			return nil, false
		}
		out = append(out, line)
	}
	return out, true
}

// chatCalls is the lines of a chat `tool_calls` list; false when an entry is not valid.
func chatCalls(list []any) ([]string, bool) {
	var out []string
	for _, e := range list {
		c, _ := e.(map[string]any)
		fn, _ := c["function"].(map[string]any)
		name, _ := fn["name"].(string)
		args, hasArgs := fn["arguments"]
		line, ok := callLine(name, args, true)
		if c["type"] != "function" || name == "" || !hasArgs || !ok {
			return nil, false
		}
		out = append(out, line)
	}
	return out, true
}

// normalizeRole is a role in lower case. No aliases: the roles are user, assistant, system and tool.
func normalizeRole(role string) string {
	return strings.ToLower(strings.TrimSpace(role))
}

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
	speaker = normalizeRole(speaker)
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

// messagesOf reads the documented shapes of messages; nil when v is none of them.
func messagesOf(v any, speaker string) []chatMessage {
	switch t := v.(type) {
	case string:
		return []chatMessage{{role: speaker, text: t}}
	case []any:
		if msgs, ok := messageList(t); ok {
			return msgs
		}
		if text, ok := contentText(t, blocksFormat); ok {
			return []chatMessage{{role: speaker, text: text}}
		}
	case map[string]any:
		return promptMessages(t)
	}
	return nil
}

// messageList reads a list of `{role, parts}` (OTel GenAI) or `{role, content}` (chat) messages.
func messageList(list []any) ([]chatMessage, bool) {
	var out []chatMessage
	for _, e := range list {
		m, ok := e.(map[string]any)
		if !ok {
			return nil, false
		}
		role, ok := m["role"].(string)
		if !ok {
			return nil, false
		}
		format, key := partsFormat, "parts"
		content, has := m[key]
		if !has {
			format, key = chatFormat, "content"
			content, has = m[key]
		}
		if !has {
			return nil, false
		}
		text, ok := contentText(content, format)
		if !ok {
			return nil, false
		}
		calls, ok := toolCalls(m, content, format)
		if !ok {
			return nil, false
		}
		out = append(out, chatMessage{role: normalizeRole(role), text: text, result: hasResultPart(content), calls: calls})
	}
	return out, len(out) > 0
}

// hasResultPart reports whether a content has the result of a tool among its parts.
func hasResultPart(content any) bool {
	list, _ := content.([]any)
	return slices.ContainsFunc(list, func(e any) bool {
		p, _ := e.(map[string]any)
		typ, _ := p["type"].(string)
		return typ == "tool_call_response"
	})
}

// promptMessages reads the Vercel AI SDK prompt object: `{prompt}` or `{messages}`, with an optional `system` and no
// other key.
func promptMessages(m map[string]any) []chatMessage {
	for k := range m {
		if k != "system" && k != "prompt" && k != "messages" {
			return nil
		}
	}
	var out []chatMessage
	if system, ok := m["system"].(string); ok {
		out = append(out, chatMessage{role: "system", text: system})
	}
	list, hasMessages := m["messages"].([]any)
	prompt, hasPrompt := m["prompt"].(string)
	if !hasMessages && !hasPrompt {
		return nil
	}
	if hasMessages {
		msgs, ok := messageList(list)
		if !ok {
			return nil
		}
		out = append(out, msgs...)
	}
	if hasPrompt {
		out = append(out, chatMessage{role: "user", text: prompt})
	}
	return out
}

// contentFormat is the documented structure of the content of a message.
type contentFormat int

const (
	partsFormat  contentFormat = iota // OTel GenAI `parts`: a list of `{type: "text", content}`
	chatFormat                        // chat `content`: a string, or a list of `{type: "text", text}`
	blocksFormat                      // Strands content blocks: a list of `{text}`
)

// contentText is the text of the content of a message in a format: the text parts of its list joined with a newline.
// Parts that are not text (tool calls, images) have no text. A content of another structure is not read.
func contentText(v any, format contentFormat) (string, bool) {
	if v == nil && format == chatFormat {
		return "", true
	}
	if s, ok := v.(string); ok && format == chatFormat {
		return s, true
	}
	list, ok := v.([]any)
	if !ok {
		return "", false
	}
	var texts []string
	for _, e := range list {
		part, ok := e.(map[string]any)
		if !ok {
			return "", false
		}
		text, ok := partText(part, format)
		if !ok {
			return "", false
		}
		if text != "" {
			texts = append(texts, text)
		}
	}
	return strings.Join(texts, "\n"), true
}

// partText is the text of one part: `{type: "text", content}` (parts), `{type: "text", text}` (chat) or `{text}` (blocks).
// A part of another type, or a Strands tool block, has no text; a part that is none of these is not read.
func partText(p map[string]any, format contentFormat) (string, bool) {
	typ, _ := p["type"].(string)
	if format == blocksFormat {
		if text, ok := p["text"].(string); ok && typ == "" {
			return text, true
		}
		_, toolUse := p["toolUse"]
		_, toolResult := p["toolResult"]
		return "", toolUse || toolResult
	}
	if typ == "" {
		return "", false
	}
	if typ != "text" {
		return "", true
	}
	key := "content"
	if format == chatFormat {
		key = "text"
	}
	text, ok := p[key].(string)
	return text, ok
}

// lastText is the trimmed text of the last message that match accepts and that has text.
func lastText(msgs []chatMessage, match func(role string) bool) (string, bool) {
	for _, m := range slices.Backward(msgs) {
		if text := m.answer(); text != "" && match(m.role) {
			return text, true
		}
	}
	return "", false
}

// lastUserText is the text of the last user message. A user message with no text is skipped only when it carries tool
// results (a transcript of a tool loop); otherwise there is no question: it is not an earlier turn's.
func lastUserText(msgs []chatMessage) (string, bool) {
	for _, m := range slices.Backward(msgs) {
		if m.role != "user" {
			continue
		}
		if text := strings.TrimSpace(m.text); text != "" {
			return text, true
		}
		if !m.result {
			return "", false
		}
	}
	return "", false
}

// pickMessage is the text a kind shows from the messages of a turn text: the last user (or assistant) message when the
// structure has roles, else the last text.
func pickMessage(kind plainKind, msgs []chatMessage) (string, bool) {
	if kind != plainQuestion && kind != plainAnswer {
		return "", false
	}
	if slices.ContainsFunc(msgs, func(m chatMessage) bool { return m.role != "" }) {
		if kind == plainQuestion {
			return lastUserText(msgs)
		}
		return lastText(msgs, func(role string) bool { return role == "assistant" })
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

// toolText is the input or result of a tool call: a JSON-quoted string without its quotes, or the text of a result given as
// text parts (a list, or one part; a part may be wrapped in a toolResult). Any other value (the arguments, a result with
// other fields) as stored, and so is a result whose text is empty.
func toolText(raw string) string {
	v, ok := decodeStructured(raw)
	if !ok {
		return raw
	}
	var parts []any
	switch t := v.(type) {
	case string:
		return t
	case []any:
		parts = t
	case map[string]any:
		parts = []any{t}
	}
	var texts []string
	for _, e := range parts {
		text, ok := resultPartText(e)
		if !ok {
			return raw
		}
		texts = append(texts, text)
	}
	if text := strings.Join(texts, "\n"); strings.TrimSpace(text) != "" {
		return text
	}
	return raw
}

// resultPartText is the text of a part of a tool result: `{text}`, `{type: "text", text}`, or a `{toolResult}` whose
// content is a list of those (next to `status` and `toolUseId`), with no other key.
func resultPartText(e any) (string, bool) {
	p, ok := e.(map[string]any)
	if !ok {
		return "", false
	}
	if result, ok := p["toolResult"].(map[string]any); ok && len(p) == 1 {
		content, isList := result["content"].([]any)
		if !isList || !onlyKeys(result, "content", "status", "toolUseId") {
			return "", false
		}
		var texts []string
		for _, c := range content {
			text, ok := strictTextPart(c)
			if !ok {
				return "", false
			}
			texts = append(texts, text)
		}
		return strings.Join(texts, "\n"), len(texts) > 0
	}
	return strictTextPart(e)
}

// strictTextPart is the text of `{text}` or `{type: "text", text}`, with no other key.
func strictTextPart(e any) (string, bool) {
	p, ok := e.(map[string]any)
	if !ok {
		return "", false
	}
	text, ok := p["text"].(string)
	typed := len(p) == 2 && p["type"] == "text"
	return text, ok && (len(p) == 1 || typed)
}

// onlyKeys reports whether m has no key but keys.
func onlyKeys(m map[string]any, keys ...string) bool {
	for k := range m {
		if !slices.Contains(keys, k) {
			return false
		}
	}
	return true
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
