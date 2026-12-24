package analytics

import (
	"slices"
	"strings"
)

// One message and its parts, as the known chat formats write them. strict is for a value that only may hold messages:
// a role, a part type or a key the formats do not have means it holds something else. Pure.

// message is one chat message: who wrote it, what it says to a person, what it reasoned and whether it calls a tool.
type message struct {
	role     string
	text     []string
	thinking []string
	calls    bool
	// redacted is true when the message holds reasoning that cannot be read.
	redacted bool
	// callLines is one line per tool call the message requests in a documented shape (see callLinesOf).
	callLines []string
	// unknown is true when a lenient read skipped something of it.
	unknown bool
	// marks are the places in text of the media marks, which are not words the writer wrote.
	marks []int
	// results is true when the message holds the result of a tool.
	results bool
	// blocks is true for content blocks that came with no message around them: one message, not a list of them.
	blocks bool
	// lost is true in the place of a list of messages that was cut: what came last is not known.
	lost bool
}

func (m message) isPerson() bool { return m.role == "user" || m.role == "human" }

// decides is whether the message decides the question of its input: one of the person, unless it only carries tool
// results. One with no role never does.
func (m message) decides() bool { return m.isPerson() && !m.onlyResults() }

// ofTool is whether the message calls a tool or holds what one gave: one of the person that only carries tool results
// does, as a result answers the call of the message before it.
func (m message) ofTool() bool {
	return m.calls || m.onlyResults() || m.role == "tool" || m.role == "function"
}

func (m message) onlyResults() bool {
	return m.results && !m.unknown && len(m.marks) == 0 && len(m.text) == 0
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

// addMark adds the mark of a media part.
func (m *message) addMark(kind string) {
	m.marks = append(m.marks, len(m.text))
	m.text = append(m.text, "["+kind+"]")
}

func (m message) fromModel() bool {
	return m.role == "assistant" || m.role == "model" || m.role == "ai"
}

// reasons is whether the message holds reasoning.
func (m message) reasons() bool { return len(m.thinking) > 0 || m.redacted }

// says is whether the message holds a text, reasoning or a tool call.
func (m message) says() bool { return len(m.text) > 0 || m.calls || m.reasons() }

var (
	knownRoles = []string{"user", "human", "assistant", "model", "ai", "system", "developer", "tool", "function"}
	// messageKeys are the keys a message of a chat format can have.
	messageKeys = []string{
		"role", "content", "parts", "blocks", "name", "id", "status", "tool_calls", "tool_call_id", "function_call", "refusal",
		"reasoning_content", "reasoning", "annotations", "audio", "finish_reason", "additional_kwargs", "response_metadata",
		"usage_metadata", "invalid_tool_calls", "providerOptions", "providerMetadata", "reasoning_details",
	}
	// responseKeys are those a message that is a whole response has besides.
	responseKeys = []string{"type", "model", "stop_reason", "stop_sequence", "usage", "container", "context_management"}
	payloadKeys  = []string{"content", "parts", "blocks", "tool_calls", "function_call", "reasoning_content", "reasoning", "refusal"}
)

// onlyKeys is whether o has no key outside the lists. A null member says nothing: SDK dumps write every field.
func onlyKeys(o map[string]any, lists ...[]string) bool {
	for key := range o {
		if key != cutKey && o[key] != nil && !slices.ContainsFunc(lists, func(list []string) bool { return slices.Contains(list, key) }) {
			return false
		}
	}
	return true
}

func isCut(o map[string]any) bool {
	_, cut := o[cutKey]
	return cut
}

// startsCall is whether an object the value was cut in is seen to be a tool call, or to hold one: its type is that of a
// tool part, it has the member of a call with no type, or its `tool_calls` list has begun.
func startsCall(o map[string]any) bool {
	if !isCut(o) {
		return false
	}
	calls, _ := o["tool_calls"].([]any)
	has := func(key string) bool { return o[key] != nil || o[cutKey] == key }
	return len(calls) > 0 || o[cutKey] == "tool_calls" || slices.Contains(toolParts, partKind(o)) ||
		has("toolUse") || slices.ContainsFunc(untypedCalls, has)
}

// readMessage is the message an object is; role is that of one that names none. ok is false when it is no message.
func readMessage(o map[string]any, role string, strict bool) (m message, ok bool) {
	typed := typeRole(o)
	if typed != "" {
		role = typed
	}
	if named, isText := o["role"].(string); isText {
		role = strings.ToLower(named)
	}
	if role == "" || (strict && !strictMessage(o, role)) {
		return message{}, false
	}
	m = message{role: role, calls: hasCalls(o)}
	m.addReasoning(o)
	if text, isText := o["refusal"].(string); isText {
		add(&m.text, text)
	}
	for _, key := range []string{"parts", "content", "blocks"} {
		if !m.addContent(o[key], strict) {
			return message{}, false
		}
	}
	if typeRole(o) == "" {
		m.callLines = callLinesOf(o)
	}
	return m, true
}

func hasCalls(o map[string]any) bool {
	calls, _ := o["tool_calls"].([]any)
	return len(calls) > 0 || o["function_call"] != nil
}

// addReasoning adds the reasoning a message carries beside its content: one text, or else the details of OpenRouter.
func (m *message) addReasoning(o map[string]any) {
	for _, key := range []string{"reasoning_content", "reasoning"} {
		if text, isText := o[key].(string); isText {
			add(&m.thinking, text)
			return
		}
	}
	// LangChain keeps it with the other extras of the message.
	extras, _ := o["additional_kwargs"].(map[string]any)
	if text, isText := extras["reasoning_content"].(string); isText {
		add(&m.thinking, text)
	}
	details, _ := o["reasoning_details"].([]any)
	for _, detail := range details {
		if d, ok := detail.(map[string]any); ok {
			addString(&m.thinking, d, "text", "summary")
		}
	}
}

// strictMessage is whether the role and the keys of an object are those of a chat message.
func strictMessage(o map[string]any, role string) bool {
	if !slices.Contains(knownRoles, role) {
		return false
	}
	extra := []string{}
	switch {
	case o["type"] == "message":
		extra = responseKeys
	case typeRole(o) != "":
		extra = []string{"type"}
	}
	if !onlyKeys(o, messageKeys, extra) {
		return false
	}
	return isCut(o) || slices.ContainsFunc(payloadKeys, func(key string) bool { _, has := o[key]; return has })
}

// addContent adds the content of a message: nothing, a text or a list of parts.
func (m *message) addContent(v any, strict bool) bool {
	switch v := v.(type) {
	case nil:
	case string:
		add(&m.text, v)
	case []any:
		for _, item := range v {
			part, isObject := item.(map[string]any)
			switch {
			case isObject:
				if !m.addPart(part, strict) {
					return false
				}
			case strict:
				return false
			default:
				m.unknown = true
			}
		}
	default:
		m.unknown = true
		return !strict
	}
	return true
}

// The kinds of part that are not a text of the message, and the keys a part that is one can have.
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
	// strandsMedia is the mark of each media block of Strands (a Bedrock ContentBlock).
	strandsMedia     = map[string]string{"image": "image", "document": "file", "video": "video"}
	textPartKeys     = []string{"type", "block_type", "text", "content", "annotations", "citations", "cache_control", "logprobs", "thought", "thoughtSignature", "thought_signature", "providerOptions", "providerMetadata"}
	thinkingPartKeys = []string{"type", "block_type", "thinking", "content", "text", "summary", "signature", "id", "encrypted_content", "status", "reasoning", "providerOptions", "providerMetadata"}
	// untypedCalls and untypedMedia are the members that say what a part without a type is.
	untypedCalls = []string{"functionCall", "function_call", "functionResponse", "function_response", "executableCode", "codeExecutionResult"}
	// untypedResults are those of untypedCalls that hold a result.
	untypedResults = []string{"functionResponse", "function_response", "codeExecutionResult"}
	untypedMedia   = []string{"inlineData", "inline_data", "fileData", "file_data"}
)

func partKind(part map[string]any) string {
	if kind, ok := part["type"].(string); ok {
		return kind
	}
	kind, _ := part["block_type"].(string)
	return kind
}

// addPart adds one part by its kind; false when a strict read does not know it. A part cut before its end says nothing:
// what it is may be in what is missing, except that a tool call it is seen to start was requested.
func (m *message) addPart(part map[string]any, strict bool) bool {
	if isCut(part) {
		m.addCutPart(part)
		return true
	}
	kind := partKind(part)
	switch {
	case kind == "":
		return m.addUntypedPart(part, strict)
	case kind == "text" || kind == "input_text" || kind == "output_text":
		return m.addTextPart(part, strict)
	case kind == "reasoning" || kind == "thinking":
		m.addThinkingPart(part)
		return !strict || onlyKeys(part, thinkingPartKeys)
	case kind == "refusal":
		addString(&m.text, part, "refusal", "content")
	case kind == "redacted_thinking":
		m.redacted = true
	case slices.Contains(toolParts, kind):
		m.calls = true
		m.results = m.results || slices.Contains(resultParts, kind)
	case mediaParts[kind] != "":
		mark := mediaParts[kind]
		if modality, ok := part["modality"].(string); ok {
			mark = modality
		}
		m.addMark(mark)
	default:
		m.unknown = true
		return !strict
	}
	return true
}

// addCutPart adds what is seen of a part the value was cut in: a tool call or result it starts.
func (m *message) addCutPart(part map[string]any) {
	m.calls = m.calls || startsCall(part)
	m.results = m.results || slices.Contains(resultParts, partKind(part))
}

// addUntypedPart adds a part that names no type: a text, which may be a thought, a call or a file.
func (m *message) addUntypedPart(part map[string]any, strict bool) bool {
	has := func(key string) bool { return part[key] != nil }
	switch {
	case !strict && m.addStrandsBlock(part):
	case has("text"):
		return m.addTextPart(part, strict)
	case slices.ContainsFunc(untypedCalls, has):
		m.calls = true
		m.results = m.results || slices.ContainsFunc(untypedResults, has)
	case slices.ContainsFunc(untypedMedia, has):
		m.addMark("file")
	default:
		m.unknown = true
		return !strict
	}
	return true
}

// addReplyBlock adds a block that comes with no message around it: a tool call the value was cut in, or a Strands block
// of reasoning, of a tool or of media; false for any other part.
func (m *message) addReplyBlock(part map[string]any) bool {
	if startsCall(part) {
		m.addCutPart(part)
		return true
	}
	return partKind(part) == "" && m.addStrandsBlock(part)
}

// addStrandsBlock adds a Strands block that holds reasoning, a tool call or result, or media; false for any other part.
func (m *message) addStrandsBlock(part map[string]any) bool {
	if len(part) != 1 {
		return false
	}
	if content, ok := part["reasoningContent"].(map[string]any); ok {
		text, _ := content["reasoningText"].(map[string]any)
		addString(&m.thinking, text, "text")
		m.redacted = true
		return true
	}
	for member, mark := range strandsMedia {
		if isObject(part[member]) {
			m.addMark(mark)
			return true
		}
	}
	if part["toolUse"] == nil && part["toolResult"] == nil {
		return false
	}
	m.calls = true
	m.results = m.results || part["toolResult"] != nil
	return true
}

func (m *message) addTextPart(part map[string]any, strict bool) bool {
	to := &m.text
	if part["thought"] == true {
		to = &m.thinking
	}
	_, hasText := part["text"].(string)
	_, hasContent := part["content"].(string)
	addString(to, part, "text", "content")
	return !strict || ((hasText || hasContent) && onlyKeys(part, textPartKeys))
}

// addThinkingPart adds the reasoning of a part: the texts of its summary, or of the list that holds it (the `thinking`
// of Mistral, the `content` of the responses API), or else its one text.
func (m *message) addThinkingPart(part map[string]any) {
	for _, key := range []string{"summary", "thinking", "content"} {
		blocks, _ := part[key].([]any)
		before := len(m.thinking)
		for _, b := range blocks {
			if block, ok := b.(map[string]any); ok {
				addString(&m.thinking, block, "text")
			}
		}
		if len(m.thinking) > before {
			return
		}
	}
	addString(&m.thinking, part, "thinking", "content", "text", "reasoning")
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
