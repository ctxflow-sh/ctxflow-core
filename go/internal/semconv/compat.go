package semconv

import (
	_ "embed" // the compatibility table
	"encoding/json"
	"fmt"
	"slices"
	"sync"
)

// The compatibility table: the rows that map a public attribute of an external convention to a `ctxflow.*`
// attribute. It runs in the projection, after the ledger. compat.json holds the rows of every dialect, in
// precedence order (agentcore goes first: the runtime wins over a framework backend), at the synced semconv (an enum
// is written as its `[key, value]` pairs in enumeration order). It is core code: edit it here, with tables.go. A row
// that gives `ctxflow.end_user.id` is only added, never removed: the sealed ledger keeps old traces under the key the
// client sent, and the end-user search and erasure read that key from here.

//go:embed compat.json
var compatJSON []byte

// Condition is a clause over one attribute of the same span; exactly one of the four members is set.
type Condition struct {
	Key     string  `json:"key"`
	Equals  *string `json:"equals"`
	Prefix  *string `json:"prefix"`
	Present bool    `json:"present"`
	Absent  bool    `json:"absent"`
}

// Transform is what a row does with the source value: copy, enum, to_int, json_text, json_int, strip_prefix, const,
// join or unquote. Only the members of its kind are set. unquote: a source string that holds a JSON-encoded scalar
// (a string literal such as the five characters "LLM", a number or a bool) gives the scalar as text; any other value
// is given unchanged, as copy does. A number comes out normalized the JavaScript way (1.0 gives "1", digits
// past 2^53 lose precision); one that is not finite (1e400) is given unchanged.
type Transform struct {
	Kind      string `json:"kind"`
	Value     string `json:"value"`
	Field     string `json:"field"`
	Prefix    string `json:"prefix"`
	With      string `json:"with"`
	Separator string `json:"separator"`
	// Values are the pairs of an enum, in the order JavaScript enumerates its keys.
	Values [][2]string `json:"values"`
}

// CompatRow is one row of the compatibility table.
type CompatRow struct {
	Source string `json:"source"`
	// From is where the source is read: "" for the span attributes, or resource, scope, name.
	From      string      `json:"from"`
	When      []Condition `json:"when"`
	Target    string      `json:"target"`
	Transform *Transform  `json:"transform"`
	// Dialect is the name of the dialect that owns the row.
	Dialect string `json:"-"`
}

// CompatTarget is the rows that give one `ctxflow.*` attribute, in precedence order (dialect order, then row order).
type CompatTarget struct {
	Target string
	Rows   []CompatRow
}

// CompatTargets are the rows grouped by target, in the order of the first row of each.
var CompatTargets = sync.OnceValue(func() []CompatTarget {
	var dialects []struct {
		Name string      `json:"name"`
		Rows []CompatRow `json:"rows"`
	}
	if err := json.Unmarshal(compatJSON, &dialects); err != nil {
		panic(fmt.Sprintf("semconv: compatibility table: %v", err))
	}
	var targets []CompatTarget
	index := map[string]int{}
	for _, d := range dialects {
		for _, row := range d.Rows {
			row.Dialect = d.Name
			i, ok := index[row.Target]
			if !ok {
				i = len(targets)
				index[row.Target] = i
				targets = append(targets, CompatTarget{Target: row.Target})
			}
			targets[i].Rows = append(targets[i].Rows, row)
		}
	}
	return targets
})

// IsModelCall reports whether a span is a model call: it says so in LlmOperation, or a row of the compatibility table
// gives that attribute from one of its own, each of which is an enum of one attribute. value is the text of an attribute
// of the span.
func IsModelCall(value func(key string) (string, bool)) bool {
	if own, ok := value(LlmOperation); ok && own != "" {
		return slices.Contains([]string{LlmOperationChat, LlmOperationTextCompletion, LlmOperationGenerateContent, LlmOperationLlm}, own)
	}
	for _, target := range CompatTargets() {
		if target.Target != LlmOperation {
			continue
		}
		for _, row := range target.Rows {
			found, ok := value(row.Source)
			if ok && row.Transform != nil && slices.ContainsFunc(row.Transform.Values, func(pair [2]string) bool { return pair[0] == found }) {
				return true
			}
		}
	}
	return false
}
