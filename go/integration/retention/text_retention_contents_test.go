//go:build integration

package retention

import (
	"net/http"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

// contentRetention is the world of the content retention case: a tenant with a retention of 5 days.
type contentRetention struct {
	*textSuite
	tenant harness.Tenant
	cred   harness.Credential
	tag    string
}

// ingestMessages posts a turn whose input is a message list, so it is stored as one row with a content per message.
func (c contentRetention) ingestMessages(t *testing.T, traceID string, messages ...string) {
	t.Helper()
	harness.IngestOK(t, c.s, c.tenant.Secret,
		textSpanBody(traceID, harness.Attribute("gen_ai.input.messages", harness.MessageList(messages...))))
}

// original reads the prompt of the turn of a trace with "Show original".
func (c contentRetention) original(t *testing.T, traceID string) textValue {
	t.Helper()
	path := c.tenant.API() + "/turns/" + textTurnRef(traceID) + "/text?original=true"
	return harness.OK[turnText](t, harness.Get(t, c.s, c.cred, path)).Prompt
}

// sweep runs the text sweep and requires that nothing failed.
func (c contentRetention) sweep(t *testing.T) {
	t.Helper()
	harness.Equal(t, "failed", harness.RunTask[textSweepResult](t, c.s, harness.TaskTextSweep).Failed, 0)
}

// rowState is what the rows of a trace say about expiry.
type rowState struct{ Rows, Expired, Values, Hashes int }

func rowsOf(t *testing.T, traceID string) rowState {
	t.Helper()
	return harness.One[rowState](t, `select count(*)::int as rows, count(expired_at)::int as expired,
		count(value)::int as "values", count(content_hashes)::int as hashes from span_text where trace_id = $1`, traceID)
}

// ageText dates the text rows of the traces 10 days back. SQL on purpose: received_at is the server clock.
func ageText(t *testing.T, traceIDs ...string) {
	t.Helper()
	harness.Exec(t, `update span_text set received_at = now() - interval '10 days' where trace_id = any($1)`, traceIDs)
}

// ageContent dates the last use of a content of the environment. SQL on purpose: the server clock sets it.
func ageContent(t *testing.T, environmentID, value, age string) {
	t.Helper()
	harness.Exec(t, `update span_text_content set first_received_at = now() - $3::interval, last_seen_at = now() - $3::interval
		where environment_id = $1 and value = $2`, environmentID, value, age)
}

// sharedContents is AC 2 of the content lifecycle (and AC 4 for the rows with an inline value).
func (f *textSuite) sharedContents(t *testing.T) {
	tenant, cookie := harness.SeedOwnedTenant(t, "content-retention")
	c := contentRetention{
		textSuite: f, tenant: tenant, cred: harness.Credential{Cookie: cookie},
		tag: strings.ReplaceAll(uuid.NewString(), "-", "")[:12],
	}
	f.patchSettings(t, c.cred, tenant.ProjectID, map[string]any{"textRetentionDays": 5}).RequireStatus(t, http.StatusOK)
	env := tenant.EnvironmentID

	shared := harness.ChatMessage(t, "system", "Shared instructions. "+strings.Repeat("Answer with care. ", 100))
	oldOnly := harness.ChatMessage(t, "user", "Question of the expired turn")
	touched := harness.ChatMessage(t, "user", "Question of an expired turn, used less than a day past the retention")
	live := harness.ChatMessage(t, "user", "Question of the live turn")
	expired, margin, kept := textTraceID(1, c.tag), textTraceID(2, c.tag), textTraceID(3, c.tag)
	c.ingestMessages(t, expired, shared, oldOnly)
	c.ingestMessages(t, margin, touched)

	// The shared content is 10 days unused when a new turn sends it again: that ingest records the new use.
	ageContent(t, env, shared, "10 days")
	c.ingestMessages(t, kept, shared, live)
	harness.Equal(t, "the reused content keeps its first arrival and has a new last use", harness.One[bool](t,
		`select first_received_at < now() - interval '9 days' and last_seen_at > now() - interval '1 day'
		from span_text_content where environment_id = $1 and value = $2`, env, shared), true)
	keptBefore := c.original(t, kept)

	// The two other turns are 10 days old. The contents of the live turn, the shared one too, keep the last use that its
	// ingest set:
	// a content is never older than a live row that uses it. Only the contents of expired turns alone are aged: `oldOnly`
	// for long, `touched` half a day before the cutoff, within the margin of 1 day.
	ageText(t, expired, margin)
	ageContent(t, env, oldOnly, "10 days")
	ageContent(t, env, touched, "5 days 12 hours")

	c.sweep(t)

	harness.Equal(t, "AC 2 rows of the expired turn", rowsOf(t, expired), rowState{Rows: 1, Expired: 1})
	harness.Equal(t, "AC 2 rows of the margin turn", rowsOf(t, margin), rowState{Rows: 1, Expired: 1})
	harness.Equal(t, "rows of the live turn", rowsOf(t, kept), rowState{Rows: 1, Hashes: 1})
	harness.Equal(t, "AC 2 contents: the one of expired turns only goes; the live and the recently used stay",
		harness.StoredContents(t, env), harness.Sorted(shared, live, touched))
	read := c.original(t, expired)
	harness.Equal(t, "AC 2 state of the expired turn", read.State, "expired")
	harness.Equal(t, "AC 2 text of the expired turn", read.Text, (*string)(nil))
	harness.Equal(t, "AC 2 live turn", c.original(t, kept), keptBefore)
	assertStoredText(t, "AC 2 live turn with the shared content", c.original(t, kept), harness.MessageList(shared, live))

	// The margin passes: the next pass deletes the content that only an expired turn uses.
	ageContent(t, env, touched, "7 days")
	c.sweep(t)
	harness.Equal(t, "AC 2 contents after the margin", harness.StoredContents(t, env), harness.Sorted(shared, live))

	// The last turn that uses them expires, and with it the last use of its contents: nothing is left.
	ageText(t, kept)
	for _, value := range []string{shared, live} {
		ageContent(t, env, value, "10 days")
	}
	c.sweep(t)
	harness.Equal(t, "AC 2 rows of the last turn", rowsOf(t, kept), rowState{Rows: 1, Expired: 1})
	harness.Equal(t, "AC 2 contents after the last turn expired", harness.StoredContents(t, env), []string{})

	c.oldInlineRows(t)
}

// oldInlineRows is AC 4: rows with the value inline, also cut ones, expire as before and those inside the retention stay.
func (c contentRetention) oldInlineRows(t *testing.T) {
	t.Helper()
	old, recent := textTraceID(4, c.tag), textTraceID(5, c.tag)
	harness.IngestOK(t, c.s, c.tenant.Secret, textTurnBody(old, "old question", "old answer"))
	harness.IngestOK(t, c.s, c.tenant.Secret, textTurnBody(recent, "recent question", "recent answer"))
	// SQL on purpose: a row cut at ingest by an earlier version cannot be made through the API any more.
	harness.Exec(t, `update span_text set truncated = true, bytes = 70000 where trace_id = any($1) and key = 'input.value'`,
		[]string{old, recent})
	recentBefore, readBefore := dbText(t, recent), c.original(t, recent)
	ageText(t, old)

	c.sweep(t)

	harness.Equal(t, "AC 4 old inline rows", rowsOf(t, old), rowState{Rows: 2, Expired: 2})
	harness.Equal(t, "AC 4 recent inline rows", dbText(t, recent), recentBefore)
	harness.Equal(t, "AC 4 state of the old turn", c.original(t, old).State, "expired")
	harness.Equal(t, "AC 4 read of the recent cut row", c.original(t, recent), readBefore)
}
