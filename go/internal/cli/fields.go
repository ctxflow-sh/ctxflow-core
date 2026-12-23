package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
)

// place is where the value of a flag goes in the request.
type place string

const (
	inPath  place = "path"
	inQuery place = "query"
	inBody  place = "body"
)

// kind is the type of the value of a flag, as the help names it.
type kind string

const (
	kindString kind = "string"
	kindInt    kind = "int"
	kindNumber kind = "number"
	kindBool   kind = "bool"
	kindArray  kind = "array"
	kindObject kind = "object"
	// kindAny is a value of no single type: a body takes any JSON, a parameter any text.
	kindAny kind = "json"
)

var kinds = map[string]kind{
	"string": kindString, "integer": kindInt, "number": kindNumber, "boolean": kindBool,
	"array": kindArray, "object": kindObject,
}

// field is one input of an operation: a path or query parameter, or a top-level field of the body.
type field struct {
	name, flag string
	in         place
	kind       kind
	// item is the type of the items of an array parameter.
	item     kind
	nullable bool
	enum     []string
	required bool
	explode  bool
	help     string
}

// newField describes the input name from its schema, references inlined.
func newField(name string, in place, schema any, help string) field {
	f := field{name: name, flag: kebab(name), in: in, help: help}
	s := f.unwrap(schema)
	f.kind, f.enum = f.typeOf(s), f.enumOf(s)
	if f.kind == kindArray && in != inBody {
		items := f.unwrap(s["items"])
		f.item, f.enum = f.typeOf(items), f.enumOf(items)
	}
	if f.help == "" {
		f.help, _ = s["description"].(string)
	}
	return f
}

// unwrap returns the schema as an object; of a union with null it returns the other branch and marks the field nullable.
func (f *field) unwrap(schema any) map[string]any {
	s, _ := schema.(map[string]any)
	for _, key := range []string{"anyOf", "oneOf"} {
		branches, _ := s[key].([]any)
		var others []map[string]any
		for _, b := range branches {
			if m, ok := b.(map[string]any); ok && m["type"] != "null" {
				others = append(others, m)
			}
		}
		if len(others) == 1 && len(branches) == 2 {
			f.nullable = true
			return others[0]
		}
	}
	return s
}

// typeOf is the kind of a schema; a type list with null marks the field nullable.
func (f *field) typeOf(s map[string]any) kind {
	var names []any
	switch t := s["type"].(type) {
	case string:
		names = []any{t}
	case []any:
		names = t
	}
	var found []kind
	for _, n := range names {
		if n == "null" {
			f.nullable = true
		} else if name, ok := n.(string); ok {
			found = append(found, kinds[name])
		}
	}
	if len(found) != 1 || found[0] == "" {
		return kindAny
	}
	return found[0]
}

// enumOf is the allowed values of a schema as texts, nil when any value goes.
func (f *field) enumOf(s map[string]any) []string {
	values, _ := s["enum"].([]any)
	if c, ok := s["const"]; ok {
		values = []any{c}
	}
	var out []string
	for _, v := range values {
		if v == nil {
			f.nullable = true
			continue
		}
		out = append(out, fmt.Sprint(v))
	}
	return out
}

// usage is the help of the flag.
func (f field) usage() string {
	var parts []string
	if f.required {
		parts = append(parts, "(required)")
	}
	// A backquoted word would be taken as the name of the value in the help.
	if help := strings.ReplaceAll(f.help, "`", ""); help != "" {
		parts = append(parts, help)
	}
	if len(f.enum) > 0 {
		parts = append(parts, "One of: "+strings.Join(f.enum, ", ")+".")
	}
	switch {
	case f.in == inBody && (f.kind == kindArray || f.kind == kindObject || f.kind == kindAny):
		parts = append(parts, "Takes JSON.")
	case f.kind == kindArray:
		parts = append(parts, "Repeat the flag for more values.")
	}
	if f.in == inBody && f.nullable && f.kind != kindString {
		parts = append(parts, "null clears it.")
	}
	return strings.Join(parts, " ")
}

// text checks a value of the type k given as text and returns it in its canonical form. An empty value is sent as it is.
func (f field) text(k kind, value string) (string, error) {
	if value == "" {
		return "", nil
	}
	canonical, err := parseScalar(k, value)
	if err != nil {
		return "", err
	}
	if len(f.enum) > 0 && !slices.Contains(f.enum, canonical) {
		return "", fmt.Errorf("must be one of: %s", strings.Join(f.enum, ", "))
	}
	return canonical, nil
}

// raw checks the value of a body field and returns it as JSON.
func (f field) raw(value string) (json.RawMessage, error) {
	switch {
	case f.kind == kindString:
		if value != "" {
			if _, err := f.text(f.kind, value); err != nil {
				return nil, err
			}
		}
		return json.Marshal(value)
	case value == "":
		return nil, fmt.Errorf("an empty value is not a %s", f.kind)
	case value == "null" && f.nullable:
		return json.RawMessage(value), nil
	case f.kind == kindInt || f.kind == kindNumber || f.kind == kindBool:
		canonical, err := f.text(f.kind, value)
		return json.RawMessage(canonical), err
	}
	return parseJSON(f.kind, value)
}

func parseScalar(k kind, value string) (string, error) {
	switch k {
	case kindInt:
		n, err := strconv.ParseInt(value, 10, 64)
		if err != nil {
			return "", errors.New("must be a whole number")
		}
		return strconv.FormatInt(n, 10), nil
	case kindNumber:
		n, err := strconv.ParseFloat(value, 64)
		out, jsonErr := json.Marshal(n) // fails on NaN and the infinities
		if err != nil || jsonErr != nil {
			return "", errors.New("must be a number")
		}
		return string(out), nil
	case kindBool:
		b, err := strconv.ParseBool(value)
		if err != nil {
			return "", errors.New("must be true or false")
		}
		return strconv.FormatBool(b), nil
	default:
		return value, nil
	}
}

// parseJSON checks that value is JSON of the kind k.
func parseJSON(k kind, value string) (json.RawMessage, error) {
	trimmed := strings.TrimSpace(value)
	open := map[kind]string{kindArray: "[", kindObject: "{"}[k]
	if !json.Valid([]byte(trimmed)) || !strings.HasPrefix(trimmed, open) {
		if k == kindAny {
			return nil, errors.New("must be JSON")
		}
		return nil, fmt.Errorf("must be a JSON %s", k)
	}
	return json.RawMessage(trimmed), nil
}

// input is the value of one flag (a pflag.Value): it checks what it is given and keeps what the request will carry.
type input struct {
	field field
	given bool
	texts []string        // path and query values
	raw   json.RawMessage // body value
}

// String is empty so that the help shows no default.
func (in *input) String() string { return "" }

// Type names the value in the help.
func (in *input) Type() string { return string(in.field.kind) }

// Set checks and keeps a value of the flag.
func (in *input) Set(value string) error {
	f := in.field
	in.given = true
	if f.in == inBody {
		raw, err := f.raw(value)
		in.raw = raw
		return err
	}
	k := f.kind
	if k == kindArray {
		k = f.item
	}
	text, err := f.text(k, value)
	if f.kind != kindArray {
		in.texts = nil
	}
	in.texts = append(in.texts, text)
	return err
}
