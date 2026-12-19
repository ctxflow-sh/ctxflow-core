package harness

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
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

// ParseTime parses an RFC 3339 time, as the API writes it and as Postgres prints it in JSON.
func ParseTime(t testing.TB, s string) time.Time {
	t.Helper()
	at, err := time.Parse(time.RFC3339Nano, s)
	if err != nil {
		t.Fatalf("not a time: %q: %v", s, err)
	}
	return at
}

// AssertSameInstant fails unless the API time got and the database time want are the same instant to the millisecond (an
// API may round to milliseconds what Postgres keeps in microseconds).
func AssertSameInstant(t testing.TB, what, got string, want time.Time) {
	t.Helper()
	if at := ParseTime(t, got); !at.Truncate(time.Millisecond).Equal(want.Truncate(time.Millisecond)) {
		t.Errorf("%s: %s, want %s", what, got, want.Format(time.RFC3339Nano))
	}
}

// AppTx runs fn in a transaction as the app role (ctxflow_app, subject to RLS) with the settings the server puts on a
// tenant transaction: app.tenant_id and, when projectID is not empty, app.project_id. It commits when fn returns nil
// and rolls back otherwise, and returns fn's error (or the one of the connection) so a test can check an SQLSTATE
// with PgCode.
func AppTx(t testing.TB, tenantID, projectID string, fn func(ctx context.Context, tx pgx.Tx) error) error {
	t.Helper()
	ctx := context.Background()
	conn, err := pgx.Connect(ctx, AppURL)
	if err != nil {
		t.Fatalf("connect as the app role: %v", err)
	}
	defer func() { _ = conn.Close(ctx) }()
	tx, err := conn.Begin(ctx)
	if err != nil {
		t.Fatalf("begin: %v", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	settings := [][2]string{{"app.tenant_id", tenantID}, {"app.project_id", projectID}}
	for _, s := range settings {
		if s[1] == "" {
			continue
		}
		if _, err := tx.Exec(ctx, `select set_config($1, $2, true)`, s[0], s[1]); err != nil {
			t.Fatalf("set %s: %v", s[0], err)
		}
	}
	if err := fn(ctx, tx); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// PgCode is the SQLSTATE of a Postgres error, or "" when err is none.
func PgCode(err error) string {
	var pg *pgconn.PgError
	if errors.As(err, &pg) {
		return pg.Code
	}
	return ""
}

// Eventually calls read every 100 ms until it reports ok and returns its value; it fails the test after timeout. Use
// it for what the server writes in the background.
func Eventually[T any](t testing.TB, timeout time.Duration, read func() (T, bool)) T {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for {
		if v, ok := read(); ok {
			return v
		}
		if time.Now().After(deadline) {
			t.Fatalf("condition not reached in %s", timeout)
		}
		time.Sleep(100 * time.Millisecond)
	}
}

// JSON is the JSON text of v.
func JSON(t testing.TB, v any) string {
	t.Helper()
	data, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("encode: %v", err)
	}
	return string(data)
}

// DecodeJSON unmarshals JSON text into v and fails the test when it is not JSON of that shape.
func DecodeJSON(t testing.TB, text string, v any) {
	t.Helper()
	if err := json.Unmarshal([]byte(text), v); err != nil {
		t.Fatalf("not the expected JSON: %v\n%s", err, text)
	}
}
