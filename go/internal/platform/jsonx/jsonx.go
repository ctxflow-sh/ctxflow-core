// Package jsonx decodes and encodes JSON in bulk, for rows that a query returns or sends as JSON.
package jsonx

import (
	"bytes"
	"encoding/json"
	"fmt"
)

// DecodeAll decodes each JSON document of bodies into a T. what names the rows in the error.
func DecodeAll[T any](bodies [][]byte, what string) ([]T, error) {
	out := make([]T, 0, len(bodies))
	for _, b := range bodies {
		var v T
		if err := json.Unmarshal(b, &v); err != nil {
			return nil, fmt.Errorf("%s: decode row: %w", what, err)
		}
		out = append(out, v)
	}
	return out, nil
}

// DecodeStrings decodes each JSON text of rows into a T. what names the rows in the error.
func DecodeStrings[T any](rows []string, what string) ([]T, error) {
	out := make([]T, len(rows))
	for i, r := range rows {
		if err := json.Unmarshal([]byte(r), &out[i]); err != nil {
			return nil, fmt.Errorf("%s: %w", what, err)
		}
	}
	return out, nil
}

// EncodeChunks encodes rows as JSON arrays of at most size elements and passes each array to send, in order. what
// prefixes the error of an encoding that fails.
func EncodeChunks[T any](rows []T, size int, what string, send func(array []byte) error) error {
	for start := 0; start < len(rows); start += size {
		text, err := json.Marshal(rows[start:min(start+size, len(rows))])
		if err != nil {
			return fmt.Errorf("%s: %w", what, err)
		}
		if err := send(text); err != nil {
			return err
		}
	}
	return nil
}

// StringList reads a decoded JSON array of strings; false for any other value.
func StringList(v any) ([]string, bool) {
	items, ok := v.([]any)
	if !ok {
		return nil, false
	}
	out := make([]string, len(items))
	for i, item := range items {
		s, ok := item.(string)
		if !ok {
			return nil, false
		}
		out[i] = s
	}
	return out, true
}

// Marshal is v as compact JSON with no HTML escaping and no trailing newline.
func Marshal(v any) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return bytes.TrimSuffix(buf.Bytes(), []byte("\n")), nil
}
