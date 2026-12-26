package analytics

import (
	"bytes"
	"encoding/json"
	"strings"
)

// The JSON of a stored text, whole or cut at the end (data stored by earlier versions only). Pure.

// cutKey marks, in a decoded object, that the value was cut before the object ended. It holds the name of the member
// the cut left with no value, or "".
const cutKey = "\x00cut"

// headKey holds, in such an object, what is left of the string of the member named by cutKey.
const headKey = "\x00head"

// looksJSON is whether a text starts as a JSON object or list.
func looksJSON(text string) bool {
	trimmed := strings.TrimSpace(text)
	return strings.HasPrefix(trimmed, "{") || strings.HasPrefix(trimmed, "[")
}

// storedJSON is the JSON of a value kept as it was stored, with only its insignificant whitespace removed: its numbers keep
// their digits and its members their order. The decoder gives it for the `arguments` member of a tool call, unless that is
// a text or a null.
type storedJSON string

// jsonReader decodes a text token by token, so that it can read a value as far as the text goes.
type jsonReader struct {
	text    string
	decoder *json.Decoder
}

// decodeJSON is the value a text holds. With cut, a text that ends early gives what it holds complete: every member and
// item read to its end, and the containers that were still open, their objects marked with cutKey; complete is false
// then. ok is false when the text is no JSON.
func decodeJSON(text string, cut bool) (v any, complete, ok bool) {
	if !looksJSON(text) {
		return nil, false, false
	}
	trimmed := strings.TrimSpace(text)
	if !cut && !json.Valid([]byte(trimmed)) {
		return nil, false, false
	}
	r := jsonReader{text: trimmed, decoder: json.NewDecoder(strings.NewReader(trimmed))}
	v, complete = r.value()
	return v, complete, v != nil
}

// value is the next value of the decoder; complete is false when the text ends inside it.
func (r *jsonReader) value() (v any, complete bool) {
	token, err := r.decoder.Token()
	if err != nil {
		return nil, false
	}
	switch token {
	case json.Delim('{'):
		return r.object()
	case json.Delim('['):
		return r.array()
	}
	return token, true
}

func (r *jsonReader) object() (map[string]any, bool) {
	out := map[string]any{}
	lost := ""
	for r.decoder.More() {
		key, err := r.decoder.Token()
		name, isName := key.(string)
		if err != nil || !isName {
			break
		}
		start := int(r.decoder.InputOffset())
		v, complete := r.value()
		if complete && name == "arguments" {
			v = r.stored(start, v)
		}
		if v != nil || complete {
			out[name] = v
		} else {
			lost = name
			r.keepHead(out, start)
		}
		if !complete {
			break
		}
	}
	if _, err := r.decoder.Token(); err != nil {
		out[cutKey] = lost
		return out, false
	}
	return out, true
}

// keepHead keeps in an object what is left of the string that begins after offset start, when the text ends inside it.
func (r *jsonReader) keepHead(out map[string]any, start int) {
	if head := cutHead(r.text[start:]); head != "" {
		out[headKey] = head
	}
}

// cutHead is what is left of a string a text ends inside, "" when what is left of the text is no such string.
func cutHead(rest string) string {
	body, isString := strings.CutPrefix(strings.TrimLeft(rest, " \t\r\n:"), `"`)
	// The cut can fall inside an escape, of which `\uXXXX` is the longest.
	for drop := 0; isString && drop < len(`\uXXXX`) && drop <= len(body); drop++ {
		var head string
		if json.Unmarshal([]byte(`"`+body[:len(body)-drop]+`"`), &head) == nil {
			return head
		}
	}
	return ""
}

// stored is the value that begins after offset start as storedJSON; a null, a text and a value that cannot be compacted
// stay as they are.
func (r *jsonReader) stored(start int, v any) any {
	if _, isText := v.(string); isText || v == nil {
		return v
	}
	raw := strings.TrimLeft(r.text[start:int(r.decoder.InputOffset())], " \t\r\n:")
	var buf bytes.Buffer
	if json.Compact(&buf, []byte(raw)) != nil {
		return v
	}
	return storedJSON(buf.String())
}

func (r *jsonReader) array() ([]any, bool) {
	out := []any{}
	for r.decoder.More() {
		v, complete := r.value()
		if v != nil || complete {
			out = append(out, v)
		}
		if !complete {
			return out, false
		}
	}
	_, err := r.decoder.Token()
	return out, err == nil
}
