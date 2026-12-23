package analytics

import (
	"encoding/json"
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

// decodeJSON is the value a text holds. With cut, a text that ends early gives what it holds complete: every member and
// item read to its end, and the containers that were still open, their objects marked with cutKey. ok is false when the
// text is no JSON.
func decodeJSON(text string, cut bool) (v any, ok bool) {
	if !looksJSON(text) {
		return nil, false
	}
	trimmed := strings.TrimSpace(text)
	if err := json.Unmarshal([]byte(trimmed), &v); err == nil {
		return v, true
	}
	if !cut {
		return nil, false
	}
	decoder := json.NewDecoder(strings.NewReader(trimmed))
	v, _ = decodePrefix(decoder)
	return v, v != nil
}

// decodePrefix is the next value of the decoder; complete is false when the text ends inside it.
func decodePrefix(decoder *json.Decoder) (v any, complete bool) {
	token, err := decoder.Token()
	if err != nil {
		return nil, false
	}
	switch token {
	case json.Delim('{'):
		return decodeObject(decoder)
	case json.Delim('['):
		return decodeArray(decoder)
	}
	return token, true
}

func decodeObject(decoder *json.Decoder) (map[string]any, bool) {
	out := map[string]any{}
	for decoder.More() {
		key, err := decoder.Token()
		name, isName := key.(string)
		if err != nil || !isName {
			break
		}
		v, complete := decodePrefix(decoder)
		if v != nil || complete {
			out[name] = v
		}
		if !complete {
			break
		}
	}
	if _, err := decoder.Token(); err != nil {
		out[cutKey] = true
		return out, false
	}
	return out, true
}

func decodeArray(decoder *json.Decoder) ([]any, bool) {
	out := []any{}
	for decoder.More() {
		v, complete := decodePrefix(decoder)
		if v != nil || complete {
			out = append(out, v)
		}
		if !complete {
			return out, false
		}
	}
	_, err := decoder.Token()
	return out, err == nil
}
