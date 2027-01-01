//go:build integration

package alerts

import (
	"net/http"
	"testing"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

// lifecycleSuite walks one rule from its creation to its deletion. The steps run in order.
type lifecycleSuite struct {
	*fixture
	id string
}

func TestRuleLifecycle(t *testing.T) {
	l := &lifecycleSuite{fixture: newFixture(t, "alert-lifecycle")}
	steps := []struct {
		name string
		step func(*testing.T)
	}{
		{"the catalogue lists the metrics a rule can watch", l.catalogue},
		{"create answers the rule with its defaults and writes it", l.created},
		{"list and get read the rule back", l.read},
		{"preview gives the current value and writes nothing", l.preview},
		{"silence for an hour: evaluated, the episode is silenced and no notice is written", l.silenced},
		{"unsilence writes no notice; the next pass records it", l.unsilenced},
		{"rename keeps the open episode", l.renamed},
		{"editing the condition closes the episode as edited and resolves the notice", l.edited},
		{"silence until removed reads silencedUntil null", l.indefinite},
		{"disable closes the episode as disabled, resolves the notice and stops the evaluation", l.disabled},
		{"enable evaluates the rule again", l.enabled},
		{"delete hides the rule, closes its episode and keeps the history", l.deleted},
	}
	for _, s := range steps {
		if !t.Run(s.name, s.step) {
			t.FailNow()
		}
	}
}

// catalogue: API section, "listAlertMetrics — the catalogue (id, family, unit, stats, usesMinSamples, label)".
func (l *lifecycleSuite) catalogue(t *testing.T) {
	type metric struct {
		ID             string   `json:"id"`
		Family         string   `json:"family"`
		Unit           string   `json:"unit"`
		Stats          []string `json:"stats"`
		UsesMinSamples bool     `json:"usesMinSamples"`
		Label          string   `json:"label"`
	}
	got := harness.OK[[]metric](t, harness.Get(t, l.s, l.viewer, metricsPath(l.tenant.ProjectID)))
	latency := harness.Find(t, got, "turns.latency", func(m metric) bool { return m.ID == "turns.latency" })
	harness.AssertHas(t, "stats of turns.latency", latency.Stats, "avg", "p95", "p99", "max")
	harness.Equal(t, "unit, usesMinSamples", [2]any{latency.Unit, latency.UsesMinSamples}, [2]any{"ms", true})
	harness.Find(t, got, "ingest.silence", func(m metric) bool { return m.ID == "ingest.silence" })
}

// created: AC2; defaults of the decisions (repeatEvery off, filter {}).
func (l *lifecycleSuite) created(t *testing.T) {
	body := latencyRule(l.tenant.EnvironmentID, "Slow turns")
	got := l.create(t, body)
	l.id = got.ID
	harness.Equal(t, "condition", [6]any{got.EnvironmentID, got.Name, got.Metric, got.Stat, got.Comparator, got.Severity},
		[6]any{l.tenant.EnvironmentID, "Slow turns", "turns.latency", "p95", ">", "critical"})
	harness.Equal(t, "numbers", [3]float64{got.Threshold, float64(got.WindowSeconds), float64(got.MinSamples)},
		[3]float64{threshold, 300, 3})
	harness.Equal(t, "repeatEvery, filter entries", [2]any{got.RepeatEvery, len(got.Filter)}, [2]any{"off", 0})
	harness.Equal(t, "enabled, silenced, state", [3]any{got.Enabled, got.Silenced, got.State}, [3]any{true, false, "ok"})
	harness.Equal(t, "never evaluated", [3]bool{got.LastValue == nil, got.LastEvaluatedAt == nil, got.OpenSince == nil},
		[3]bool{true, true, true})
	row := rowOf(t, l.id)
	harness.Equal(t, "row", row, ruleRow{Name: "Slow turns", Threshold: threshold, Window: 300, MinSamples: 3, Enabled: true})
}

func (l *lifecycleSuite) read(t *testing.T) {
	want := l.get(t, l.id)
	list := harness.OK[[]rule](t, harness.Get(t, l.s, l.viewer, rulesPath(l.tenant.ProjectID)))
	harness.Equal(t, "list", list, []rule{want})
	other := harness.SeedEnvironment(t, l.tenant, "other")
	filtered := harness.OK[[]rule](t, harness.Get(t, l.s, l.owner, rulesPath(l.tenant.ProjectID)+"?environmentId="+other.EnvironmentID))
	harness.Equal(t, "rules of another environment", len(filtered), 0)
}

// preview: API section, "the current value of a draft condition over its window, with no write".
func (l *lifecycleSuite) preview(t *testing.T) {
	l.turns(t, 3, slow)
	before := harness.SnapshotTenant(t, l.tenant.TenantID)
	body := latencyRule(l.tenant.EnvironmentID, "draft")
	delete(body, "name")
	delete(body, "severity")
	type preview struct {
		Value     *float64 `json:"value"`
		Measured  bool     `json:"measured"`
		WouldFire bool     `json:"wouldFire"`
		Reason    *string  `json:"reason"`
	}
	got := harness.OK[preview](t, harness.API(t, l.s, l.viewer, http.MethodPost, previewPath(l.tenant.ProjectID), body))
	harness.Equal(t, "preview", got, preview{Value: new(float64(slow)), Measured: true, WouldFire: true})
	harness.AssertUnchanged(t, l.tenant.TenantID, before)
}

// silenced: decision "silenced rule: still evaluated, episodes stored with silenced = true, no notice written".
func (l *lifecycleSuite) silenced(t *testing.T) {
	start := time.Now()
	got := l.patch(t, l.id, map[string]any{"silence": "1h"})
	harness.Equal(t, "silenced, state", [2]any{got.Silenced, got.State}, [2]any{true, "silenced"})
	until := harness.Deref(t, got.SilencedUntil, "silencedUntil")
	if d := until.Sub(start); d < 59*time.Minute || d > 61*time.Minute {
		t.Errorf("silencedUntil is %s from now, want 1h", d)
	}
	// a pointer, so that the one column is not scanned as a struct
	column := harness.One[*time.Time](t, `select silenced_until from alert_rule where id = $1`, l.id)
	stored := harness.Deref(t, column, "silenced_until")
	harness.Equal(t, "silenced_until is the silencedUntil of the answer", stored.Truncate(time.Second).Equal(until.Truncate(time.Second)), true)
	got = l.evaluate(t, l.id)
	harness.Equal(t, "lastValue", harness.Deref(t, got.LastValue, "lastValue"), float64(slow))
	harness.Deref(t, got.OpenSince, "openSince")
	harness.Equal(t, "state with an open episode", got.State, "silenced")
	harness.Equal(t, "episode rows", episodeRows(t, l.id), []episodeRow{{Open: true, Silenced: true}})
	harness.Equal(t, "notices", len(notices(t, l.s, l.viewer)), 0)
}

// unsilenced: contract details, "unsilencing a rule whose open episode never notified does not write a notice in the
// PATCH: the next evaluation that still finds the breach records it".
func (l *lifecycleSuite) unsilenced(t *testing.T) {
	got := l.patch(t, l.id, map[string]any{"silence": "off"})
	harness.Equal(t, "silenced, until, state", [3]any{got.Silenced, got.SilencedUntil == nil, got.State}, [3]any{false, true, "firing"})
	harness.Equal(t, "notices after the PATCH", len(notices(t, l.s, l.viewer)), 0)
	harness.Equal(t, "state after the pass", l.evaluate(t, l.id).State, "firing")
	n := l.notice(t)
	harness.Equal(t, "severity, occurrences, resolved", [3]any{n.Severity, n.Occurrences, n.ResolvedAt == nil}, [3]any{"critical", 1, true})
}

func (l *lifecycleSuite) renamed(t *testing.T) {
	got := l.patch(t, l.id, map[string]any{"name": "Very slow turns"})
	harness.Equal(t, "name, state", [2]string{got.Name, got.State}, [2]string{"Very slow turns", "firing"})
	harness.Equal(t, "row name", rowOf(t, l.id).Name, "Very slow turns")
	harness.Equal(t, "read back", l.get(t, l.id), got)
	rows := episodeRows(t, l.id)
	harness.Equal(t, "open", harness.Only(t, rows, "episodes").Open, true)
}

// edited: decision "editing the condition of a rule with an open episode closes it with edited (same Resolve)".
func (l *lifecycleSuite) edited(t *testing.T) {
	got := l.patch(t, l.id, map[string]any{"threshold": 2000})
	harness.Equal(t, "threshold, openSince null", [2]any{got.Threshold, got.OpenSince == nil}, [2]any{float64(2000), true})
	harness.Equal(t, "row threshold", rowOf(t, l.id).Threshold, float64(2000))
	harness.Equal(t, "read back", l.get(t, l.id), got)
	harness.Equal(t, "episode rows", episodeRows(t, l.id), []episodeRow{{EndReason: new("edited"), Silenced: true}})
	harness.Deref(t, l.notice(t).ResolvedAt, "resolvedAt")
}

// silencedPast reads whether a rule is silenced for longer than the longest timed silence.
const silencedPast = `select coalesce(silenced_until > now() + interval '7 days', false) from alert_rule where id = $1`

// indefinite: contract details, "indefinite silence reads silenced: true, silencedUntil: null".
func (l *lifecycleSuite) indefinite(t *testing.T) {
	got := l.patch(t, l.id, map[string]any{"silence": "indefinite"})
	harness.Equal(t, "silenced, until null", [2]bool{got.Silenced, got.SilencedUntil == nil}, [2]bool{true, true})
	harness.Equal(t, "read back", l.get(t, l.id), got)
	harness.Equal(t, "state", got.State, "silenced")
	// the column holds a time past the longest timed silence
	harness.Equal(t, "silenced_until past 7 days", harness.One[bool](t, silencedPast, l.id), true)
	got = l.patch(t, l.id, map[string]any{"silence": "off"})
	harness.Equal(t, "silenced after off", got.Silenced, false)
	harness.Equal(t, "silenced_until cleared", harness.One[bool](t, `select silenced_until is null from alert_rule where id = $1`, l.id), true)
}

// disabled: AC5 and decision "disabled rule: not evaluated; an open episode closes with end_reason = disabled and the
// live notice is resolved".
func (l *lifecycleSuite) disabled(t *testing.T) {
	l.evaluate(t, l.id)
	harness.Equal(t, "reopened notice", [2]any{l.notice(t).Occurrences, l.notice(t).ResolvedAt == nil}, [2]any{2, true})
	got := l.patch(t, l.id, map[string]any{"enabled": false})
	harness.Equal(t, "enabled, state, openSince null", [3]any{got.Enabled, got.State, got.OpenSince == nil}, [3]any{false, "disabled", true})
	harness.Equal(t, "row enabled", rowOf(t, l.id).Enabled, false)
	rows := episodeRows(t, l.id)
	harness.Equal(t, "last episode", rows[len(rows)-1], episodeRow{EndReason: new("disabled")})
	harness.Deref(t, l.notice(t).ResolvedAt, "resolvedAt")

	before := rowOf(t, l.id)
	l.evaluate(t, l.id)
	harness.Equal(t, "row after a pass", rowOf(t, l.id), before)
	harness.Equal(t, "episodes after a pass", len(episodeRows(t, l.id)), len(rows))
}

func (l *lifecycleSuite) enabled(t *testing.T) {
	got := l.patch(t, l.id, map[string]any{"enabled": true})
	harness.Equal(t, "enabled", got.Enabled, true)
	got = l.evaluate(t, l.id)
	harness.Equal(t, "state", got.State, "firing")
	items := l.episodes(t, "?ruleId="+l.id)
	harness.Equal(t, "episodes listed", len(items), 3)
	harness.Equal(t, "the open one first", [3]any{items[0].EndedAt == nil, items[0].RuleName, items[0].FirstValue},
		[3]any{true, "Very slow turns", float64(slow)})
	reasons := harness.Pluck(items[1:], func(e episode) string { return harness.Deref(t, e.EndReason, "endReason") })
	harness.Equal(t, "the closed ones, newest first", reasons, []string{"disabled", "edited"})
}

// deleted: a deleted rule keeps its history, because the delete is a soft one. The rule first gets a channel and an open
// episode with a pending delivery, so that the delete has links and deliveries to remove.
func (l *lifecycleSuite) deleted(t *testing.T) {
	channel := l.createChannel(t, map[string]any{"name": "hook", "type": "webhook", "url": publicHook + "lifecycle"})
	l.patch(t, l.id, map[string]any{"channelIds": []string{channel.ID}})
	l.patch(t, l.id, map[string]any{"enabled": false})
	l.patch(t, l.id, map[string]any{"enabled": true})
	harness.Equal(t, "state before the delete", l.evaluate(t, l.id).State, "firing")
	const links = `select count(*)::int from alert_rule_channel where rule_id = $1`
	const pending = `select count(*)::int from alert_delivery d join alert_episode e on e.id = d.episode_id
		where e.rule_id = $1 and d.status = 'pending'`
	harness.Equal(t, "links before the delete", harness.One[int](t, links, l.id), 1)
	if harness.One[int](t, pending, l.id) == 0 {
		t.Fatal("no pending delivery before the delete")
	}
	before := l.episodes(t, "?ruleId="+l.id)
	harness.Equal(t, "notice open before the delete", l.notice(t).ResolvedAt == nil, true)

	path := rulePath(l.tenant.ProjectID, l.id)
	harness.API(t, l.s, l.owner, http.MethodDelete, path, nil).RequireStatus(t, http.StatusNoContent)
	harness.Equal(t, "deleted_at set and disabled", harness.One[bool](t,
		`select deleted_at is not null and not enabled from alert_rule where id = $1`, l.id), true)
	rows := episodeRows(t, l.id)
	harness.Equal(t, "episode rows", len(rows), len(before))
	harness.Equal(t, "the open episode", rows[len(rows)-1], episodeRow{EndReason: new("deleted")})
	harness.Equal(t, "channel links", harness.One[int](t, links, l.id), 0)
	harness.Equal(t, "pending deliveries", harness.One[int](t, pending, l.id), 0)
	// the delete resolves the notice of the rule
	harness.Deref(t, l.notice(t).ResolvedAt, "resolvedAt")

	// a deleted rule is never due: a pass over slow turns leaves its row, its episodes and its notice as they were
	row, resolved := rowOf(t, l.id), l.notice(t)
	makeDue(t, l.id)
	run(t, l.s)
	harness.Equal(t, "row after a pass", rowOf(t, l.id), row)
	harness.Equal(t, "episodes after a pass", episodeRows(t, l.id), rows)
	harness.Equal(t, "notice after a pass", l.notice(t), resolved)

	snapshot := harness.SnapshotTenant(t, l.tenant.TenantID)
	harness.AssertCode(t, harness.API(t, l.s, l.owner, http.MethodDelete, path, nil), http.StatusNotFound, "NOT_FOUND")
	harness.AssertCode(t, harness.Get(t, l.s, l.owner, path), http.StatusNotFound, "NOT_FOUND")
	harness.AssertCode(t, harness.API(t, l.s, l.owner, http.MethodPatch, path, map[string]any{"name": "back"}),
		http.StatusNotFound, "NOT_FOUND")
	harness.AssertUnchanged(t, l.tenant.TenantID, snapshot)
	harness.Equal(t, "list", len(harness.OK[[]rule](t, harness.Get(t, l.s, l.owner, rulesPath(l.tenant.ProjectID)))), 0)

	items := l.episodes(t, "?ruleId="+l.id)
	ids := func(e episode) string { return e.ID }
	harness.Equal(t, "episodes kept", harness.Pluck(items, ids), harness.Pluck(before, ids))
	for _, e := range items {
		harness.Equal(t, "ruleDeleted, ruleName", [2]any{e.RuleDeleted, e.RuleName}, [2]any{true, "Very slow turns"})
	}
	harness.Equal(t, "end reason of the open one", harness.Deref(t, items[0].EndReason, "endReason"), "deleted")
	harness.Deref(t, items[0].EndedAt, "endedAt")

	again := l.create(t, latencyRule(l.tenant.EnvironmentID, "Very slow turns"))
	harness.Equal(t, "the list has only the new rule",
		harness.OK[[]rule](t, harness.Get(t, l.s, l.owner, rulesPath(l.tenant.ProjectID))), []rule{l.get(t, again.ID)})
}
