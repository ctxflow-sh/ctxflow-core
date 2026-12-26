package ingest

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"strconv"
	"strings"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/semconv"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/spantext"
)

// How a stored text is split in parts, so that each message and each long text is stored once: a list of messages (every
// element a JSON object) gives one part per message, any other text over maxInlineTextBytes is one part, and the rest
// stays inline. The bytes around
// the parts are kept with them: put back in order, the parts give the value as received. Pure.

// maxInlineTextBytes is the longest text, in UTF-8 bytes, that stays on its row.
const maxInlineTextBytes = 1024

// maxPartRowsPerRequest is the most part rows a request is split in: once a list of messages does not fit in what is
// left, the remaining values of the request are not split in messages.
const maxPartRowsPerRequest = 10_000

// splitDraft splits the value of a text in parts; a text that stays inline is left as it is. *left is the part rows the
// request has left: it is spent by every part, and a list longer than it takes all of it and is not split.
func splitDraft(t *spantext.Text, left *int) {
	if t.Value == nil {
		return
	}
	parts, over := messageParts(t.Key, *t.Value, *left)
	if over {
		*left = 0
	}
	if parts == nil {
		if len(*t.Value) <= maxInlineTextBytes {
			return
		}
		parts = []spantext.Part{newPart("", *t.Value)}
		parts[0].Tail = new(string)
	}
	*left = max(0, *left-len(parts))
	t.Value, t.Parts = nil, parts
}

// newPart is the part of element, after lead.
func newPart(lead, element string) spantext.Part {
	hash := sha256.Sum256(canonicalText(element))
	return spantext.Part{Lead: lead, Value: element, Hash: hash[:]}
}

// canonicalText is the form of a text its hash is made of: a JSON value with the keys of every object sorted, no blanks,
// numbers as written and no HTML escaping; any other text, and a JSON value the form cannot keep apart from another
// one, is its own bytes.
func canonicalText(text string) []byte {
	if !json.Valid([]byte(text)) || hasLoneSurrogate(text) || hasDuplicateKey(json.NewDecoder(strings.NewReader(text))) {
		return []byte(text)
	}
	decoder := json.NewDecoder(strings.NewReader(text))
	decoder.UseNumber()
	var value any
	if err := decoder.Decode(&value); err != nil {
		return []byte(text)
	}
	var out bytes.Buffer
	encoder := json.NewEncoder(&out)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(value); err != nil {
		return []byte(text)
	}
	return bytes.TrimSuffix(out.Bytes(), []byte("\n"))
}

// messageParts is one part per message of the list the value of key holds; nil when key holds no messages, or the value
// is not such a list with at least one element and every element an object. over is true when it is such a list, or
// starts like one, with more than limit messages: nil then too.
func messageParts(key, text string, limit int) (parts []spantext.Part, over bool) {
	decoder, ok := messageList(key, text)
	if !ok {
		return nil, false
	}
	// The elements are bounded before any is hashed.
	var elements []json.RawMessage
	var ends []int
	for decoder.More() {
		var element json.RawMessage
		if err := decoder.Decode(&element); err != nil || element[0] != '{' {
			return nil, false
		}
		if len(elements) == limit {
			return nil, true
		}
		elements = append(elements, element)
		ends = append(ends, int(decoder.InputOffset()))
	}
	end := 0
	for i, element := range elements {
		start := ends[i] - len(element)
		parts = append(parts, newPart(text[end:start], text[start:ends[i]]))
		end = ends[i]
	}
	if len(parts) > 0 {
		tail := text[end:]
		parts[len(parts)-1].Tail = &tail
	}
	return parts, false
}

// messageList is a decoder of text placed inside the list of messages of the value of key; false when it has none.
func messageList(key, text string) (*json.Decoder, bool) {
	member, ok := semconv.MessageList(key)
	if !ok || !json.Valid([]byte(text)) {
		return nil, false
	}
	decoder := json.NewDecoder(strings.NewReader(text))
	if member != "" && !seekMember(decoder, member) {
		return nil, false
	}
	opening, err := decoder.Token()
	return decoder, err == nil && opening == json.Delim('[')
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
