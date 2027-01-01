//go:build integration

package alerts

import (
	"testing"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

const purgeKind = "alerts.purge"

// age dates the episode of a rule days back: started that long ago and, when it is closed, ended then too (by SQL: the
// API cannot date an episode in the past).
func age(t *testing.T, ruleID string, startedDaysAgo, endedDaysAgo int) {
	t.Helper()
	harness.Exec(t, `update alert_episode set started_at = now() - make_interval(days => $2),
		ended_at = case when ended_at is not null then now() - make_interval(days => $3) end where rule_id = $1`,
		ruleID, startedDaysAgo, endedDaysAgo)
}

// Retention: "closed episodes older than 90 days are deleted daily"; newer and open ones stay.
func TestPurge(t *testing.T) {
	f := newFixture(t, "alert-purge")
	f.turns(t, 3, slow)
	ids := map[string]string{}
	for _, name := range []string{"old", "recent", "today", "open"} {
		ids[name] = f.create(t, latencyRule(f.tenant.EnvironmentID, name)).ID
		f.evaluate(t, ids[name])
	}
	for _, name := range []string{"old", "recent", "today"} {
		f.patch(t, ids[name], map[string]any{"enabled": false})
	}
	age(t, ids["old"], 92, 91)
	age(t, ids["recent"], 90, 89)
	age(t, ids["open"], 200, 0)
	rulesBefore := harness.OK[[]rule](t, harness.Get(t, f.s, f.owner, rulesPath(f.tenant.ProjectID)))
	kept := harness.Select(f.episodes(t, ""), func(e episode) bool { return e.RuleID != ids["old"] })
	harness.Equal(t, "episodes that must stay", len(kept), 3)

	got := harness.RunInstanceKind(t, f.s, purgeKind)
	harness.Equal(t, "kind, status, error", [3]string{got.Kind, got.Status, got.Error}, [3]string{purgeKind, "succeeded", ""})

	harness.Equal(t, "closed 91 days ago", len(episodeRows(t, ids["old"])), 0)
	harness.Equal(t, "closed 89 days ago", episodeRows(t, ids["recent"]), []episodeRow{{EndReason: new("disabled")}})
	harness.Equal(t, "closed today", episodeRows(t, ids["today"]), []episodeRow{{EndReason: new("disabled")}})
	harness.Equal(t, "open for 200 days", episodeRows(t, ids["open"]), []episodeRow{{Open: true}})
	harness.Equal(t, "episodes read back", f.episodes(t, ""), kept)
	harness.Equal(t, "rules", harness.OK[[]rule](t, harness.Get(t, f.s, f.owner, rulesPath(f.tenant.ProjectID))), rulesBefore)
}
