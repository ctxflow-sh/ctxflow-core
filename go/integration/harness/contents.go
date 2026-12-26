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

// UnreferencedContents counts the contents of an environment that no span_text row of the environment references.
func UnreferencedContents(t testing.TB, environmentID string) int {
	t.Helper()
	return One[int](t, `select count(*)::int from span_text_content c where c.environment_id = $1 and not exists (
		select 1 from span_text s where s.tenant_id = c.tenant_id and s.project_id = c.project_id
		and s.environment_id = c.environment_id and s.content_hash = c.hash)`, environmentID)
}
