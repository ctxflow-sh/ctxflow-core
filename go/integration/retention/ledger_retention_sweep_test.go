//go:build integration

// Package retention tests the retention of the evidence ledger and of the stored text: the settings, the sweeps that cut
// and expire, and the reads that hide what is past the retention before a sweep runs.
package retention

import (
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

// ledgerRetentionSettings is the answer of the environment settings routes (EnvironmentSettings).
type ledgerRetentionSettings struct {
	LedgerRetentionDays *int `json:"ledgerRetentionDays"`
}

// ledgerSettingsPath is the settings route of an environment of a project.
func ledgerSettingsPath(projectID, environmentID string) string {
	return "/api/v1/projects/" + projectID + "/environments/" + environmentID + "/settings"
}

// ledgerRetentionDaysAgo is the SQL time of ten days ago at noon, of the same UTC day for every row it dates.
const ledgerRetentionDaysAgo = `date_trunc('day', now()) - interval '10 days' + interval '12 hours'`

// ledgerRetentionCount counts the rows of table (a constant of the test) of an environment that match the extra
// condition.
func ledgerRetentionCount(t *testing.T, environmentID, table, where string) int {
	t.Helper()
	return harness.One[int](t, fmt.Sprintf(`select count(*)::int from %s where environment_id = $1 %s`, table, where), environmentID)
}

// ledgerRetentionMoveBack dates the ledger rows of an environment ten days back. The ledger is append-only, so the
// update runs with the triggers off.
func ledgerRetentionMoveBack(t *testing.T, environmentID string) {
	t.Helper()
	harness.ExecWithoutTriggers(t, `update evidence_event set received_at = `+ledgerRetentionDaysAgo+` where environment_id = $1`, environmentID)
}

type ledgerSweepSuite struct {
	s *harness.Server
}

func TestLedgerRetentionSweep(t *testing.T) {
	l := &ledgerSweepSuite{s: harness.StartServer(t)}
	t.Run("deletes what is older than the retention, keeps the rest and verifies from the floor", l.sweep)
	t.Run("leaves no text content that no row references, and keeps the shared one", l.trimContents)
}

// oldBatch ingests the ctxobs fixture, moves it back ten days and returns the tenant, the cookie of its
// owner and the last event of that batch.
func (l *ledgerSweepSuite) oldBatch(t *testing.T) (harness.Tenant, string, harness.ChainHead) {
	t.Helper()
	tenant := harness.IngestFixture(t, l.s, "ctxobs", harness.IngestOptions{})
	cookie := harness.SeedSession(t, tenant)
	env := tenant.EnvironmentID
	ledgerRetentionMoveBack(t, env)
	for _, table := range []string{"span_text", "span"} {
		harness.Exec(t, `update `+table+` set received_at = `+ledgerRetentionDaysAgo+` where environment_id = $1`, env)
	}
	boundary := harness.One[harness.ChainHead](t, `select max(seq)::int as seq, (array_agg(hash order by seq desc))[1] as hash
		from evidence_event where environment_id = $1`, env)
	return tenant, cookie, boundary
}

func (l *ledgerSweepSuite) verifyFrom(t *testing.T, cookie string, tenant harness.Tenant, floor, headSeq int) {
	t.Helper()
	r := harness.Get(t, l.s, harness.Credential{Cookie: cookie}, tenant.API()+"/chain/verify")
	harness.Equal(t, "verify", harness.OKExact[harness.VerifyBody](t, r), harness.VerifyBody{OK: true, Checked: headSeq - floor, Floor: &floor})
}

func (l *ledgerSweepSuite) sweep(t *testing.T) {
	// Batch 1 arrives, then it is moved back ten days (rows and text of the same UTC day, so its resources and scopes
	// stay in the day of its spans).
	tenant, cookie, boundary := l.oldBatch(t)
	env, oldSeq := tenant.EnvironmentID, boundary.Seq
	oldTraces := harness.Rows[string](t, `select distinct trace_id from span where environment_id = $1 order by trace_id`, env)
	if len(oldTraces) < 2 {
		t.Fatalf("%d old traces, want more than one", len(oldTraces))
	}
	// One old trace is sent again today: its turn crosses the cut (evidence on both sides), so its rows and the
	// aggregates it references must survive the sweep without pointing below the floor.
	crossing, purged := oldTraces[0], oldTraces[1:]

	// Batch 2 arrives today with the same content (the same resources and scopes) under new ids, except the spans of
	// the crossing trace, which keep their ids.
	harness.IngestFixtureInto(t, l.s, tenant, "ctxobs", harness.IngestOptions{Transform: harness.RenewIDs("dead", crossing)})
	head := harness.HeadOf(t, tenant)
	newer := fmt.Sprintf(`and seq > %d`, oldSeq)
	newRows := ledgerRetentionCount(t, env, "evidence_event", newer)
	tracesOfNew := harness.One[int](t, `select count(distinct trace_id)::int from span where environment_id = $1 and seq > $2`, env, oldSeq)
	textNew := ledgerRetentionCount(t, env, "span_text", newer)
	projNew := ledgerRetentionCount(t, env, "span", newer)
	if newRows == 0 {
		t.Fatal("batch 2 wrote no ledger rows")
	}
	// Day epoch: batch 2 stored its own resources and scopes, it did not reuse those of ten days ago.
	if ledgerRetentionCount(t, env, "evidence_event", newer+` and kind in ('resource', 'scope')`) == 0 {
		t.Error("batch 2 stored no resource or scope")
	}
	if ledgerRetentionCount(t, env, "evidence_event", fmt.Sprintf(`and seq <= %d and kind = 'span'`, oldSeq)) == 0 {
		t.Error("batch 1 stored no span")
	}

	// Retention of 3 days through the API: batch 1 is past it, batch 2 is not.
	owner := harness.Credential{Cookie: cookie}
	patch := harness.API(t, l.s, owner, http.MethodPatch, ledgerSettingsPath(tenant.ProjectID, env), map[string]any{"ledgerRetentionDays": 3})
	harness.Equal(t, "settings", harness.OKExact[ledgerRetentionSettings](t, patch), ledgerRetentionSettings{LedgerRetentionDays: new(3)})

	harness.RunTaskUntil(t, l.s, harness.TaskLedgerSweep, func() bool {
		return ledgerRetentionCount(t, env, "evidence_event", fmt.Sprintf(`and seq <= %d`, oldSeq)) == 0
	}, 0)

	// The ledger: nothing received before the cut, everything of batch 2.
	harness.Equal(t, "ledger rows received before the cut", ledgerRetentionCount(t, env, "evidence_event",
		`and received_at < date_trunc('day', now() - interval '3 days')`), 0)
	harness.Equal(t, "ledger rows", ledgerRetentionCount(t, env, "evidence_event", ""), newRows)
	// Text and span rows of batch 1 are gone, those of batch 2 stay.
	harness.Equal(t, "old text rows", ledgerRetentionCount(t, env, "span_text", fmt.Sprintf(`and seq <= %d`, oldSeq)), 0)
	harness.Equal(t, "old span rows", ledgerRetentionCount(t, env, "span", fmt.Sprintf(`and seq <= %d`, oldSeq)), 0)
	harness.Equal(t, "text rows", ledgerRetentionCount(t, env, "span_text", ""), textNew)
	harness.Equal(t, "span rows", ledgerRetentionCount(t, env, "span", ""), projNew)
	// Read model: the spans of the traces of batch 1 are gone, those of batch 2 stay, and so do the spans of the
	// crossing trace (sent again after the cut, so it has spans on the new side).
	harness.Equal(t, "spans of the purged traces", harness.One[int](t,
		`select count(*)::int from span where environment_id = $1 and trace_id = any($2)`, env, purged), 0)
	harness.Equal(t, "traces left", harness.One[int](t, `select count(distinct trace_id)::int from span where environment_id = $1`, env), tracesOfNew)
	if ledgerRetentionCount(t, env, "span", `and trace_id = '`+crossing+`'`) == 0 {
		t.Error("the crossing trace has no span left")
	}
	// The child rows of a deleted span go with it.
	for _, table := range []string{"span_document", "span_chunk", "span_artifact_ref"} {
		harness.Equal(t, "orphans in "+table, harness.One[int](t, `select count(*)::int from `+table+` c where c.environment_id = $1
			and not exists (select 1 from span s where s.id = c.span_id)`, env), 0)
	}

	// The floor is the last deleted event; the head did not move.
	floor := harness.One[harness.ChainHead](t, `select seq::int as seq, hash from evidence_chain_floor where environment_id = $1`, env)
	harness.Equal(t, "floor", floor, boundary)
	cut := harness.One[struct {
		CutAt time.Time `db:"cut_at"`
	}](t, `select cut_at from evidence_chain_floor where environment_id = $1`, env)
	if cut.CutAt.IsZero() {
		t.Error("the floor has no cut_at")
	}
	harness.Equal(t, "head", harness.HeadOf(t, tenant), head)

	// The chain verifies from the floor to the head (the real verifyChain).
	l.verifyFrom(t, cookie, tenant, oldSeq, head.Seq)

	// The chain still takes appends after a cut (the head guard), and verifies again.
	harness.IngestFixtureInto(t, l.s, tenant, "ctxobs", harness.IngestOptions{Transform: harness.RenewIDs("beef", "")})
	later := harness.HeadOf(t, tenant).Seq
	if later <= head.Seq {
		t.Errorf("head seq %d after the new batch, want more than %d", later, head.Seq)
	}
	l.verifyFrom(t, cookie, tenant, oldSeq, later)
}

// ledgerRetentionSpan is an OTLP request with one span that carries a text (and a user when user is not empty), dated now.
func ledgerRetentionSpan(traceID, spanID, user string) map[string]any {
	now := time.Now()
	attrs := []harness.KeyValue{harness.Attribute("input.value", "ledger text")}
	if user != "" {
		attrs = append(attrs, harness.Attribute("user.id", user))
	}
	return harness.ExportRequest(harness.ExportOptions{
		Resource: []harness.KeyValue{harness.Attribute("service.name", "ledger-it")},
		Scope:    map[string]any{"name": "it.ledger"},
		Spans: []harness.OTLPSpan{harness.WireSpan(harness.WireSpanOptions{
			TraceID: traceID, SpanID: spanID, Name: "work",
			Start:      fmt.Sprintf("%d", now.UnixMilli()*1_000_000),
			End:        fmt.Sprintf("%d", now.Add(100*time.Millisecond).UnixMilli()*1_000_000),
			Status:     map[string]any{"code": 1},
			Attributes: attrs,
		})},
	})
}

// ledgerRetentionHex is the 32 hex digits of a trace id made of the 2 characters c, repeated.
func ledgerRetentionHex(c string) string { return strings.Repeat(c, 16) }

// contentTurn ingests a turn with a two-message input list and a short answer, which stays inline in its row.
func (l *ledgerSweepSuite) contentTurn(t *testing.T, tenant harness.Tenant, traceID, system, question, answer string) {
	t.Helper()
	harness.IngestOK(t, l.s, tenant.Secret, textSpanBody(traceID,
		harness.Attribute("gen_ai.input.messages", harness.MessageList(system, question)),
		harness.Attribute("output.value", answer)))
}

// trimContents is AC 3 of the content lifecycle for the ledger trim (and AC 4 for the inline rows). The contents were
// used just now: the trim deletes what no row references whatever their age.
func (l *ledgerSweepSuite) trimContents(t *testing.T) {
	tenant, cookie := harness.SeedOwnedTenant(t, "content-trim")
	cred := harness.Credential{Cookie: cookie}
	env := tenant.EnvironmentID
	system := harness.ChatMessage(t, "system", "Instructions that both turns send")
	oldQuestion := harness.ChatMessage(t, "user", "Question of the trimmed turn")
	newQuestion := harness.ChatMessage(t, "user", "Question of the kept turn")
	oldTrace, newTrace := ledgerRetentionHex("e1"), ledgerRetentionHex("e2")

	l.contentTurn(t, tenant, oldTrace, system, oldQuestion, "old inline answer")
	ledgerRetentionMoveBack(t, env)
	for _, table := range []string{"span_text", "span"} {
		harness.Exec(t, `update `+table+` set received_at = `+ledgerRetentionDaysAgo+` where environment_id = $1`, env)
	}
	l.contentTurn(t, tenant, newTrace, system, newQuestion, "new inline answer")
	harness.Equal(t, "contents before", harness.StoredContents(t, env), harness.Sorted(system, oldQuestion, newQuestion))

	harness.API(t, l.s, cred, http.MethodPatch, ledgerSettingsPath(tenant.ProjectID, env),
		map[string]any{"ledgerRetentionDays": 3}).RequireStatus(t, http.StatusOK)
	harness.RunTaskUntil(t, l.s, harness.TaskLedgerSweep, func() bool {
		return ledgerRetentionCount(t, env, "span_text", `and trace_id = '`+oldTrace+`'`) == 0
	}, 0)

	harness.Equal(t, "AC 3 contents that no row uses", harness.UnreferencedContents(t, env), 0)
	harness.Equal(t, "AC 3 contents after the trim", harness.StoredContents(t, env), harness.Sorted(system, newQuestion))
	harness.Equal(t, "AC 4 inline rows left", harness.Rows[string](t,
		`select value from span_text where environment_id = $1 and value is not null`, env), []string{"new inline answer"})
	read := harness.OK[turnText](t, harness.Get(t, l.s, cred, tenant.API()+"/turns/"+textTurnRef(newTrace)+"/text?original=true"))
	assertStoredText(t, "AC 3 kept turn with the shared content", read.Prompt, harness.MessageList(system, newQuestion))
}
