//go:build integration

package retention

import (
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

type scoreRetentionSuite struct{ s *harness.Server }

// TestScoreRetention checks what the text and the ledger retention do with scores.
func TestScoreRetention(t *testing.T) {
	f := &scoreRetentionSuite{s: harness.StartServer(t)}
	t.Run("expired score text and comments are hidden at once and null after the text sweep", f.text)
	t.Run("turning the ledger retention off while a sweep runs loses no score and no event", f.ledgerOff)
	t.Run("the scores of trimmed traces and old scores without a trace go with the ledger sweep", f.ledger)
	t.Run("the score of a conversation goes with its last turn, not before", f.conversation)
}

// textScores writes, on one trace, a text, a number and a like score with a comment, each written twice (current and
// replaced). The words of every text and comment hold the label.
func (f *scoreRetentionSuite) textScores(t *testing.T, tenant harness.Tenant, trace, label string) {
	t.Helper()
	for i, version := range []string{"replaced", "current"} {
		comment := label + " comment " + version
		harness.SendScores(t, f.s, tenant.Secret,
			harness.ScoreEntry(trace, "notes", map[string]any{"text": label + " text " + version, "comment": comment}),
			harness.ScoreEntry(trace, "quality", map[string]any{"number": 0.25 * float64(i+1), "comment": comment}),
			harness.ScoreEntry(trace, "rating", map[string]any{"like": i == 1, "comment": comment}))
	}
}

// ageScores moves the creation of every score of the environment back. SQL on purpose: created_at is the server clock.
func ageScores(t *testing.T, tenant harness.Tenant, trace string) {
	t.Helper()
	harness.Exec(t, `update score set created_at = created_at - interval '10 days' where environment_id = $1 and trace_id = $2`,
		tenant.EnvironmentID, trace)
}

// values is the number or like of each score of a history, by id.
func values(scores []harness.Score) map[string][2]any {
	out := map[string][2]any{}
	for _, s := range scores {
		var n, l any
		if s.Number != nil {
			n = *s.Number
		}
		if s.Like != nil {
			l = *s.Like
		}
		out[s.ID] = [2]any{n, l}
	}
	return out
}

// assertExpired checks that the reads and the export show every score with its value and without its words.
func (f *scoreRetentionSuite) assertExpired(t *testing.T, cred harness.Credential, tenant harness.Tenant, trace string, want map[string][2]any) {
	t.Helper()
	history := harness.ScoreHistory(t, f.s, cred, tenant, trace)
	harness.Equal(t, "values", values(history), want)
	for _, s := range append(history, harness.ListScores(t, f.s, cred, tenant)...) {
		if s.TraceID == trace && (s.Text != nil || s.Comment != nil || !s.TextExpired) {
			t.Errorf("score %s of %s is not expired: text %v, comment %v, textExpired %v", s.ID, s.Field, s.Text, s.Comment, s.TextExpired)
		}
	}
	f.assertExportExpired(t, cred, tenant, want)
}

// assertExportExpired checks that the export holds every score and none of the old words.
func (f *scoreRetentionSuite) assertExportExpired(t *testing.T, cred harness.Credential, tenant harness.Tenant, want map[string][2]any) {
	t.Helper()
	base := harness.ProjectsPath + "/" + tenant.ProjectID + "/export"
	for _, query := range []string{"", "?format=csv&type=scores"} {
		body := string(harness.Get(t, f.s, cred, base+query).RequireStatus(t, http.StatusOK).Body)
		for _, gone := range []string{"old text", "old comment"} {
			if strings.Contains(body, gone) {
				t.Errorf("the export %q holds %q", query, gone)
			}
		}
		for id := range want {
			if !strings.Contains(body, id) {
				t.Errorf("the export %q lost the score %s", query, id)
			}
		}
	}
}

func (f *scoreRetentionSuite) text(t *testing.T) {
	tenant, cookie := harness.SeedOwnedTenant(t, "score-text")
	cred := harness.Credential{Cookie: cookie}
	staging := harness.SeedEnvironment(t, tenant, "staging")
	unlimited := harness.SeedProject(t, tenant, "no-retention")
	foreign := harness.SeedTenant(t, "score-text-other")
	old, fresh := harness.TraceOf(31), harness.TraceOf(32)
	for _, env := range []harness.Tenant{tenant, staging, unlimited, foreign} {
		f.textScores(t, env, old, "old")
		ageScores(t, env, old)
	}
	f.textScores(t, tenant, fresh, "fresh")
	untouched := [][]harness.ScoreRow{harness.ScoreRows(t, unlimited), harness.ScoreRows(t, foreign)}
	freshRead := harness.ScoreHistory(t, f.s, cred, tenant, fresh)
	want := values(harness.ScoreHistory(t, f.s, cred, tenant, old))
	harness.Equal(t, "old scores", len(want), 6)
	before := harness.ScoreRows(t, tenant)

	harness.API(t, f.s, cred, http.MethodPatch, harness.ProjectsPath+"/"+tenant.ProjectID+"/settings",
		map[string]any{"textRetentionDays": 1}).RequireStatus(t, http.StatusOK)
	// Before the job: still stored, not returned.
	harness.Equal(t, "rows before the sweep", harness.ScoreRows(t, tenant), before)
	f.assertExpired(t, cred, tenant, old, want)

	expired := func(env harness.Tenant) bool {
		return !slices.ContainsFunc(harness.ScoreRows(t, env), func(r harness.ScoreRow) bool {
			return r.TraceID == old && (r.ValueText != nil || r.Comment != nil)
		})
	}
	harness.RunTaskUntil(t, f.s, harness.TaskTextSweep, func() bool { return expired(tenant) && expired(staging) }, 0)

	for _, env := range []harness.Tenant{tenant, staging} {
		rows := harness.Select(harness.ScoreRows(t, env), func(r harness.ScoreRow) bool { return r.TraceID == old })
		harness.Equal(t, "rows of the old trace", len(rows), 6)
		for _, r := range rows {
			if r.ValueText != nil || r.Comment != nil || r.TextExpiredAt == nil {
				t.Errorf("row %s: text %v, comment %v, expired at %v", r.ID, r.ValueText, r.Comment, r.TextExpiredAt)
			}
		}
	}
	f.assertExpired(t, cred, tenant, old, want)
	harness.Equal(t, "recent scores", harness.ScoreHistory(t, f.s, cred, tenant, fresh), freshRead)
	harness.Equal(t, "project without retention and other organization",
		[][]harness.ScoreRow{harness.ScoreRows(t, unlimited), harness.ScoreRows(t, foreign)}, untouched)
}

func (f *scoreRetentionSuite) ledgerRetention(t *testing.T, cred harness.Credential, tenant harness.Tenant, days any) {
	t.Helper()
	harness.API(t, f.s, cred, http.MethodPatch, ledgerSettingsPath(tenant.ProjectID, tenant.EnvironmentID),
		map[string]any{"ledgerRetentionDays": days}).RequireStatus(t, http.StatusOK)
}

// assertAged checks what list, history, summary and export of the environment show of the scores: the two traces that
// were aged ten days (live and lostOld) show oldShown versions each, the recent scores of lostNew show both.
func (f *scoreRetentionSuite) assertAged(t *testing.T, cred harness.Credential, tenant harness.Tenant, live, lostOld, lostNew string, oldShown int) {
	t.Helper()
	// an explicit window, longer than the age of the scores
	from := url.Values{"from": {time.Now().UTC().AddDate(0, 0, -20).Format(time.RFC3339)}, "limit": {"100"}}
	base := harness.ProjectsPath + "/" + tenant.ProjectID
	route := base + "/environments/" + tenant.EnvironmentID + "/scores"
	listed := harness.OK[harness.Page[harness.Score]](t, harness.Get(t, f.s, cred, route+"?"+from.Encode())).Items
	exported := harness.Select(harness.ExportLines(t, f.s, cred, tenant.ProjectID), func(l harness.ExportLine) bool {
		return l.Type == "score" && l.EnvironmentID == tenant.EnvironmentID
	})
	csv := string(harness.Get(t, f.s, cred, base+"/export?format=csv&type=scores").RequireStatus(t, http.StatusOK).Body)
	rows := harness.ScoreRows(t, tenant)
	for trace, want := range map[string]int{live: oldShown, lostOld: oldShown, lostNew: 2} {
		history := harness.ScoreHistory(t, f.s, cred, tenant, trace)
		harness.Equal(t, "history of "+trace, len(history), want)
		harness.Equal(t, "list of "+trace, len(harness.Select(listed, func(s harness.Score) bool { return s.TraceID == trace })), want/2)
		harness.Equal(t, "export of "+trace, len(harness.Select(exported, func(l harness.ExportLine) bool { return *l.TraceID == trace })), want)
		inCSV := harness.Select(rows, func(r harness.ScoreRow) bool { return r.TraceID == trace && strings.Contains(csv, r.ID) })
		harness.Equal(t, "CSV export of "+trace, len(inCSV), want)
	}
	summary := harness.OK[struct {
		Items []harness.ScoreCount `json:"items"`
	}](t, harness.Get(t, f.s, cred, route+"/summary?"+url.Values{"from": from["from"]}.Encode())).Items
	counted := 0
	for _, item := range summary {
		counted += item.Count
	}
	harness.Equal(t, "current scores counted", counted, len(listed))
}

// ledgerOff turns the retention off while a sweep that started under it waits for a lock: nothing is lost.
func (f *scoreRetentionSuite) ledgerOff(t *testing.T) {
	tenant, cookie := harness.SeedOwnedTenant(t, "score-ledger-off")
	cred := harness.Credential{Cookie: cookie}
	env := tenant.EnvironmentID
	trimmed, lost := ledgerRetentionHex("e5"), ledgerRetentionHex("f6")
	harness.IngestOK(t, f.s, tenant.Secret, ledgerRetentionSpan(trimmed, harness.SpanOf(1), ""))
	ledgerRetentionMoveBack(t, env)
	f.numberScores(t, tenant, trimmed, lost)
	ageScores(t, tenant, trimmed)
	ageScores(t, tenant, lost)
	scores, events := harness.ScoreRows(t, tenant), harness.Events(t, tenant)

	f.ledgerRetention(t, cred, tenant, 3)
	// the sweep waits to read the ledger, before it takes the settings it cuts by, so the change does not wait for it
	release := harness.HoldLock(t, `lock table evidence_event in access exclusive mode`)
	sweep := harness.StartTask(f.s, harness.TaskLedgerSweep)
	harness.Eventually(t, 30*time.Second, func() (int, bool) {
		n := harness.One[int](t, `select count(*)::int from pg_stat_activity
			where datname = current_database() and wait_event_type = 'Lock'`)
		return n, n > 0
	})
	f.ledgerRetention(t, cred, tenant, nil)
	release()
	if err := <-sweep; err != nil {
		t.Fatal(err)
	}

	harness.Equal(t, "scores", harness.ScoreRows(t, tenant), scores)
	harness.Equal(t, "ledger", harness.Events(t, tenant), events)
	harness.Equal(t, "history of the trace", len(harness.ScoreHistory(t, f.s, cred, tenant, trimmed)), 2)
	harness.Equal(t, "history without a trace", len(harness.ScoreHistory(t, f.s, cred, tenant, lost)), 2)
}

// numberScores writes a number score on each trace, twice: a current and a replaced one.
func (f *scoreRetentionSuite) numberScores(t *testing.T, tenant harness.Tenant, traces ...string) {
	t.Helper()
	for _, v := range []float64{0.25, 0.75} {
		for _, trace := range traces {
			harness.SendScores(t, f.s, tenant.Secret, harness.ScoreEntry(trace, "quality", map[string]any{"number": v}))
		}
	}
}

func (f *scoreRetentionSuite) ledger(t *testing.T) {
	tenant, cookie := harness.SeedOwnedTenant(t, "score-ledger")
	cred := harness.Credential{Cookie: cookie}
	env := tenant.EnvironmentID
	staging := harness.SeedEnvironment(t, tenant, "staging")
	foreign := harness.SeedTenant(t, "score-ledger-other")
	trimmed, live := ledgerRetentionHex("a1"), ledgerRetentionHex("b2")
	lostOld, lostNew := ledgerRetentionHex("c3"), ledgerRetentionHex("d4")

	// The same traces and scores in the environment that is cut and in two that are not.
	for _, e := range []harness.Tenant{tenant, staging, foreign} {
		harness.IngestOK(t, f.s, e.Secret, ledgerRetentionSpan(trimmed, harness.SpanOf(1), ""))
		ledgerRetentionMoveBack(t, e.EnvironmentID)
		for _, table := range []string{"span_text", "span"} {
			harness.Exec(t, `update `+table+` set received_at = `+ledgerRetentionDaysAgo+` where environment_id = $1`, e.EnvironmentID)
		}
		harness.IngestOK(t, f.s, e.Secret, ledgerRetentionSpan(live, harness.SpanOf(2), ""))
		f.numberScores(t, e, trimmed, live, lostOld, lostNew)
		ageScores(t, e, live) // an old score of a live trace stays
		ageScores(t, e, lostOld)
	}
	untouched := [][]harness.ScoreRow{harness.ScoreRows(t, staging), harness.ScoreRows(t, foreign)}
	kept := harness.Select(harness.ScoreRows(t, tenant), func(r harness.ScoreRow) bool { return r.TraceID == live || r.TraceID == lostNew })
	harness.Equal(t, "rows that stay", len(kept), 4)

	f.assertAged(t, cred, tenant, live, lostOld, lostNew, 2)

	f.ledgerRetention(t, cred, tenant, 3)
	// Before the job: the reads already leave out what is older than the retention, and every row is still stored.
	stored := harness.ScoreRows(t, tenant)
	f.assertAged(t, cred, tenant, live, lostOld, lostNew, 0)
	harness.Equal(t, "rows before the sweep", harness.ScoreRows(t, tenant), stored)
	f.assertAged(t, cred, staging, live, lostOld, lostNew, 2)
	harness.RunTaskUntil(t, f.s, harness.TaskLedgerSweep, func() bool {
		return ledgerRetentionCount(t, env, "evidence_event", `and trace_id = '`+trimmed+`'`) == 0
	}, 0)
	harness.RunTaskUntil(t, f.s, harness.TaskLedgerSweep, func() bool {
		return ledgerRetentionCount(t, env, "score", `and trace_id in ('`+trimmed+`', '`+lostOld+`')`) == 0
	}, 0)

	harness.Equal(t, "rows left", harness.ScoreRows(t, tenant), kept)
	for _, gone := range []string{trimmed, lostOld} {
		harness.Equal(t, "history of a gone trace", len(harness.ScoreHistory(t, f.s, cred, tenant, gone)), 0)
	}
	f.assertAged(t, cred, tenant, live, lostOld, lostNew, 0)
	harness.Equal(t, "other environment and organization",
		[][]harness.ScoreRow{harness.ScoreRows(t, staging), harness.ScoreRows(t, foreign)}, untouched)
}

// oldTurn ingests a turn of the conversation and dates what the environment holds ten days back.
func (f *scoreRetentionSuite) oldTurn(t *testing.T, tenant harness.Tenant, n int) {
	t.Helper()
	harness.IngestOK(t, f.s, tenant.Secret, harness.ConversationTurn(n, "kept-session", "erin"))
	f.moveBack(t, tenant)
}

func (f *scoreRetentionSuite) moveBack(t *testing.T, tenant harness.Tenant) {
	t.Helper()
	ledgerRetentionMoveBack(t, tenant.EnvironmentID)
	for _, table := range []string{"span_text", "span"} {
		harness.Exec(t, `update `+table+` set received_at = `+ledgerRetentionDaysAgo+` where environment_id = $1`, tenant.EnvironmentID)
	}
}

// sweepUntilTrimmed runs the ledger sweep until the events of the trace are gone, and then once more.
func (f *scoreRetentionSuite) sweepUntilTrimmed(t *testing.T, tenant harness.Tenant, trace string) {
	t.Helper()
	harness.RunTaskUntil(t, f.s, harness.TaskLedgerSweep, func() bool {
		return ledgerRetentionCount(t, tenant.EnvironmentID, "evidence_event", `and trace_id = '`+trace+`'`) == 0
	}, 0)
	harness.RunTask[ledgerSweepResult](t, f.s, harness.TaskLedgerSweep)
}

// conversationRows are the score rows of the whole conversation.
func conversationRows(t *testing.T, tenant harness.Tenant) []harness.ScoreRow {
	t.Helper()
	return harness.Select(harness.ScoreRows(t, tenant), func(r harness.ScoreRow) bool { return r.ConversationRef != "" })
}

// The scores of a conversation are deleted when the conversation has no turn left, and not before.
func (f *scoreRetentionSuite) conversation(t *testing.T) {
	tenant, cookie := harness.SeedOwnedTenant(t, "score-conversation")
	cred := harness.Credential{Cookie: cookie}
	base := harness.ProjectsPath + "/" + tenant.ProjectID
	scores := base + "/environments/" + tenant.EnvironmentID + "/scores"
	harness.API(t, f.s, cred, http.MethodPost, base+"/score-configs",
		map[string]any{"name": "solved", "valueType": "like", "appliesTo": "conversation"}).RequireStatus(t, http.StatusOK)
	f.oldTurn(t, tenant, 1)
	harness.IngestOK(t, f.s, tenant.Secret, harness.ConversationTurn(2, "kept-session", "erin"))
	ref := harness.ConversationRefOf(t, f.s, cred, tenant, "kept-session", 2)
	for _, like := range []bool{true, false} {
		harness.API(t, f.s, cred, http.MethodPost, scores, map[string]any{
			"conversationRef": ref, "scores": []any{map[string]any{"field": "solved", "like": like}},
		}).RequireStatus(t, http.StatusOK)
	}
	f.numberScores(t, tenant, harness.TraceOf(1))
	stored := conversationRows(t, tenant)
	harness.Equal(t, "versions of the conversation score", len(stored), 2)

	f.ledgerRetention(t, cred, tenant, 3)
	f.sweepUntilTrimmed(t, tenant, harness.TraceOf(1))
	harness.Equal(t, "rows while a turn is left", conversationRows(t, tenant), stored)
	listed := harness.ListScores(t, f.s, cred, tenant)
	harness.Equal(t, "listed while a turn is left", harness.Pluck(listed, func(s harness.Score) string {
		return harness.Deref(t, s.ConversationRef, "conversationRef")
	}), []string{ref})

	// the age of the score itself does not remove it either: as old as the first turn
	harness.Exec(t, `update score set created_at = created_at - interval '10 days' where environment_id = $1`, tenant.EnvironmentID)
	harness.RunTask[ledgerSweepResult](t, f.s, harness.TaskLedgerSweep)
	harness.Equal(t, "old rows while a turn is left", len(conversationRows(t, tenant)), 2)
	// the default window of the list is the last 24 hours; with conversationRef and no from it has every score of it
	old := harness.OK[harness.Page[harness.Score]](t, harness.Get(t, f.s, cred, scores+"?conversationRef="+ref)).Items
	harness.Equal(t, "old score listed by conversation", len(old), 1)

	f.moveBack(t, tenant)
	f.sweepUntilTrimmed(t, tenant, harness.TraceOf(2))
	harness.RunTaskUntil(t, f.s, harness.TaskLedgerSweep, func() bool { return len(conversationRows(t, tenant)) == 0 }, 0)
	harness.Equal(t, "rows", len(harness.ScoreRows(t, tenant)), 0)
	harness.Equal(t, "listed", len(harness.ListScores(t, f.s, cred, tenant)), 0)
}
