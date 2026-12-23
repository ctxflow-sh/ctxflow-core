package semconv

import (
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"

	"golang.org/x/text/unicode/norm"
)

// NormalizeKey is the NFKC-normalized, lower-cased key: the form the content patterns and the text readers match on.
// The SQL readers only have lower(), not NFKC: a key written with compatibility characters is gated at ingest but not
// matched by them, so its text is not shown (it never leaks).
func NormalizeKey(key string) string { return strings.ToLower(norm.NFKC.String(key)) }

// Which stored texts are the input and the output of a span. Every reader and the ingest priority of the text store
// use these tables, so a dialect is added in one place. Keys are matched as the text store holds them: as the client
// sent them (the content patterns are matched on the normalized key, the store keeps the original one).

// TextRole says whether a text is the input or the output of a span.
type TextRole string

// The roles of a text.
const (
	TextInput  TextRole = "input"
	TextOutput TextRole = "output"
)

// The keys that hold a whole input or output, in priority order: first match wins.
var (
	inputTextKeys = []string{
		"input.value", "gen_ai.input.messages", "gen_ai.tool.call.arguments", "traceloop.entity.input", "gen_ai.prompt",
		"ai.prompt.messages", "ai.prompt", "ai.toolCall.args", "langfuse.observation.input", "mlflow.spanInputs",
		"gcp.vertex.agent.llm_request", "gcp.vertex.agent.tool_call_args", "lk.pii.user_input", "lk.pii.chat_ctx",
		"lk.pii.function_tool.arguments", "pydantic_ai.all_messages", "tool_arguments", "openai.agents.function.input",
		"flue.turn.input", "flue.tool.arguments", "genkit:input", "gen_ai.task.input",
	}
	outputTextKeys = []string{
		"output.value", "gen_ai.output.messages", "gen_ai.tool.call.result", "traceloop.entity.output", "gen_ai.completion",
		"ai.response.text", "ai.response.object", "ai.toolCall.result", "langfuse.observation.output", "mlflow.spanOutputs",
		"gcp.vertex.agent.llm_response", "gcp.vertex.agent.tool_response", "lk.pii.response.text", "lk.pii.function_tool.output",
		"final_result", "tool_response", "openai.agents.function.output", "flue.turn.output", "flue.tool.result",
		"genkit:output", "gen_ai.task.output",
	}
)

var normalizedKeys = sync.OnceValue(func() map[TextRole][]string {
	out := map[TextRole][]string{}
	for role, list := range map[TextRole][]string{TextInput: inputTextKeys, TextOutput: outputTextKeys} {
		for _, k := range list {
			out[role] = append(out[role], NormalizeKey(k))
		}
	}
	return out
})

var textKeySet = sync.OnceValue(func() map[string]bool {
	set := map[string]bool{}
	for _, list := range normalizedKeys() {
		for _, k := range list {
			set[k] = true
		}
	}
	return set
})

// TextKeys is the keys that hold the whole input (or output) of a span, in priority order, in normalized form (see
// NormalizeKey): match them against NormalizeKey of a stored key. The list is shared: do not change it.
func TextKeys(role TextRole) []string { return normalizedKeys()[role] }

// IsTextKey reports whether key is one of TextKeys of any role.
func IsTextKey(key string) bool { return textKeySet()[NormalizeKey(key)] }

// Field of an indexed message.
const (
	MessageContent = "content"
	MessageRole    = "role"
)

// IndexedMessageKeyPattern is the POSIX regular expression of the keys of the indexed messages of a role: the
// OpenInference `llm.{input,output}_messages.{i}.message.{content,role}` and the legacy
// `gen_ai.{prompt,completion}.{i}.{content,role}`.
func IndexedMessageKeyPattern(role TextRole) string {
	if role == TextInput {
		return `^(llm\.input_messages\.[0-9]+\.message\.(content|role)|gen_ai\.prompt\.[0-9]+\.(content|role))$`
	}
	return `^(llm\.output_messages\.[0-9]+\.message\.(content|role)|gen_ai\.completion\.[0-9]+\.(content|role))$`
}

var indexedMessageRe = regexp.MustCompile(`^(?:llm\.(input|output)_messages\.([0-9]+)\.message\.(content|role)|gen_ai\.(prompt|completion)\.([0-9]+)\.(content|role))$`)

// ParseIndexedMessageKey splits the key of an indexed message into the role of the text, the message index and the
// field (MessageContent or MessageRole).
func ParseIndexedMessageKey(key string) (role TextRole, index int, field string, ok bool) {
	m := indexedMessageRe.FindStringSubmatch(NormalizeKey(key))
	if m == nil {
		return "", 0, "", false
	}
	kind, number, field := m[1], m[2], m[3]
	if kind == "" {
		kind, number, field = m[4], m[5], m[6]
	}
	index, err := strconv.Atoi(number)
	if err != nil {
		return "", 0, "", false
	}
	if kind == "input" || kind == "prompt" {
		return TextInput, index, field, true
	}
	return TextOutput, index, field, true
}

// IsTextCopyKey reports whether an attribute that stays on the span is also stored as a text: the role of an
// indexed message, which a reader needs to label its content.
func IsTextCopyKey(key string) bool {
	_, _, field, ok := ParseIndexedMessageKey(key)
	return ok && field == MessageRole
}

// EventText says which attribute of which span event is an input or an output of the span, and the key it is stored
// under. When Attribute is not a content key by itself (`content`), the text is stored under Key, which names the
// event, so the gate and the readers can tell it from any other `content` attribute.
type EventText struct {
	Event     string
	Attribute string
	Key       string
	Role      TextRole
	// Speaker labels the text in an assembled input or output; empty when the text says it itself.
	Speaker string
}

var eventTexts = []EventText{
	{"gen_ai.content.prompt", "gen_ai.prompt", "gen_ai.prompt", TextInput, ""},
	{"gen_ai.system.message", "content", "gen_ai.system.message.content", TextInput, "system"},
	{"gen_ai.user.message", "content", "gen_ai.user.message.content", TextInput, "user"},
	{"gen_ai.tool.message", "content", "gen_ai.tool.message.content", TextInput, "tool"},
	{"gen_ai.client.inference.operation.details", "gen_ai.input.messages", "gen_ai.input.messages", TextInput, ""},
	{"gen_ai.content.completion", "gen_ai.completion", "gen_ai.completion", TextOutput, ""},
	{"gen_ai.choice", "message", "gen_ai.choice.message", TextOutput, ""},
	{"gen_ai.assistant.message", "content", "gen_ai.assistant.message.content", TextOutput, "assistant"},
	// Tool calls of a message carry function arguments: gated like a content, shown as no role.
	{"gen_ai.assistant.message", "tool_calls", "gen_ai.assistant.message.tool_calls", "", ""},
	{"gen_ai.choice", "tool_calls", "gen_ai.choice.tool_calls", "", ""},
	// The result of a tool a choice event carries (Strands).
	{"gen_ai.choice", "tool.result", "gen_ai.choice.tool.result", "", ""},
	{"gen_ai.client.inference.operation.details", "gen_ai.output.messages", "gen_ai.output.messages", TextOutput, ""},
}

// EventTextKey is the key a text store holds the attribute of a span event under, when it differs from the attribute
// key (an event text the gate cannot know by the attribute alone); ok is false when the attribute is stored as sent.
func EventTextKey(event, attribute string) (key string, ok bool) {
	for _, e := range eventTexts {
		if e.Event == event && e.Attribute == attribute && e.Key != attribute {
			return e.Key, true
		}
	}
	return "", false
}

// EventTextsOf is the event texts of a role, in the order a reader lists them.
func EventTextsOf(role TextRole) []EventText {
	var out []EventText
	for _, e := range eventTexts {
		if e.Role == role {
			out = append(out, e)
		}
	}
	return out
}

// IsEventTextKey reports whether key is the stored key of an event text of the role.
func IsEventTextKey(role TextRole, key string) bool {
	return slices.ContainsFunc(eventTexts, func(e EventText) bool { return e.Role == role && e.Key == NormalizeKey(key) })
}

// EventTextKeys is the stored keys of the event texts of a role, without repeats.
func EventTextKeys(role TextRole) []string {
	var keys []string
	for _, e := range eventTexts {
		if e.Role == role && !slices.Contains(keys, e.Key) {
			keys = append(keys, e.Key)
		}
	}
	return keys
}

// IsTurnTextKey reports whether a text with this key (of a span event or of the span itself) can be the input or the
// output of a span: the ingest keeps such texts first when the caps leave some out.
func IsTurnTextKey(event bool, key string) bool {
	if event {
		return IsEventTextKey(TextInput, key) || IsEventTextKey(TextOutput, key)
	}
	if _, _, _, ok := ParseIndexedMessageKey(key); ok {
		return true
	}
	return IsTextKey(key)
}
