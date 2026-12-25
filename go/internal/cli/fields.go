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
	enum     []any
	required bool
	explode  bool
	// writeOnly is a secret: the API takes it and never gives it back.
	writeOnly bool
	// dateTime is a string that holds a moment; def, min and max are the default and the bounds of the schema, nil
	// when it has none.
	dateTime      bool
	def, min, max any
	help          string
}

// newField describes the input name from its schema, references inlined.
func newField(name string, in place, schema any, help string) field {
	f := field{name: name, flag: kebab(name), in: in, help: help}
	s := f.unwrap(schema)
	// The description beside a union with null is the one of the input: it comes before the one of the other branch.
	if own, ok := schema.(map[string]any); ok && f.help == "" {
		f.help, _ = own["description"].(string)
	}
	f.kind, f.enum = f.typeOf(s), f.enumOf(s)
	f.writeOnly = s["writeOnly"] == true
	if f.kind == kindArray && in != inBody {
		items := f.unwrap(s["items"])
		f.item, f.enum = f.typeOf(items), f.enumOf(items)
	}
	f.dateTime = s["format"] == "date-time"
	f.def = s["default"]
	if f.kind == kindInt || f.kind == kindNumber {
		f.min, f.max = s["minimum"], s["maximum"]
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

// enumOf is the allowed values of a schema, nil when any value goes.
func (f *field) enumOf(s map[string]any) []any {
	values, _ := s["enum"].([]any)
	if c, ok := s["const"]; ok {
		values = []any{c}
	}
	var out []any
	for _, v := range values {
		if v == nil {
			f.nullable = true
			continue
		}
		out = append(out, v)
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
		parts = append(parts, "One of: "+f.choices()+".")
	}
	parts = append(parts, f.limits()...)
	if f.writeOnly {
		parts = append(parts, "Takes only "+fromStdin+": the value is read from the standard input.")
	}
	switch {
	case f.in == inBody && !f.untypedEnum() && (f.kind == kindArray || f.kind == kindObject || f.kind == kindAny):
		parts = append(parts, "Takes JSON.")
	case f.kind == kindArray:
		parts = append(parts, "Repeat the flag for more values.")
	}
	return strings.Join(parts, " ")
}

// limits says what the schema asks of a value beyond its type and its allowed values.
func (f field) limits() []string {
	var parts []string
	for _, l := range []struct {
		name  string
		value any
	}{{"Default", f.def}, {"Minimum", f.min}, {"Maximum", f.max}} {
		if l.value != nil {
			parts = append(parts, fmt.Sprintf("%s: %v.", l.name, l.value))
		}
	}
	if f.dateTime {
		parts = append(parts, "RFC 3339, such as 2026-12-24T00:00:00Z.")
	}
	return parts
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
	if len(f.enum) > 0 && f.allowed(k, canonical) < 0 {
		return "", f.notAllowed()
	}
	return canonical, nil
}

// allowed is the position of value among the allowed values, -1 when it is none. Numbers are compared as numbers.
func (f field) allowed(k kind, value string) int {
	return slices.IndexFunc(f.enum, func(v any) bool {
		text := fmt.Sprint(v)
		if k != kindNumber {
			return text == value
		}
		a, errA := strconv.ParseFloat(text, 64)
		b, errB := strconv.ParseFloat(value, 64)
		return errA == nil && errB == nil && a == b
	})
}

// choices lists the allowed values.
func (f field) choices() string {
	texts := make([]string, len(f.enum))
	for i, v := range f.enum {
		texts[i] = fmt.Sprint(v)
	}
	return strings.Join(texts, ", ")
}

func (f field) notAllowed() error { return fmt.Errorf("must be one of: %s", f.choices()) }

// untypedEnum is true for a field that names its allowed values and no type.
func (f field) untypedEnum() bool { return f.kind == kindAny && len(f.enum) > 0 }

// allowedJSON is the JSON of the allowed value written as value: the schema names no type, so the value tells it.
func (f field) allowedJSON(value string) (json.RawMessage, error) {
	if i := f.allowed(f.kind, value); i >= 0 {
		return json.Marshal(f.enum[i])
	}
	isText := func(v any) bool { _, ok := v.(string); return ok }
	if value == "" && slices.ContainsFunc(f.enum, isText) {
		return json.Marshal(value)
	}
	return nil, f.notAllowed()
}

// raw checks the value of a body field and returns it as JSON.
func (f field) raw(value string) (json.RawMessage, error) {
	switch {
	case f.kind == kindString:
		if _, err := f.text(f.kind, value); err != nil {
			return nil, err
		}
		return json.Marshal(value)
	case value == "null" && f.nullable:
		return json.RawMessage(value), nil
	case f.untypedEnum():
		return f.allowedJSON(value)
	case value == "":
		return nil, fmt.Errorf("an empty value is not valid for the type %s", f.kind)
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
		if errors.Is(err, strconv.ErrRange) {
			return "", errors.New("is out of the 64-bit integer range")
		}
		if err != nil {
			return "", errors.New("must be a whole number")
		}
		return strconv.FormatInt(n, 10), nil
	case kindNumber:
		// The text is sent as typed, so that no digit is lost: it has to be a JSON number.
		if !json.Valid([]byte(value)) || !strings.ContainsAny(value[:1], "-0123456789") {
			return "", errors.New("must be a number")
		}
		return value, nil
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
	field   field
	given   bool
	texts   []string        // path and query values
	raw     json.RawMessage // body value
	exposed bool            // a write-only field got a value on the command line
}

// String is empty so that the help shows no default.
func (in *input) String() string { return "" }

// Type names the value in the help.
func (in *input) Type() string {
	if in.field.untypedEnum() {
		return "value"
	}
	return string(in.field.kind)
}

// Set takes a value of the flag. It refuses none for a write-only field: the flag parser repeats a refused value.
func (in *input) Set(value string) error {
	in.given = true
	if in.field.writeOnly {
		// One value on the command line is enough: a later "-" does not take it out of the shell history.
		in.exposed = in.exposed || value != fromStdin
		return nil
	}
	return in.set(value)
}

// set checks and keeps a value of the field.
func (in *input) set(value string) error {
	f := in.field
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
