//go:build integration

package alerts

import (
	"net/http"
	"testing"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

// groupReads is the count of group reads of the evaluator of s (test build only).
func groupReads(t *testing.T, s *harness.Server) int {
	t.Helper()
	r := harness.Raw(t, s, http.MethodGet, "/api/_test/alerts/group-reads", map[string]string{"Origin": s.BaseURL}, nil)
	return harness.Decode[struct {
		Reads int `json:"reads"`
	}](t, r.RequireStatus(t, http.StatusOK)).Reads
}

// readsOfPass makes exactly these rules due, runs one pass and returns the group reads it made. The other rules of the
// database are postponed by SQL, as there is no clock route.
func readsOfPass(t *testing.T, s *harness.Server, ids []string) int {
	t.Helper()
	harness.Exec(t, `update alert_rule set next_eval_at = now() + interval '1 day' where not id = any($1)`, ids)
	makeDue(t, ids...)
	before := groupReads(t, s)
	run(t, s)
	return groupReads(t, s) - before
}

// AC6: rules with the same environment, family, window and filter share one read; another window is another group.
func TestGroups(t *testing.T) {
	f := newFixture(t, "alert-groups")
	f.turns(t, 3, slow)
	ids := make([]string, 0, 4)
	for i, stat := range []string{"p95", "avg", "max"} {
		body := latencyRule(f.tenant.EnvironmentID, "rule "+stat)
		body["stat"], body["threshold"] = stat, threshold*(i+1)
		ids = append(ids, f.create(t, body).ID)
	}
	harness.Equal(t, "reads for 3 rules of one key", readsOfPass(t, f.s, ids), 1)
	for _, id := range ids {
		harness.Equal(t, "outcome of "+id, *rowOf(t, id).LastOutcome, "breach")
	}

	wider := latencyRule(f.tenant.EnvironmentID, "rule over 15 minutes")
	wider["windowSeconds"] = 900
	ids = append(ids, f.create(t, wider).ID)
	harness.Equal(t, "reads with a rule of another window", readsOfPass(t, f.s, ids), 2)
	other := rowOf(t, ids[3])
	harness.Equal(t, "outcome, value of the other window",
		[2]any{harness.Deref(t, other.LastOutcome, "last_outcome"), harness.Deref(t, other.LastValue, "last_value")},
		[2]any{"breach", float64(slow)})
}
