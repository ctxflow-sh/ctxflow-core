package harness

import (
	"testing"

	"github.com/jackc/pgx/v5"
)

// RowsMentioning returns, per table of the public schema, the rows whose text form contains needle, as ordered text:
// what the database holds about a user or a resource, without naming the tables that hold it. The tables in skip are
// left out (the ones a plain request changes, like the sessions).
func RowsMentioning(t testing.TB, needle string, skip ...string) map[string][]string {
	t.Helper()
	if skip == nil {
		skip = []string{}
	}
	out := map[string][]string{}
	for _, table := range Rows[string](t, `select table_name from information_schema.tables
		where table_schema = 'public' and table_type = 'BASE TABLE' and not table_name = any($1) order by 1`, skip) {
		docs := Rows[string](t, `select x::text from `+pgx.Identifier{table}.Sanitize()+` x where strpos(x::text, $1) > 0 order by 1`, needle)
		if len(docs) > 0 {
			out[table] = docs
		}
	}
	return out
}
