package ingest

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"slices"
	"strconv"
	"strings"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/semconv"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/spantext"
)

// How a stored text is split, so that each message and each long text is stored once: a list of messages (every element
// a JSON object) gives one content per message, plus, when an object wraps the list, one for the bytes before the first
// message and one for those after the last; any other text over maxInlineTextBytes is one content, and the rest stays
// inline (see spantext.LayoutOf for how the value is put back together). Pure.

// maxInlineTextBytes is the longest text, in UTF-8 bytes, that stays on its row.
const maxInlineTextBytes = 1024

// maxHashesPerRequest is the most content hashes a request is split in: once a list of messages does not fit in what is
// left, the remaining values of the request are not split in messages.
const maxHashesPerRequest = 10_000

// splitDraft splits the value of a text in contents; a text that stays inline is left as it is. *left is the hashes the
// request has left: every content spends one, and a list longer than it takes all of it and is not split.
func splitDraft(t *spantext.Text, left *int) {
	if t.Value == nil {
		return
	}
	value := *t.Value
	contents, over := messageContents(t.Key, value, *left)
	if over {
		*left = 0
	}
	if contents == nil {
		// A text that one content would give back as a list of one message stays inline.
		asList := spantext.LayoutOf(t.Key, 1, strings.HasPrefix(value, "{"), 0).Elements > 0
		if len(value) <= maxInlineTextBytes || asList {
			return
		}
		contents = []spantext.Content{newContent(value, canonicalText(value, false))}
	}
	*left = max(0, *left-len(contents))
	t.Value, t.Contents = nil, contents
}

// newContent is the content of value, told apart by the hash of hashed.
func newContent(value string, hashed []byte) spantext.Content {
	hash := sha256.Sum256(hashed)
	return spantext.Content{Hash: hash[:], Value: value, Bytes: len(value)}
}

// endOfReply are the fields of a message that say why the model stopped. The copy of the message in a later history
// does not carry them, so the hash of a message leaves them out.
var endOfReply = []string{"finish_reason", "stop_reason"}

// canonicalText is the form of a text its hash is made of: a JSON value with the keys of every object sorted, no blanks,
// numbers as written and no HTML escaping, and without endOfReply for a message; any other text, and a JSON value the
// form cannot keep apart from another one, is its own bytes.
func canonicalText(text string, message bool) []byte {
	if !json.Valid([]byte(text)) || hasLoneSurrogate(text) || hasDuplicateKey(json.NewDecoder(strings.NewReader(text))) {
		return []byte(text)
	}
	decoder := json.NewDecoder(strings.NewReader(text))
	decoder.UseNumber()
	var value any
	if err := decoder.Decode(&value); err != nil {
		return []byte(text)
	}
	if object, ok := value.(map[string]any); ok && message {
		for _, field := range endOfReply {
			delete(object, field)
		}
	}
	var out bytes.Buffer
	encoder := json.NewEncoder(&out)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(value); err != nil {
		return []byte(text)
	}
	return bytes.TrimSuffix(out.Bytes(), []byte("\n"))
}

// messageContents are the contents of the list of messages the value of key holds: one per message and, when an object
// wraps the list, one before and one after them. It is nil when key holds no messages, or the value is not such a list
// with at least one element and every element an object. over is true when it is such a list, or starts like one, with
// more messages than limit hashes hold: nil then too.
func messageContents(key, text string, limit int) (contents []spantext.Content, over bool) {
	decoder, member, ok := messageList(key, text)
	if !ok {
		return nil, false
	}
	around := 0
	if member != "" {
		around = 2
	}
	// The elements are bounded before any is hashed.
	var elements []json.RawMessage
	var ends []int
	for decoder.More() {
		var element json.RawMessage
		if err := decoder.Decode(&element); err != nil || element[0] != '{' {
			return nil, false
		}
		if len(elements) >= limit-around {
			return nil, true
		}
		elements = append(elements, element)
		ends = append(ends, int(decoder.InputOffset()))
	}
	if len(elements) == 0 {
		return nil, false
	}
	for i, element := range elements {
		value := text[ends[i]-len(element) : ends[i]]
		contents = append(contents, newContent(value, canonicalText(value, true)))
	}
	if member != "" {
		before, after := text[:ends[0]-len(elements[0])], text[ends[len(ends)-1]:]
		contents = slices.Concat(
			[]spantext.Content{newContent(before, []byte(before))}, contents, []spantext.Content{newContent(after, []byte(after))})
	}
	return contents, false
}

// messageList is a decoder of text placed inside the list of messages of the value of key, and the member of the object
// that holds the list (empty when the value is the list); false when it has none.
func messageList(key, text string) (decoder *json.Decoder, member string, ok bool) {
	member, ok = semconv.MessageList(key)
	if !ok || !json.Valid([]byte(text)) {
		return nil, "", false
	}
	decoder = json.NewDecoder(strings.NewReader(text))
	if member != "" && !seekMember(decoder, member) {
		return nil, "", false
	}
	opening, err := decoder.Token()
	return decoder, member, err == nil && opening == json.Delim('[')
}

// seekMember reads an object up to the value of its member; false when the value is no object or has no such member.
func seekMember(decoder *json.Decoder, member string) bool {
	if opening, err := decoder.Token(); err != nil || opening != json.Delim('{') {
		return false
	}
	for decoder.More() {
		name, err := decoder.Token()
		if err != nil {
			return false
		}
		if name == member {
			return true
		}
		var skipped json.RawMessage
		if err := decoder.Decode(&skipped); err != nil {
			return false
		}
	}
	return false
}

// hasLoneSurrogate is whether a valid JSON text escapes a UTF-16 surrogate that is not half of a pair: decoding it
// gives U+FFFD, whichever surrogate it was.
func hasLoneSurrogate(text string) bool {
	for i := 0; i < len(text); i++ {
		if text[i] != '\\' {
			continue
		}
		unit := escapedUnit(text[i:])
		switch {
		case !utf16.IsSurrogate(unit):
			// Past the escaped character, which may be a backslash.
			i++
		case utf16.DecodeRune(unit, escapedUnit(text[i+6:])) == utf8.RuneError:
			return true
		default:
			i += 11
		}
	}
	return false
}

// escapedUnit is the UTF-16 unit of the \u escape at the start of text, or 0 when there is none.
func escapedUnit(text string) rune {
	if len(text) < 6 || text[0] != '\\' || text[1] != 'u' {
		return 0
	}
	unit, err := strconv.ParseUint(text[2:6], 16, 16)
	if err != nil {
		return 0
	}
	return rune(unit)
}

// hasDuplicateKey reads the next value of a valid JSON text: whether an object in it names a key twice.
func hasDuplicateKey(decoder *json.Decoder) bool {
	// A number stays as written: one too large for a float would end the walk.
	decoder.UseNumber()
	opening, err := decoder.Token()
	if err != nil || (opening != json.Delim('{') && opening != json.Delim('[')) {
		return false
	}
	seen := map[any]bool{}
	for decoder.More() {
		if opening == json.Delim('{') {
			// The text is valid: there is a name.
			name, _ := decoder.Token()
			if seen[name] {
				return true
			}
			seen[name] = true
		}
		if hasDuplicateKey(decoder) {
			return true
		}
	}
	// The closing delimiter: the text is valid, so there is one.
	_, _ = decoder.Token()
	return false
}
