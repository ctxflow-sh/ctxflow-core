package analytics

import (
	"slices"
	"strings"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/semconv"
)

// The canonical message every vocabulary is read into, and the parts of its content. Pure.

// msgState is whether a message was kept whole.
type msgState int

const (
	msgWhole msgState = iota
	// msgCut is a message of a value cut at its end when it was stored.
	msgCut
	// msgLost is a message whose content has no value: who wrote it may still be known.
	msgLost
)

// thought is one part of reasoning and the row it was read from.
type thought struct {
	text string
	row  *textRow
}

// message is one chat message: who wrote it, what it says to a person, what it reasoned and whether it calls a tool.
type message struct {
	// role is empty when the message names none.
	role     string
	text     []string
	thinking []thought
	calls    bool
	// callLines is one line per tool call the message requests in a documented shape (see callLinesOf).
	callLines []string
	// marks are the places in text of the media marks, which are not words the writer wrote.
	marks []int
	// results is true when the message holds the result of a tool, and other when it also holds something else unread.
	results, other bool
	state          msgState
	// lostRow is the row that says why a lost message has no value.
	lostRow *textRow
}

func (m message) isPerson() bool { return semconv.IsPersonRole(m.role) }

func (m message) fromModel() bool {
	return m.role == "assistant" || m.role == "model" || m.role == "ai"
}

// decides is whether the message decides the question of its input: one of the person, unless it only carries tool
// results. One with no role never does.
func (m message) decides() bool { return m.isPerson() && !m.onlyResults() }

// ofTool is whether the message calls a tool or holds what one gave.
func (m message) ofTool() bool { return m.calls || m.role == "tool" || m.role == "function" }

func (m message) onlyResults() bool {
	return m.results && !m.other && m.state == msgWhole && len(m.text) == 0
}

// written is the texts of the message without its media marks.
func (m message) written() []string {
	var out []string
	for i, text := range m.text {
		if !slices.Contains(m.marks, i) {
			out = append(out, text)
		}
	}
	return out
}

// lose marks the message as one that has no value for the reason row gives.
func (m *message) lose(row *textRow) {
	m.state, m.lostRow = msgLost, row
}

// merge adds what another part of the same message holds; the speaker stays.
func (m *message) merge(b message) {
	for _, i := range b.marks {
		m.marks = append(m.marks, len(m.text)+i)
	}
	m.text = append(m.text, b.text...)
	m.thinking = append(m.thinking, b.thinking...)
	m.callLines = append(m.callLines, b.callLines...)
	m.calls = m.calls || b.calls
	m.results = m.results || b.results
	m.other = m.other || b.other
}

// addMark adds the mark of a media part.
func (m *message) addMark(kind string) {
	m.marks = append(m.marks, len(m.text))
	m.text = append(m.text, "["+kind+"]")
}

func (m *message) addText(text string) {
	if strings.TrimSpace(text) != "" {
		m.text = append(m.text, text)
	}
}

func (m *message) think(text string) {
	if strings.TrimSpace(text) != "" {
		m.thinking = append(m.thinking, thought{text: text})
	}
}

// The kinds of part that are not a text of the message.
var (
	toolParts = []string{
		"tool_call", "tool_call_response", "tool_use", "tool_result", "function_call", "function_call_output",
		"server_tool_use", "server_tool_call", "server_tool_call_response", "web_search_tool_result",
		"tool-call", "tool-result", "tool-approval-request", "tool-approval-response",
	}
	mediaParts = map[string]string{
		"image": "image", "image_url": "image", "input_image": "image", "audio": "audio", "input_audio": "audio",
		"video": "video", "file": "file", "input_file": "file", "document": "file", "blob": "attachment", "uri": "attachment",
	}
	// resultParts are the tool parts that hold the result of a call.
	resultParts = []string{"tool_call_response", "tool_result", "function_call_output", "server_tool_call_response", "web_search_tool_result", "tool-result", "tool-approval-response"}
	textParts   = []string{"text", "input_text", "output_text"}
	otherParts  = []string{"reasoning", "thinking", "redacted_thinking", "refusal"}
	// converseBlocks are the members of a Bedrock ContentBlock, of which a block has one.
	converseBlocks = []string{"text", "toolUse", "toolResult", "image", "document", "video", "reasoningContent"}
	// untypedCalls are the members that say a part without a type is a tool call or result.
	untypedCalls = []string{"toolUse", "toolResult", "functionCall", "function_call", "functionResponse", "function_response"}
	// converseMedia is the mark of each media block.
	converseMedia = map[string]string{"image": "image", "document": "file", "video": "video"}
)

func partKind(part map[string]any) string {
	kind, _ := part["type"].(string)
	return kind
}

// isBlock is whether an object is a content block of a known kind: a typed part, or a ContentBlock.
func isBlock(part map[string]any) bool {
	if part["role"] != nil {
		return false
	}
	if kind := partKind(part); kind != "" {
		return slices.Contains(textParts, kind) || slices.Contains(otherParts, kind) || slices.Contains(toolParts, kind) || mediaParts[kind] != ""
	}
	return len(part) == 1 && slices.ContainsFunc(converseBlocks, func(member string) bool { return part[member] != nil })
}

// startsBlock is whether an object the value was cut in is seen to be a content block of a tool call or result.
func startsBlock(o map[string]any) bool {
	return startsCall(o) && o["role"] == nil && o["tool_calls"] == nil && o[cutKey] != "tool_calls"
}

// addPart adds one part by its kind. A part cut before its end says nothing: what it is may be in what is missing,
// except for a tool call or result it is seen to start.
func (m *message) addPart(part map[string]any) {
	if isCut(part) {
		m.calls = m.calls || startsCall(part)
		m.addCutThinking(part)
		return
	}
	switch kind := partKind(part); {
	case kind == "":
		m.addContentBlock(part)
	case slices.Contains(textParts, kind):
		m.addText(stringOf(part, "text", "content"))
	case kind == "reasoning" || kind == "thinking":
		m.addThinking(part)
	case kind == "refusal":
		m.addText(stringOf(part, "refusal", "content"))
	case slices.Contains(toolParts, kind):
		m.calls = true
		m.results = m.results || slices.Contains(resultParts, kind)
	case mediaParts[kind] != "":
		mark := mediaParts[kind]
		if modality, ok := part["modality"].(string); ok {
			mark = modality
		}
		m.addMark(mark)
	case kind != "redacted_thinking":
		m.other = true
	}
}

// addCutThinking adds what is left of the reasoning of a part the value was cut in, when the part is seen to hold
// reasoning: the start of a thought is still one.
func (m *message) addCutThinking(part map[string]any) {
	switch kind := partKind(part); {
	case kind == "reasoning" || kind == "thinking":
		m.addThinking(part)
	case kind == "" && part["reasoningContent"] != nil:
		m.addContentBlock(part)
	}
}

// addContentBlock adds a part that names no type, as a Bedrock ContentBlock.
func (m *message) addContentBlock(part map[string]any) {
	if reasoning, ok := part["reasoningContent"].(map[string]any); ok {
		text, _ := reasoning["reasoningText"].(map[string]any)
		m.think(thoughtOf(text, "text"))
		return
	}
	for member, mark := range converseMedia {
		if isObject(part[member]) {
			m.addMark(mark)
			return
		}
	}
	switch {
	case part["toolUse"] != nil || part["toolResult"] != nil:
		m.calls = true
		m.results = m.results || part["toolResult"] != nil
	case part["text"] != nil:
		m.addText(stringOf(part, "text"))
	default:
		m.other = true
	}
}

// addThinking adds the reasoning of a part: the texts of its summary, or of the list that holds it (the `thinking` of
// Mistral, the `content` of the responses API), or else its one text.
func (m *message) addThinking(part map[string]any) {
	for _, key := range []string{"summary", "thinking", "content"} {
		blocks, _ := part[key].([]any)
		before := len(m.thinking)
		for _, b := range blocks {
			if block, ok := b.(map[string]any); ok {
				m.think(thoughtOf(block, "text"))
			}
		}
		if len(m.thinking) > before {
			return
		}
	}
	m.think(thoughtOf(part, "thinking", "content", "text", "reasoning"))
}

// addContent adds the content of a message: nothing, a text or a list of parts.
func (m *message) addContent(v any) {
	switch v := v.(type) {
	case nil:
	case string:
		m.addText(v)
	case []any:
		for _, item := range v {
			if part, ok := item.(map[string]any); ok {
				m.addPart(part)
			} else {
				m.other = true
			}
		}
	default:
		m.other = true
	}
}

// thoughtOf is the first of the keys that holds reasoning, else what is left of the one the value was cut in.
func thoughtOf(o map[string]any, keys ...string) string {
	if text := stringOf(o, keys...); text != "" {
		return text
	}
	if slices.ContainsFunc(keys, func(key string) bool { return o[cutKey] == key }) {
		return stringOf(o, headKey)
	}
	return ""
}

// stringOf is the first of the keys that holds a text.
func stringOf(o map[string]any, keys ...string) string {
	for _, key := range keys {
		if text, ok := o[key].(string); ok {
			return text
		}
	}
	return ""
}

func isObject(v any) bool {
	_, ok := v.(map[string]any)
	return ok
}

func isCut(o map[string]any) bool {
	_, cut := o[cutKey]
	return cut
}

// startsCall is whether an object the value was cut in is seen to be a tool call or result, or to hold one.
func startsCall(o map[string]any) bool {
	if !isCut(o) {
		return false
	}
	calls, _ := o["tool_calls"].([]any)
	has := func(key string) bool { return o[key] != nil || o[cutKey] == key }
	return len(calls) > 0 || o[cutKey] == "tool_calls" || slices.Contains(toolParts, partKind(o)) || slices.ContainsFunc(untypedCalls, has)
}
