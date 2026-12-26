package ingest

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"strings"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/semconv"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/spantext"
)

// How a stored text is split in parts, so that each message and each long text is stored once: a list of messages gives
// one part per message, any other text over maxInlineTextBytes is one part, and the rest stays inline. The bytes around
// the parts are kept with them: put back in order, the parts give the value as received. Pure.

// maxInlineTextBytes is the longest text, in UTF-8 bytes, that stays on its row.
const maxInlineTextBytes = 1024

// splitDraft splits the value of a text in parts; a text that stays inline is left as it is.
func splitDraft(t *spantext.Text) {
	if t.Value == nil {
		return
	}
	parts := messageParts(t.Key, *t.Value)
	if parts == nil {
		if len(*t.Value) <= maxInlineTextBytes {
			return
		}
		parts = []spantext.Part{newPart("", *t.Value)}
		parts[0].Tail = new(string)
	}
	t.Value, t.Parts = nil, parts
}

// newPart is the part of element, after lead.
func newPart(lead, element string) spantext.Part {
	hash := sha256.Sum256(canonicalText(element))
	return spantext.Part{Lead: lead, Value: element, Hash: hash[:]}
}

// canonicalText is the form of a text its hash is made of: a JSON value with the keys of every object sorted, no blanks,
// numbers as written and no HTML escaping; any other text is its own bytes.
func canonicalText(text string) []byte {
	if !json.Valid([]byte(text)) {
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
// is not such a list with at least one message.
func messageParts(key, text string) []spantext.Part {
	member, ok := semconv.MessageList(key)
	if !ok || !json.Valid([]byte(text)) {
		return nil
	}
	decoder := json.NewDecoder(strings.NewReader(text))
	if member != "" && !seekMember(decoder, member) {
		return nil
	}
	if opening, err := decoder.Token(); err != nil || opening != json.Delim('[') {
		return nil
	}
	var parts []spantext.Part
	end := 0
	for decoder.More() {
		var element json.RawMessage
		if err := decoder.Decode(&element); err != nil {
			return nil
		}
		after := int(decoder.InputOffset())
		start := after - len(element)
		parts = append(parts, newPart(text[end:start], text[start:after]))
		end = after
	}
	if len(parts) > 0 {
		tail := text[end:]
		parts[len(parts)-1].Tail = &tail
	}
	return parts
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
