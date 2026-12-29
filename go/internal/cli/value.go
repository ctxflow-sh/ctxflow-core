package cli

import (
	"bytes"
	"encoding/json"
	"errors"
	"slices"
)

// A decoded answer is made of object, []any, string, json.Number, bool and nil. A Go map is not used for objects: it
// would lose the order in which the API sends the fields.
type object []member

type member struct {
	key   string
	value any
}

// get returns the value of the field key, nil when there is none.
func (o object) get(key string) any {
	for _, m := range o {
		if m.key == key {
			return m.value
		}
	}
	return nil
}

// has is true when o has the field key, null included.
func (o object) has(key string) bool {
	return slices.ContainsFunc(o, func(m member) bool { return m.key == key })
}

// set replaces the value of the field key, which must exist.
func (o object) set(key string, value any) {
	for i := range o {
		if o[i].key == key {
			o[i].value = value
		}
	}
}

// decodeAnswer reads one JSON value, keeping the order of the fields and the numbers as they are written.
func decodeAnswer(data []byte) (any, error) {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	return decodeValue(dec)
}

func decodeValue(dec *json.Decoder) (any, error) {
	token, err := dec.Token()
	if err != nil {
		return nil, err
	}
	switch token {
	case json.Delim('{'):
		return decodeObject(dec)
	case json.Delim('['):
		return decodeArray(dec)
	}
	return token, nil
}

func decodeObject(dec *json.Decoder) (object, error) {
	out := object{}
	for dec.More() {
		token, err := dec.Token()
		if err != nil {
			return nil, err
		}
		key, ok := token.(string)
		if !ok {
			return nil, errors.New("a field has no name")
		}
		value, err := decodeValue(dec)
		if err != nil {
			return nil, err
		}
		out = append(out, member{key, value})
	}
	_, err := dec.Token()
	return out, err
}

func decodeArray(dec *json.Decoder) ([]any, error) {
	out := []any{}
	for dec.More() {
		value, err := decodeValue(dec)
		if err != nil {
			return nil, err
		}
		out = append(out, value)
	}
	_, err := dec.Token()
	return out, err
}

// encodeAnswer writes a decoded value as compact JSON.
func encodeAnswer(value any) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := encodeValue(&buf, enc, value); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func encodeValue(buf *bytes.Buffer, enc *json.Encoder, value any) error {
	switch v := value.(type) {
	case object:
		return encodeItems(buf, '{', '}', len(v), func(i int) error {
			if err := encodeValue(buf, enc, v[i].key); err != nil {
				return err
			}
			buf.WriteByte(':')
			return encodeValue(buf, enc, v[i].value)
		})
	case []any:
		return encodeItems(buf, '[', ']', len(v), func(i int) error { return encodeValue(buf, enc, v[i]) })
	}
	if err := enc.Encode(value); err != nil {
		return err
	}
	buf.Truncate(buf.Len() - 1) // the newline that Encode adds
	return nil
}

// encodeItems writes the n items of an object or a list between its delimiters.
func encodeItems(buf *bytes.Buffer, open, closing byte, n int, item func(int) error) error {
	buf.WriteByte(open)
	for i := range n {
		if i > 0 {
			buf.WriteByte(',')
		}
		if err := item(i); err != nil {
			return err
		}
	}
	buf.WriteByte(closing)
	return nil
}
