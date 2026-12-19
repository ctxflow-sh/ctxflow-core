package harness

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
)

// Doc is a table row read as JSON: column name to value. Two reads of an unchanged row are equal with reflect.DeepEqual,
// and a test can change one key of a copy to say "the same row except this column".
type Doc map[string]any

// FindRow reads the row of table whose id is id, as the superuser, and reports whether it exists. table is an
// identifier of the test, never user input.
func FindRow(t testing.TB, table, id string) (Doc, bool) {
	t.Helper()
	docs := Rows[string](t, `select to_jsonb(r)::text from `+pgx.Identifier{table}.Sanitize()+` r where r.id = $1`, id)
	if len(docs) == 0 {
		return nil, false
	}
	var d Doc
	if err := json.Unmarshal([]byte(docs[0]), &d); err != nil {
		t.Fatalf("row %s %s: %v", table, id, err)
	}
	return d, true
}

// RowDoc is FindRow for a row that must exist.
func RowDoc(t testing.TB, table, id string) Doc {
	t.Helper()
	d, ok := FindRow(t, table, id)
	if !ok {
		t.Fatalf("%s %s not found", table, id)
	}
	return d
}

// With returns a copy of d with the key set to value.
func (d Doc) With(key string, value any) Doc {
	c := make(Doc, len(d))
	for k, v := range d {
		c[k] = v
	}
	c[key] = value
	return c
}

// IsNull reports whether the column is NULL.
func (d Doc) IsNull(key string) bool { return d[key] == nil }

// Str is a text column; the test fails when it is NULL or not text.
func (d Doc) Str(t testing.TB, key string) string {
	t.Helper()
	s, ok := d[key].(string)
	if !ok {
		t.Fatalf("column %s is %v, want text", key, d[key])
	}
	return s
}

// Num is a numeric column; the test fails when it is NULL or not a number.
func (d Doc) Num(t testing.TB, key string) float64 {
	t.Helper()
	n, ok := d[key].(float64)
	if !ok {
		t.Fatalf("column %s is %v, want a number", key, d[key])
	}
	return n
}

// Time is a timestamp column; the test fails when it is NULL or not a time.
func (d Doc) Time(t testing.TB, key string) time.Time {
	t.Helper()
	return ParseTime(t, d.Str(t, key))
}
