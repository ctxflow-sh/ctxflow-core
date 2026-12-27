package semconv

import (
	"maps"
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

// Vocabulary is the documented format of the value of a key: it says how a reader turns the value into messages.
type Vocabulary int

// The vocabularies. A key that is in no table is raw: its value is shown as it was stored.
const (
	VocabularyRaw Vocabulary = iota
	// VocabularyMessages is a list of chat messages (GenAI parts, OpenAI chat, ModelMessage, Converse blocks), or an object
	// whose `messages` member is that list.
	VocabularyMessages
	// VocabularyPrompt is the prompt object of the Vercel AI SDK: `system`, `messages` and `prompt`.
	VocabularyPrompt
	// VocabularyDump is a raw request or response: read only when it is one of the OpenAI or Anthropic documents.
	VocabularyDump
	// VocabularyBareList is the raw value of a framework: read only when it is a bare list of OpenAI or Anthropic messages.
	VocabularyBareList
	// VocabularyText is plain text written by a fixed speaker.
	VocabularyText
)

// Source is how the value of a key is read.
type Source struct {
	Vocabulary Vocabulary
	// Speaker is who wrote a plain text.
	Speaker string
	// Transcript is true for a key that holds all the messages of a run, its replies too.
	Transcript bool
	// ByDefinition is true for a key whose value is never shown as stored when it starts as JSON.
	ByDefinition bool
}

var keySources = map[string]Source{
	"gen_ai.input.messages":    {Vocabulary: VocabularyMessages, ByDefinition: true},
	"gen_ai.output.messages":   {Vocabulary: VocabularyMessages, ByDefinition: true},
	"ai.prompt.messages":       {Vocabulary: VocabularyMessages},
	"lk.pii.chat_ctx":          {Vocabulary: VocabularyMessages},
	"pydantic_ai.all_messages": {Vocabulary: VocabularyMessages, Transcript: true},
	"ai.prompt":                {Vocabulary: VocabularyPrompt},
	"input.value":              {Vocabulary: VocabularyDump},
	"output.value":             {Vocabulary: VocabularyDump},
	"mlflow.spaninputs":        {Vocabulary: VocabularyBareList},
	"mlflow.spanoutputs":       {Vocabulary: VocabularyBareList},
	"lk.pii.user_input":        {Vocabulary: VocabularyText, Speaker: "user"},
	"lk.pii.response.text":     {Vocabulary: VocabularyText, Speaker: "assistant"},
	"ai.response.text":         {Vocabulary: VocabularyText, Speaker: "assistant"},
	"final_result":             {Vocabulary: VocabularyText, Speaker: "assistant"},
}

// SourceOf is how the value of a key of a span is read.
func SourceOf(key string) Source { return keySources[NormalizeKey(key)] }

// The keys among those that hold a list of messages, each with the member of the object value that holds the list; empty
// when the value itself is the list. The text store keeps each message of the list apart.
var messageListKeys = map[string]string{
	"gen_ai.input.messages": "", "gen_ai.output.messages": "", "ai.prompt.messages": "", "pydantic_ai.all_messages": "",
	"ai.prompt": "messages", "lk.pii.chat_ctx": "messages",
}

// MessageList reports whether the value of key holds a list of messages: member is the member of the object value that
// holds the list, or empty when the value is the list.
func MessageList(key string) (member string, ok bool) {
	member, ok = messageListKeys[NormalizeKey(key)]
	return member, ok
}

// MessageListKeys is the keys that hold a list of messages, in normalized form.
func MessageListKeys() []string { return slices.Sorted(maps.Keys(messageListKeys)) }

// WrappedListKeys is the keys among MessageListKeys whose value is an object that holds the list in a member.
func WrappedListKeys() []string {
	return slices.DeleteFunc(MessageListKeys(), func(k string) bool { return messageListKeys[k] == "" })
}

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
	MessageContent  = "content"
	MessageRole     = "role"
	MessagePartType = "type"
)

// ReasoningPartType is the type of a content part of an indexed message that holds reasoning, not a text of the message.
const ReasoningPartType = "reasoning"

// IndexedMessageKeyPattern is the POSIX regular expression of the keys of the indexed messages of a role: the
// OpenInference `llm.{input,output}_messages.{i}.message.{content,role}`, with the text and the type of its content
// parts (`message.contents.{j}.message_content.{text,type}`), and the legacy
// `gen_ai.{prompt,completion}.{i}.{content,role}`.
func IndexedMessageKeyPattern(role TextRole) string {
	if role == TextInput {
		return `^(llm\.input_messages\.[0-9]+\.message\.(content|role|contents\.[0-9]+\.message_content\.(text|type))|gen_ai\.prompt\.[0-9]+\.(content|role))$`
	}
	return `^(llm\.output_messages\.[0-9]+\.message\.(content|role|contents\.[0-9]+\.message_content\.(text|type))|gen_ai\.completion\.[0-9]+\.(content|role))$`
}

var indexedMessageRe = regexp.MustCompile(`^(?:llm\.(input|output)_messages\.([0-9]+)\.message\.(content|role|contents\.([0-9]+)\.message_content\.(text|type))|gen_ai\.(prompt|completion)\.([0-9]+)\.(content|role))$`)

// MessageKey is what the key of an indexed message says.
type MessageKey struct {
	// Role is the role of the text, not the speaker of the message.
	Role  TextRole
	Index int
	// Part is the place of a content part in its message, or -1 for a field of the message itself.
	Part int
	// Field is MessageContent (also the text of a part), MessageRole or MessagePartType.
	Field string
}

// ParseIndexedMessageKey splits the key of an indexed message.
func ParseIndexedMessageKey(key string) (MessageKey, bool) {
	m := indexedMessageRe.FindStringSubmatch(NormalizeKey(key))
	if m == nil {
		return MessageKey{}, false
	}
	kind, number, field := m[1], m[2], m[3]
	if kind == "" {
		kind, number, field = m[6], m[7], m[8]
	}
	out := MessageKey{Role: TextOutput, Part: -1, Field: field}
	if kind == "input" || kind == "prompt" {
		out.Role = TextInput
	}
	var err error
	if out.Index, err = strconv.Atoi(number); err != nil {
		return MessageKey{}, false
	}
	if part := m[4]; part != "" {
		if out.Part, err = strconv.Atoi(part); err != nil {
			return MessageKey{}, false
		}
		out.Field = MessagePartType
		if m[5] == "text" {
			out.Field = MessageContent
		}
	}
	return out, true
}

// The rows that only say that a message calls a tool: the arguments of an indexed call (OpenInference), the arguments
// and name of a legacy one (OpenLLMetry), and the calls of an event.
var (
	indexedCallRe = regexp.MustCompile(indexedCallPattern(`(input|output)`, `(prompt|completion)`))
	callEventKeys = map[TextRole][]string{
		TextInput: {"gen_ai.assistant.message.tool_calls"}, TextOutput: {"gen_ai.choice.tool_calls"},
	}
)

func indexedCallPattern(list, legacy string) string {
	return `^(?:llm\.` + list + `_messages\.([0-9]+)\.message\.(?:tool_calls\.[0-9]+\.tool_call\.function\.arguments|` +
		`function_call_arguments_json)|gen_ai\.` + legacy + `\.([0-9]+)\.tool_calls\.[0-9]+\.(?:arguments|name))$`
}

// IndexedCallKeyPattern is the POSIX regular expression of the keys that say an indexed message of a role calls a tool.
func IndexedCallKeyPattern(role TextRole) string {
	if role == TextInput {
		return indexedCallPattern("input", "prompt")
	}
	return indexedCallPattern("output", "completion")
}

// CallEventKeys is the stored keys of the events that say a message of a role calls a tool.
func CallEventKeys(role TextRole) []string { return callEventKeys[role] }

// ParseCallKey reads the key of an indexed tool call: the list it is in and the message that makes it.
func ParseCallKey(key string) (MessageKey, bool) {
	m := indexedCallRe.FindStringSubmatch(NormalizeKey(key))
	if m == nil {
		return MessageKey{}, false
	}
	list, number := m[1], m[2]
	if list == "" {
		list, number = m[3], m[4]
	}
	out := MessageKey{Role: TextOutput, Part: -1}
	if list == "input" || list == "prompt" {
		out.Role = TextInput
	}
	var err error
	out.Index, err = strconv.Atoi(number)
	return out, err == nil
}

// IsCallEventKey reports whether key is the stored key of the tool calls of an event of the role.
func IsCallEventKey(role TextRole, key string) bool {
	return slices.Contains(callEventKeys[role], NormalizeKey(key))
}

// IsPersonRole reports whether a message of this role is one of the person.
func IsPersonRole(role string) bool {
	return strings.EqualFold(role, "user") || strings.EqualFold(role, "human")
}

// IsModelRole reports whether a message of this role is one of the model.
func IsModelRole(role string) bool {
	return strings.EqualFold(role, "assistant") || strings.EqualFold(role, "model") || strings.EqualFold(role, "ai")
}

// IsToolRole reports whether a message of this role holds what a tool gave.
func IsToolRole(role string) bool {
	return strings.EqualFold(role, "tool") || strings.EqualFold(role, "function")
}

// EventSpeaker is who wrote the text a store holds under the key of a span event; empty when the event does not say.
func EventSpeaker(key string) string {
	i := slices.IndexFunc(eventTexts, func(e EventText) bool { return e.Key == NormalizeKey(key) })
	if i < 0 {
		return ""
	}
	return eventTexts[i].Speaker
}

// IsTextCopyKey reports whether an attribute that stays on the span is also stored as a text: the role of an
// indexed message, which a reader needs to label its content.
func IsTextCopyKey(key string) bool {
	k, ok := ParseIndexedMessageKey(key)
	return ok && k.Field == MessageRole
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
	// A reply that is sent to the model again: history of the input. The reply of the turn is a choice.
	{"gen_ai.assistant.message", "content", "gen_ai.assistant.message.content", TextInput, "assistant"},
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
	if _, ok := ParseIndexedMessageKey(key); ok {
		return true
	}
	return IsTextKey(key)
}
