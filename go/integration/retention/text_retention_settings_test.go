//go:build integration

package retention

import (
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

// textTraceID is the trace id of the n-th trace of a run: unique per run through tag (12 hex characters).
func textTraceID(n int, tag string) string {
	return fmt.Sprintf("%04x%s%s", n, tag, strings.Repeat("cd", 8))
}

// textTurnRef is the ref of the turn of a trace made by textTurnBody.
func textTurnRef(traceID string) string { return traceID + "-0000000000000001" }

// textTurnBody is an OTLP request with one agent turn (prompt and answer) whose root span is 0000000000000001.
func textTurnBody(traceID, prompt, answer string) map[string]any {
	return textSpanBody(traceID, harness.Attribute("input.value", prompt), harness.Attribute("output.value", answer))
}

// textSpanBody is an OTLP request with one agent turn whose root span is 0000000000000001 and carries the attributes.
func textSpanBody(traceID string, attributes ...harness.KeyValue) map[string]any {
	now := time.Now()
	return harness.ExportRequest(harness.ExportOptions{
		Resource: []harness.KeyValue{harness.Attribute("service.name", "text-it")},
		Scope:    map[string]any{"name": "it.text"},
		Spans: []harness.OTLPSpan{harness.WireSpan(harness.WireSpanOptions{
			TraceID: traceID, SpanID: "0000000000000001", Name: "agent",
			Start:      fmt.Sprint(now.UnixMilli() * 1_000_000),
			End:        fmt.Sprint(now.Add(500*time.Millisecond).UnixMilli() * 1_000_000),
			Status:     map[string]any{"code": 1},
			Attributes: append([]harness.KeyValue{harness.Attribute("openinference.span.kind", "AGENT")}, attributes...),
		})},
	})
}

// settingsWorld is the world of the settings cases and the tag that makes their trace ids unique.
type settingsWorld struct {
	f   *textSuite
	w   *harness.World
	tag string
}

// projectPath is the project route of the organization A of the world.
func (sw settingsWorld) projectPath() string { return "/api/v1/projects/" + sw.w.A.Tenant.ProjectID }

// textOf reads the text of the turn of a trace of organization A, as its owner.
func (sw settingsWorld) textOf(t *testing.T, traceID string) turnText {
	t.Helper()
	path := sw.w.A.Tenant.API() + "/turns/" + textTurnRef(traceID) + "/text"
	return harness.OK[turnText](t, harness.Get(t, sw.f.s, sw.w.A.As(harness.RoleOwner), path))
}

// project reads the text settings of the project of organization A as its owner.
func (sw settingsWorld) project(t *testing.T) textSettings {
	t.Helper()
	return harness.OK[textSettings](t, harness.Get(t, sw.f.s, sw.w.A.As(harness.RoleOwner), sw.projectPath()))
}

// patch changes the settings of the project of organization A as its owner and returns the settings in the answer.
func (sw settingsWorld) patch(t *testing.T, body map[string]any) textSettings {
	t.Helper()
	return harness.OKExact[textSettings](t, sw.f.patchSettings(t, sw.w.A.As(harness.RoleOwner), sw.w.A.Tenant.ProjectID, body))
}

// projectRow is the settings columns of the project of organization A.
func (sw settingsWorld) projectRow(t *testing.T) (storeText bool, days int) {
	t.Helper()
	row := harness.One[struct {
		StoreText bool `db:"store_text"`
		Days      int  `db:"text_retention_days"`
	}](t, `select store_text, text_retention_days from project where id = $1`, sw.w.A.Tenant.ProjectID)
	return row.StoreText, row.Days
}

// ingest posts a turn to organization A, requiring 200.
func (sw settingsWorld) ingest(t *testing.T, traceID, prompt, answer string) {
	t.Helper()
	harness.IngestOK(t, sw.f.s, sw.w.A.IngestKey, textTurnBody(traceID, prompt, answer))
}

// ledgerCount counts the ledger rows of organization A.
func (sw settingsWorld) ledgerCount(t *testing.T) int { return textLedger(t, sw.w.A.Tenant.TenantID).N }

// textBrief is a text row without the columns that change (id, times).
type textBrief struct {
	Key     string
	Value   *string
	Bytes   int
	Expired bool
}

// briefOf reduces the rows of a trace to what the first lifecycle step pins.
func briefOf(rows []dbTextRow) []textBrief {
	out := make([]textBrief, len(rows))
	for i, r := range rows {
		out[i] = textBrief{Key: r.Key, Value: r.Value, Bytes: r.Bytes, Expired: r.ExpiredAt != nil}
	}
	return out
}

// textKeys lists the keys of the text rows.
func textKeys(rows []dbTextRow) []string {
	keys := make([]string, len(rows))
	for i, r := range rows {
		keys[i] = r.Key
	}
	return keys
}

func (f *textSuite) textSettings(t *testing.T) {
	sw := settingsWorld{f: f, w: harness.SeedWorld(t, f.s), tag: strings.ReplaceAll(uuid.NewString(), "-", "")[:12]}
	t.Run("T1-T4 lifecycle: change the settings, ingest with store-text off and on, lower the retention, sweep", sw.lifecycle)
	t.Run("expires old text even when store-text is off, and leaves another organization's text alone", sw.expiresWhenOff)
	t.Run("T4: a turn that does not exist is 404, and the read follows the environment's access", sw.turnTextAccess)
}

func (sw settingsWorld) lifecycle(t *testing.T) {
	stored, notStored, later := textTraceID(1, sw.tag), textTraceID(2, sw.tag), textTraceID(3, sw.tag)

	// Defaults, read back through the project.
	harness.Equal(t, "default settings", sw.project(t), textSettings{StoreText: true, TextRetentionDays: 30})

	// T2 with store-text on: text rows written, one per content attribute.
	sw.ingest(t, stored, "question 1", "answer 1")
	rows := dbText(t, stored)
	harness.Equal(t, "text rows", briefOf(rows), []textBrief{
		{Key: "input.value", Value: new("question 1"), Bytes: 10},
		{Key: "output.value", Value: new("answer 1"), Bytes: 8},
	})
	body1 := sw.textOf(t, stored)
	harness.Equal(t, "store text and retention", [2]any{body1.StoreText, body1.RetentionDays}, [2]any{true, 30})
	assertStoredText(t, "prompt", body1.Prompt, "question 1")
	harness.Equal(t, "prompt key", body1.Prompt.Key, new("input.value"))
	harness.Equal(t, "prompt bytes", body1.Prompt.Bytes, new(10))
	assertStoredText(t, "answer", body1.Answer, "answer 1")

	sw.storeTextOff(t, stored, rows)
	sw.ingestWhileOff(t, notStored)

	// T1: both fields, retention 5 days.
	harness.Equal(t, "both fields", sw.patch(t, map[string]any{"storeText": true, "textRetentionDays": 5}), textSettings{StoreText: true, TextRetentionDays: 5})
	storeText, days := sw.projectRow(t)
	harness.Equal(t, "project row", [2]any{storeText, days}, [2]any{true, 5})
	harness.Equal(t, "retention of the text read", sw.textOf(t, stored).RetentionDays, 5)
	sw.ingest(t, later, "question 3", "answer 3")
	harness.Equal(t, "keys of the later turn", textKeys(dbText(t, later)), []string{"input.value", "output.value"})

	sw.sweepExpires(t, stored, later)
}

// storeTextOff checks the switch of store-text to off: the answer, the row, the read back, and that nothing else
// changes (the ledger, the text already stored).
func (sw settingsWorld) storeTextOff(t *testing.T, stored string, rows []dbTextRow) {
	t.Helper()
	ledgerBefore := sw.ledgerCount(t)
	harness.Equal(t, "answer", sw.patch(t, map[string]any{"storeText": false}), textSettings{StoreText: false, TextRetentionDays: 30})
	storeText, days := sw.projectRow(t)
	harness.Equal(t, "project row", [2]any{storeText, days}, [2]any{false, 30})
	harness.Equal(t, "project read back", sw.project(t), textSettings{StoreText: false, TextRetentionDays: 30})
	harness.Equal(t, "ledger rows", sw.ledgerCount(t), ledgerBefore)
	// Existing text stays when the switch goes off.
	harness.Equal(t, "text rows", dbText(t, stored), rows)
	harness.Equal(t, "store text of the read", sw.textOf(t, stored).StoreText, false)
}

// ingestWhileOff checks T2 with store-text off: accepted, the ledger grows, no text, the turn says not_received.
func (sw settingsWorld) ingestWhileOff(t *testing.T, notStored string) {
	t.Helper()
	ledgerBefore := sw.ledgerCount(t)
	sw.ingest(t, notStored, "secret question", "secret answer")
	if sw.ledgerCount(t) <= ledgerBefore {
		t.Errorf("the ledger did not grow: %d rows, was %d", sw.ledgerCount(t), ledgerBefore)
	}
	harness.Equal(t, "text rows", len(dbText(t, notStored)), 0)
	payloads := strings.Join(harness.Rows[string](t, `select payload::text from evidence_event where tenant_id = $1 and trace_id = $2`,
		sw.w.A.Tenant.TenantID, notStored), "\n")
	for _, secret := range []string{"secret question", "secret answer"} {
		if strings.Contains(payloads, secret) {
			t.Errorf("the ledger holds %q", secret)
		}
	}
	body := sw.textOf(t, notStored)
	harness.Equal(t, "store text", body.StoreText, false)
	harness.Equal(t, "prompt", body.Prompt, textValue{State: "not_received"})
	harness.Equal(t, "answer state", body.Answer.State, "not_received")
}

// sweepExpires checks T3: text received 10 days ago is expired by the sweep (retroactive), the recent text stays, and
// raising the retention does not bring it back.
func (sw settingsWorld) sweepExpires(t *testing.T, stored, later string) {
	t.Helper()
	// SQL on purpose: received_at is the server clock; the API cannot make text older.
	harness.Exec(t, `update span_text set received_at = now() - interval '10 days' where trace_id = $1`, stored)
	before := dbText(t, stored)
	ledgerAtSweep := sw.ledgerCount(t)
	laterBefore := dbText(t, later)
	// The route runs the task twice and answers with the last run: the rows are asserted from the database.
	harness.Equal(t, "failed", harness.RunTask[textSweepResult](t, sw.f.s, harness.TaskTextSweep).Failed, 0)
	expired := dbText(t, stored)
	if len(expired) != 2 || len(before) != 2 {
		t.Fatalf("rows of the expired turn: %d, before the sweep %d, want 2", len(expired), len(before))
	}
	for i, r := range expired {
		harness.Equal(t, "value of "+r.Key, r.Value, (*string)(nil))
		if r.ExpiredAt == nil {
			t.Errorf("%s has no expired_at", r.Key)
		}
		harness.Equal(t, "key", r.Key, before[i].Key)
		harness.Equal(t, "bytes of "+r.Key, r.Bytes, before[i].Bytes)
		harness.Equal(t, "seq of "+r.Key, r.Seq, before[i].Seq)
		harness.Equal(t, "received_at of "+r.Key, r.ReceivedAt, before[i].ReceivedAt)
	}
	harness.Equal(t, "text of the later turn", dbText(t, later), laterBefore)
	harness.Equal(t, "ledger rows", sw.ledgerCount(t), ledgerAtSweep)
	body := sw.textOf(t, stored)
	harness.Equal(t, "prompt state", body.Prompt.State, "expired")
	harness.Equal(t, "prompt text", body.Prompt.Text, (*string)(nil))
	harness.Equal(t, "prompt key", body.Prompt.Key, new("input.value"))
	harness.Equal(t, "prompt bytes", body.Prompt.Bytes, new(10))
	harness.Equal(t, "answer state", body.Answer.State, "expired")
	harness.Equal(t, "state of the later prompt", sw.textOf(t, later).Prompt.State, "stored")

	harness.Equal(t, "raised retention", sw.patch(t, map[string]any{"textRetentionDays": 90}), textSettings{StoreText: true, TextRetentionDays: 90})
	harness.Equal(t, "expired by the second sweep", harness.RunTask[textSweepResult](t, sw.f.s, harness.TaskTextSweep).Expired, 0)
	harness.Equal(t, "text rows", dbText(t, stored), expired)
	harness.Equal(t, "prompt state", sw.textOf(t, stored).Prompt.State, "expired")
	if !allValuesNull(dbText(t, stored)) {
		t.Error("a raised retention brought text back")
	}
}

func (sw settingsWorld) expiresWhenOff(t *testing.T) {
	owner := sw.w.A.As(harness.RoleOwner)
	mine, theirs := textTraceID(4, sw.tag), textTraceID(5, sw.tag)
	sw.f.patchSettings(t, owner, sw.w.A.Tenant.ProjectID, map[string]any{"storeText": true, "textRetentionDays": 2}).
		RequireStatus(t, http.StatusOK)
	sw.ingest(t, mine, "q", "a")
	harness.IngestOK(t, sw.f.s, sw.w.B.IngestKey, textTurnBody(theirs, "q", "a"))
	harness.Exec(t, `update span_text set received_at = now() - interval '5 days' where trace_id = any($1)`, []string{mine, theirs})
	sw.f.patchSettings(t, owner, sw.w.A.Tenant.ProjectID, map[string]any{"storeText": false}).RequireStatus(t, http.StatusOK)
	otherBefore := dbText(t, theirs)
	harness.RunTaskUntil(t, sw.f.s, harness.TaskTextSweep, func() bool { return allValuesNull(dbText(t, mine)) }, 0)
	for _, r := range dbText(t, mine) {
		if r.ExpiredAt == nil {
			t.Errorf("%s has no expired_at", r.Key)
		}
	}
	// B keeps the default 30 days: its 5-day-old text stays.
	theirRows := dbText(t, theirs)
	harness.Equal(t, "the text of the other organization", theirRows, otherBefore)
	for _, r := range theirRows {
		if r.Value == nil {
			t.Errorf("the text %s of the other organization was expired", r.Key)
		}
	}
}

// accessCase is a call of the text read of a turn and the status it must get.
type accessCase struct {
	name       string
	credential harness.Credential
	ref, base  string
	status     int
}

func (sw settingsWorld) turnTextAccess(t *testing.T) {
	a, b := sw.w.A, sw.w.B
	trace := textTraceID(6, sw.tag)
	sw.ingest(t, trace, "q6", "a6")
	base := a.Tenant.API() + "/turns"
	var cases []accessCase
	for _, c := range harness.APICredentials(a) {
		cases = append(cases, accessCase{c.Name, c.Credential, textTurnRef(trace), base, http.StatusOK})
	}
	cases = append(cases,
		accessCase{"ingest-key", harness.Bearer(a.IngestKey), textTurnRef(trace), base, http.StatusUnauthorized},
		accessCase{"unknown turn", a.As(harness.RoleViewer), textTurnRef(textTraceID(7, sw.tag)), base, http.StatusNotFound},
		accessCase{
			"turn of another organization", a.As(harness.RoleOwner), textTurnRef(trace),
			b.Tenant.API() + "/turns", http.StatusNotFound,
		},
	)
	for _, c := range cases {
		before := harness.SnapshotWorld(t, sw.w)
		r := harness.Get(t, sw.f.s, c.credential, c.base+"/"+c.ref+"/text")
		switch c.status {
		case http.StatusNotFound:
			harness.AssertDefined(t, r, c.status, "NOT_FOUND")
		case http.StatusUnauthorized:
			harness.AssertDefined(t, r, c.status, "UNAUTHORIZED")
		default:
			if r.Status != c.status {
				t.Errorf("%s: status %d, want %d: %s", c.name, r.Status, c.status, r.Body)
			}
		}
		before.AssertUnchanged(t, sw.w)
	}
}
