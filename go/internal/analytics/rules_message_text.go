package analytics

import (
	"encoding/json"
	"slices"
	"strings"
)

// The plain text of a question or an answer that was recorded as chat messages in JSON: the last user message is the
// question, the text of the assistant is the answer and its reasoning parts are the thinking. The shapes read are those
// of the GenAI conventions (`parts`), of the chat APIs (`content`, `choices`, `output`) and of the frameworks that wrap
// them in `messages`. A value of any other shape stays as it is. Pure.

// message is one chat message: who wrote it, what it says and what it reasoned.
type message struct {
	role     string
	text     []string
	thinking []string
}

// maybeMessages is whether the value can be messages in JSON.
func maybeMessages(value string) bool {
	trimmed := strings.TrimSpace(value)
	return strings.HasPrefix(trimmed, "{") || strings.HasPrefix(trimmed, "[")
}

// questionText is the text of the last user message that has one; else value.
func questionText(value string) string {
	messages := messagesOf(value)
	for _, m := range slices.Backward(messages) {
		if (m.role == "user" || m.role == "human") && len(m.text) > 0 {
			return strings.Join(m.text, "\n")
		}
	}
	return value
}

// answerText is the text the assistant wrote after the last user message; else value.
func answerText(value string) string {
	var text []string
	for _, m := range repliesOf(value) {
		text = append(text, m.text...)
	}
	if len(text) == 0 {
		return value
	}
	return strings.Join(text, "\n")
}

// thinkingOf is the reasoning of the assistant after the last user message, part by part; empty when value holds none.
func thinkingOf(value string) []string {
	var out []string
	for _, m := range repliesOf(value) {
		out = append(out, m.thinking...)
	}
	return out
}

// repliesOf is the assistant messages after the last user message.
func repliesOf(value string) []message {
	var out []message
	for _, m := range messagesOf(value) {
		switch m.role {
		case "user", "human":
			out = nil
		case "assistant", "model", "ai":
			out = append(out, m)
		}
	}
	return out
}

// messagesOf is the messages a value holds; nil when it holds no shape that is read.
func messagesOf(value string) []message {
	if !maybeMessages(value) {
		return nil
	}
	var parsed any
	if err := json.Unmarshal([]byte(value), &parsed); err != nil {
		return nil
	}
	return readMessages(parsed, "")
}

// readMessages reads a message, a list of them or an object that wraps them. role is that of an item that names none.
func readMessages(v any, role string) []message {
	switch v := v.(type) {
	case []any:
		var out []message
		for _, item := range v {
			out = append(out, readMessages(item, role)...)
		}
		return out
	case map[string]any:
		return readObject(v, role)
	}
	return nil
}

func readObject(o map[string]any, role string) []message {
	if wrapped, ok := readWrapper(o, role); ok {
		return wrapped
	}
	if t, _ := o["type"].(string); t == "reasoning" {
		m := message{role: "assistant"}
		m.addPart(o)
		return []message{m}
	}
	if named, ok := o["role"].(string); ok {
		role = strings.ToLower(named)
	}
	if role == "" {
		return nil
	}
	return []message{messageOf(o, role)}
}

// readWrapper reads an object that holds messages rather than being one; false for any other.
func readWrapper(o map[string]any, role string) ([]message, bool) {
	if list, ok := o["messages"].([]any); ok {
		return readMessages(list, role), true
	}
	if list, ok := o["choices"].([]any); ok {
		var out []message
		for _, c := range list {
			if choice, ok := c.(map[string]any); ok {
				out = append(out, readMessages(choice["message"], "assistant")...)
			}
		}
		return out, true
	}
	if list, ok := o["output"].([]any); ok {
		return readMessages(list, "assistant"), true
	}
	if inner, ok := o["message"].(map[string]any); ok {
		return readObject(inner, role), true
	}
	return nil, false
}

// messageOf is the message an object with a role is.
func messageOf(o map[string]any, role string) message {
	m := message{role: role}
	for _, key := range []string{"reasoning_content", "reasoning"} {
		if text, ok := o[key].(string); ok {
			add(&m.thinking, text)
		}
	}
	for _, key := range []string{"parts", "content", "blocks"} {
		if m.addContent(o[key]) {
			break
		}
	}
	return m
}

// addContent adds the content of a message, a text or a list of parts; false when v is neither.
func (m *message) addContent(v any) bool {
	switch v := v.(type) {
	case string:
		add(&m.text, v)
	case []any:
		for _, item := range v {
			if part, ok := item.(map[string]any); ok {
				m.addPart(part)
			} else if text, ok := item.(string); ok {
				add(&m.text, text)
			}
		}
	default:
		return false
	}
	return true
}

// addPart adds one part by its kind; parts of other kinds (tool calls, images) are no text.
func (m *message) addPart(part map[string]any) {
	kind, _ := part["type"].(string)
	if kind == "" {
		kind, _ = part["block_type"].(string)
	}
	switch kind {
	case "", "text", "input_text", "output_text":
		addString(&m.text, part, "text", "content")
	case "reasoning", "thinking":
		if summary, ok := part["summary"].([]any); ok {
			for _, s := range summary {
				if block, ok := s.(map[string]any); ok {
					addString(&m.thinking, block, "text")
				}
			}
			return
		}
		addString(&m.thinking, part, "thinking", "content", "text")
	}
}

// addString adds the first of the keys that holds a text.
func addString(to *[]string, o map[string]any, keys ...string) {
	for _, key := range keys {
		if text, ok := o[key].(string); ok {
			add(to, text)
			return
		}
	}
}

func add(to *[]string, text string) {
	if strings.TrimSpace(text) != "" {
		*to = append(*to, text)
	}
}
