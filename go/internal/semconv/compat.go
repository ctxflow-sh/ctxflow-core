package semconv

import (
	_ "embed" // the compatibility table
	"encoding/json"
	"fmt"
	"sync"
)

// The compatibility table: the rows that map a public attribute of an external convention to a `ctxflow.*`
// attribute. It runs in the projection, after the ledger. compat.json is the table of server/semconv/dialects
// (`compat` of every dialect, in precedence order) at semconv 0.6.0; change the dialect files there first, and write
// the file again with their `DIALECTS` list (an enum is written as its `[key, value]` pairs in enumeration order).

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

// Transform is what a row does with the source value: copy, enum, to_int, json_text, json_int, strip_prefix, const
// or join. Only the members of its kind are set.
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
