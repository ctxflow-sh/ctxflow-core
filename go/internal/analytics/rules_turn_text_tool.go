package analytics

import (
	"bytes"
	"encoding/json"
	"slices"
	"strings"
)

// The texts of tool calls: the lines an answer that only calls tools shows, and the input and result of a tool call as
// plain text. Pure.

// callLine is the line of one requested tool call, and false when its arguments cannot be encoded. The arguments are the
// JSON as stored without its whitespace (numbers and order are kept); a JSON-encoded string is read as the JSON it holds.
func callLine(name string, args any, hasArgs bool) (string, bool) {
	if !hasArgs {
		return "Tool call requested: " + name, true
	}
	var encoded string
	switch a := args.(type) {
	case storedJSON:
		encoded = string(a)
	case string:
		var buf bytes.Buffer
		if json.Valid([]byte(a)) && json.Compact(&buf, []byte(a)) == nil {
			encoded = buf.String()
		}
	}
	if encoded == "" {
		var buf strings.Builder
		enc := json.NewEncoder(&buf)
		enc.SetEscapeHTML(false)
		if enc.Encode(args) != nil {
			return "", false
		}
		encoded = strings.TrimSpace(buf.String())
	}
	return "Tool call requested: " + name + " " + encoded, true
}

// callLinesOf is the lines of the tool calls of a message, each shape only in its own format: `tool_call` parts in an OTel
// GenAI `parts` message, `tool_calls` entries (`type: "function"`) in a chat `content` message. A call in the other
// format's place, an entry that is not valid and a call that cannot be encoded are left out.
func callLinesOf(o map[string]any) []string {
	// A missing key, null and an empty list mean no calls; any other value that is not a list is not read.
	calls, _ := o["tool_calls"].([]any)
	if _, has := o["parts"]; has {
		list, _ := o["parts"].([]any)
		return partCallLines(list)
	}
	if _, has := o["content"]; has {
		return chatCallLines(calls)
	}
	return nil
}

// isToolCallPart reports whether a part is of the type `tool_call`.
func isToolCallPart(e any) bool {
	p, _ := e.(map[string]any)
	return p["type"] == "tool_call"
}

// partCallLines is the lines of the valid `tool_call` parts of a `parts` list. A part the value was cut in says nothing:
// what it is may be in what is missing.
func partCallLines(list []any) (lines []string) {
	for _, e := range list {
		p, _ := e.(map[string]any)
		if !isToolCallPart(e) || isCut(p) {
			continue
		}
		name, _ := p["name"].(string)
		args, hasArgs := p["arguments"]
		if line, ok := callLine(name, args, hasArgs); ok && name != "" {
			lines = append(lines, line)
		}
	}
	return lines
}

// chatCallLines is the lines of the valid entries of a chat `tool_calls` list; a call the value was cut in says nothing.
func chatCallLines(list []any) (lines []string) {
	for _, e := range list {
		c, _ := e.(map[string]any)
		fn, _ := c["function"].(map[string]any)
		name, _ := fn["name"].(string)
		args, hasArgs := fn["arguments"]
		line, ok := callLine(name, args, true)
		if ok && !isCut(c) && c["type"] == "function" && name != "" && hasArgs {
			lines = append(lines, line)
		}
	}
	return lines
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

// toolText is the input or result of a tool call: a JSON-quoted string without its quotes, or the text of a result given as
// text parts (a list, or one part; a part may be wrapped in a toolResult). Any other value (the arguments, a result with
// other fields) as stored, and so is a result whose text is empty.
func toolText(raw string, cut bool) string {
	v, ok := decodeStructured(raw)
	if !ok {
		if text, quoted := quotedString(raw, cut); quoted {
			return text
		}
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
		if !isList || !onlyToolKeys(result, "content", "status", "toolUseId") {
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

// onlyToolKeys reports whether m has no key but keys.
func onlyToolKeys(m map[string]any, keys ...string) bool {
	for k := range m {
		if !slices.Contains(keys, k) {
			return false
		}
	}
	return true
}
