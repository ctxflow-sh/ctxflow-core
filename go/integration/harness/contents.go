//go:build integration

package harness

import (
	"slices"
	"strings"
	"testing"
)

// ChatMessage is one GenAI message in canonical form (sorted keys, no blanks), so that the stored content is exactly
// these bytes. The text must not need HTML escaping.
func ChatMessage(t testing.TB, role, text string) string {
	t.Helper()
	return JSON(t, map[string]any{"role": role, "parts": []any{map[string]any{"type": "text", "content": text}}})
}

// MessageList is the value of a message list attribute made of the messages.
func MessageList(messages ...string) string { return "[" + strings.Join(messages, ",") + "]" }

// StoredContents lists the values of the stored text contents (span_text_content) of an environment, in byte order.
func StoredContents(t testing.TB, environmentID string) []string {
	t.Helper()
	return Rows[string](t, `select value from span_text_content where environment_id = $1 order by value collate "C"`,
		environmentID)
}

// Sorted returns the values in byte order, as StoredContents lists them.
func Sorted(values ...string) []string {
	slices.Sort(values)
	return values
}

// UnreferencedContents counts the contents of an environment that no live (not expired) span_text row of the
// environment references.
func UnreferencedContents(t testing.TB, environmentID string) int {
	t.Helper()
	return One[int](t, `select count(*)::int from span_text_content c where c.environment_id = $1 and not exists (
		select 1 from span_text s where s.tenant_id = c.tenant_id and s.project_id = c.project_id
		and s.environment_id = c.environment_id and s.expired_at is null and s.content_hashes @> array[c.hash])`, environmentID)
}

// StoreAsOld rewrites the text rows of the key in an environment as the old ingest left them: per value one row with the
// first keep bytes of the value sent inline (no value when keep is 0), no content hashes, the size received and the
// truncated mark when not all of it is kept. It returns the key of each row written. The API cannot create those rows.
func StoreAsOld(t testing.TB, environmentID, key, sent string, keep int) []string {
	t.Helper()
	var value *string
	if keep > 0 {
		// the cut never splits a character
		value = new(strings.ToValidUTF8(sent[:keep], ""))
	}
	return Rows[string](t, `with old as (delete from span_text where environment_id = $1 and key = $2 returning *)
		insert into span_text (tenant_id, project_id, environment_id, seq, trace_id, span_id, started_at, location, position,
			key, value, bytes, truncated, received_at)
		select distinct on (trace_id, span_id, location, position) tenant_id, project_id, environment_id, seq, trace_id,
			span_id, started_at, location, position, key, $3::text, $4::int, $5::boolean, received_at from old
		returning key`, environmentID, key, value, len(sent), keep < len(sent))
}
