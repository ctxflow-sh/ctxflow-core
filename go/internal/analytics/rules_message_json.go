package analytics

import (
	"bytes"
	"encoding/json"
	"slices"
	"strings"
)

// The JSON of a stored text, whole or cut at the end by the size cap of a text. Pure.

// cutKey marks, in a decoded object, that the value was cut before the object ended.
const cutKey = "\x00cut"

// looksJSON is whether a text starts as a JSON object or list.
func looksJSON(text string) bool {
	trimmed := strings.TrimSpace(text)
	return strings.HasPrefix(trimmed, "{") || strings.HasPrefix(trimmed, "[")
}

// storedJSON is the JSON of a value kept as it was stored, with only its insignificant whitespace removed: its numbers keep
// their digits and its members their order. The decoder keeps it for the members that hold tool arguments.
type storedJSON string

// storedKeys are the members whose value is kept as storedJSON: the value of `arguments` is a storedJSON, not the string,
// map or number that the decoder gives for the other members.
var storedKeys = []string{"arguments"}

// jsonReader decodes a text token by token, so that it can read a value as far as the text goes.
type jsonReader struct {
	text    string
	decoder *json.Decoder
}

// decodeJSON is the value a text holds. With cut, a text that ends early gives what it holds complete: every member and
// item read to its end, and the containers that were still open, their objects marked with cutKey. ok is false when the
// text is no JSON.
func decodeJSON(text string, cut bool) (v any, ok bool) {
	if !looksJSON(text) {
		return nil, false
	}
	trimmed := strings.TrimSpace(text)
	if !cut && !json.Valid([]byte(trimmed)) {
		return nil, false
	}
	r := jsonReader{text: trimmed, decoder: json.NewDecoder(strings.NewReader(trimmed))}
	v, _ = r.value()
	return v, v != nil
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
	for r.decoder.More() {
		key, err := r.decoder.Token()
		name, isName := key.(string)
		if err != nil || !isName {
			break
		}
		start := int(r.decoder.InputOffset())
		v, complete := r.value()
		if complete && slices.Contains(storedKeys, name) {
			v = r.stored(start, v)
		}
		if v != nil || complete {
			out[name] = v
		}
		if !complete {
			break
		}
	}
	if _, err := r.decoder.Token(); err != nil {
		out[cutKey] = true
		return out, false
	}
	return out, true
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
