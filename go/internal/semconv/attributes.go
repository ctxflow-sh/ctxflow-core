package semconv

import (
	_ "embed" // the schema file
	"encoding/json"
	"fmt"
	"maps"
	"math"
	"regexp"
	"slices"
	"strings"
	"sync"
)

//go:embed attributes.schema.json
var schemaJSON []byte

type propertySchema struct {
	Type  string          `json:"type"`
	Enum  []string        `json:"enum"`
	Items *propertySchema `json:"items"`
}

type namedProperty struct {
	name string
	propertySchema
}

type compiled struct {
	// properties are in the order of the schema, the order in which the first error is found.
	properties []namedProperty
	patterns   []patternProperty
	names      map[string]struct{}
}

type patternProperty struct {
	re *regexp.Regexp
	propertySchema
}

var schema = sync.OnceValue(func() *compiled {
	var raw struct {
		Properties        json.RawMessage           `json:"properties"`
		PatternProperties map[string]propertySchema `json:"patternProperties"`
		PropertyNames     struct {
			AnyOf []struct {
				Enum []string `json:"enum"`
			} `json:"anyOf"`
		} `json:"propertyNames"`
	}
	if err := json.Unmarshal(schemaJSON, &raw); err != nil {
		panic(fmt.Sprintf("semconv: attributes schema: %v", err))
	}
	c := &compiled{names: map[string]struct{}{}}
	var props map[string]propertySchema
	if err := json.Unmarshal(raw.Properties, &props); err != nil {
		panic(fmt.Sprintf("semconv: attributes schema: %v", err))
	}
	for _, name := range orderedKeys(raw.Properties) {
		c.properties = append(c.properties, namedProperty{name, props[name]})
	}
	for pattern, p := range raw.PatternProperties {
		c.patterns = append(c.patterns, patternProperty{regexp.MustCompile(pattern), p})
	}
	for _, a := range raw.PropertyNames.AnyOf {
		for _, n := range a.Enum {
			c.names[n] = struct{}{}
		}
	}
	return c
})

// orderedKeys lists the keys of a JSON object in document order.
func orderedKeys(object json.RawMessage) []string {
	dec := json.NewDecoder(strings.NewReader(string(object)))
	if _, err := dec.Token(); err != nil {
		return nil
	}
	var keys []string
	for dec.More() {
		tok, err := dec.Token()
		if err != nil {
			return keys
		}
		key, _ := tok.(string)
		keys = append(keys, key)
		var skip json.RawMessage
		if err := dec.Decode(&skip); err != nil {
			return keys
		}
	}
	return keys
}

// ValidAttributeName reports whether a key is allowed: any key outside `ctxflow.`, or a `ctxflow.` key the registry declares.
func ValidAttributeName(key string) bool {
	if !strings.HasPrefix(key, "ctxflow.") {
		return true
	}
	_, ok := schema().names[key]
	return ok
}

// Problem is why an attribute object is not valid: the JSON pointer of the value and what is wrong with it, in the
// wording clients already receive.
type Problem struct {
	Path    string
	Message string
}

// ValidateAttributes checks the known keys of an attribute object (key to plain JSON value: nil, bool, string,
// float64, []any, map[string]any) against the registry: type and shape. It returns the first problem, or nil when the
// object is valid.
func ValidateAttributes(attributes map[string]any) *Problem {
	c := schema()
	for _, p := range c.properties {
		if v, ok := attributes[p.name]; ok {
			if problem := checkValue(v, p.propertySchema, "/"+escapePointer(p.name)); problem != nil {
				return problem
			}
		}
	}
	// The order of the keys only says which problem is the first one: they are sorted when there is one to report.
	for k, v := range attributes {
		if checkKey(c, k, v) != nil {
			return firstKeyProblem(c, attributes)
		}
	}
	return nil
}

// firstKeyProblem is the problem of the first key, in sorted order, that has one.
func firstKeyProblem(c *compiled, attributes map[string]any) *Problem {
	for _, k := range slices.Sorted(maps.Keys(attributes)) {
		if problem := checkKey(c, k, attributes[k]); problem != nil {
			return problem
		}
	}
	return nil
}

// checkKey checks one key of an attribute object: its value against the patterns it matches, and its name.
func checkKey(c *compiled, key string, value any) *Problem {
	if problem := checkPatterns(c, key, value); problem != nil {
		return problem
	}
	if !ValidAttributeName(key) {
		return &Problem{"", "must match a schema in anyOf"}
	}
	return nil
}

// checkPatterns checks a value against every pattern property that matches its key.
func checkPatterns(c *compiled, key string, value any) *Problem {
	for _, p := range c.patterns {
		if !p.re.MatchString(key) {
			continue
		}
		if problem := checkValue(value, p.propertySchema, "/"+escapePointer(key)); problem != nil {
			return problem
		}
	}
	return nil
}

func escapePointer(key string) string {
	return strings.ReplaceAll(strings.ReplaceAll(key, "~", "~0"), "/", "~1")
}

func checkValue(v any, s propertySchema, path string) *Problem {
	if !hasType(v, s.Type) {
		return &Problem{path, "must be " + s.Type}
	}
	if len(s.Enum) > 0 {
		if str, ok := v.(string); !ok || !slices.Contains(s.Enum, str) {
			return &Problem{path, "must be equal to one of the allowed values"}
		}
	}
	if list, ok := v.([]any); ok && s.Items != nil {
		return checkItems(list, *s.Items, path)
	}
	return nil
}

func checkItems(list []any, items propertySchema, path string) *Problem {
	for i, item := range list {
		if p := checkValue(item, items, fmt.Sprintf("%s/%d", path, i)); p != nil {
			return p
		}
	}
	return nil
}

func hasType(v any, t string) bool {
	switch t {
	case "string":
		_, ok := v.(string)
		return ok
	case "boolean":
		_, ok := v.(bool)
		return ok
	case "array":
		_, ok := v.([]any)
		return ok
	case "number":
		f, ok := v.(float64)
		return ok && !math.IsInf(f, 0) && !math.IsNaN(f)
	case "integer":
		f, ok := v.(float64)
		return ok && f == math.Trunc(f) && !math.IsInf(f, 0)
	}
	return true
}
