//go:build integration

package purge

import (
	"net/http"
	"testing"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

// writeScores writes a current and a replaced score on a trace that arrived and on one that never does.
func (f *suite) writeScores(t *testing.T, tenant harness.Tenant) {
	t.Helper()
	const spanID = "00f067aa0ba902c1"
	f.ingestText(t, tenant, spanID)
	arrived := harness.One[string](t, `select distinct trace_id from span where environment_id = $1`, tenant.EnvironmentID)
	for _, v := range []float64{0.25, 0.75} {
		harness.SendScores(t, f.s, tenant.Secret,
			harness.ScoreEntry(arrived, "quality", map[string]any{"number": v, "comment": "why"}),
			harness.ScoreEntry(harness.TraceOf(41), "quality", map[string]any{"number": v}))
	}
}

// evalRows counts the scores, score fields and model connections of a project.
func evalRows(t *testing.T, projectID string) [3]int {
	t.Helper()
	all := harness.RowsWhere(t, "project_id", projectID, "purge_audit")
	return [3]int{all["score"], all["score_config"], all["llm_connection"]}
}

// connect creates a model connection of the project through the API.
func (f *suite) connect(t *testing.T, cookie, projectID string) {
	t.Helper()
	r := f.call(t, cookie, http.MethodPost, harness.ProjectsPath+"/"+projectID+"/llm-connections",
		map[string]any{"name": "judge", "provider": "openai", "apiKey": "sk-purge-0000000000000000"})
	if r.Status/100 != 2 {
		t.Fatalf("create connection -> %d %s", r.Status, r.Body)
	}
}

// TestScorePurge checks that the purge of an environment or a project leaves none of its scores.
func TestScorePurge(t *testing.T) {
	f := &suite{s: harness.StartServer(t)}
	t.Run("the purge of an environment leaves none of its scores", f.environmentScores)
	t.Run("the purge of a project leaves no score, score field or model connection", f.projectScores)
}

func (f *suite) environmentScores(t *testing.T) {
	tenant, cookie := harness.SeedOwnedTenant(t, "purge-score-env")
	kept := harness.SeedEnvironment(t, tenant, "kept")
	foreign := harness.SeedTenant(t, "purge-score-env-other")
	for _, e := range []harness.Tenant{tenant, kept, foreign} {
		f.writeScores(t, e)
	}
	keptRows, foreignRows := harness.ScoreRows(t, kept), harness.ScoreRows(t, foreign)
	fields := evalRows(t, tenant.ProjectID)[1]
	harness.Equal(t, "rows before", len(harness.ScoreRows(t, tenant)), 4)

	f.call(t, cookie, http.MethodDelete, harness.ProjectsPath+"/"+tenant.ProjectID+"/environments/"+tenant.EnvironmentID, nil).
		RequireStatus(t, http.StatusOK)
	harness.Equal(t, "rows inside the grace period", len(harness.ScoreRows(t, tenant)), 4)
	harness.Exec(t, `update environment set deleted_at = now() - interval '8 days' where id = $1`, tenant.EnvironmentID)
	harness.RunTaskUntil(t, f.s, harness.TaskPurgeSweep, func() bool {
		return harness.One[int](t, `select count(*)::int from environment where id = $1`, tenant.EnvironmentID) == 0
	}, 0)

	harness.Equal(t, "rows of the purged environment", len(harness.ScoreRows(t, tenant)), 0)
	harness.Equal(t, "kept environment", harness.ScoreRows(t, kept), keptRows)
	harness.Equal(t, "other organization", harness.ScoreRows(t, foreign), foreignRows)
	harness.Equal(t, "score fields of the project", evalRows(t, tenant.ProjectID)[1], fields)
}

func (f *suite) projectScores(t *testing.T) {
	tenant, cookie := harness.SeedOwnedTenant(t, "purge-score-project")
	kept := harness.SeedProject(t, tenant, "kept-project")
	foreign, foreignCookie := harness.SeedOwnedTenant(t, "purge-score-project-other")
	for _, e := range []harness.Tenant{tenant, kept, foreign} {
		f.writeScores(t, e)
	}
	f.connect(t, cookie, tenant.ProjectID)
	f.connect(t, cookie, kept.ProjectID)
	f.connect(t, foreignCookie, foreign.ProjectID)
	keptRows, foreignRows := evalRows(t, kept.ProjectID), evalRows(t, foreign.ProjectID)
	for i, n := range evalRows(t, tenant.ProjectID) {
		if n == 0 || keptRows[i] == 0 || foreignRows[i] == 0 {
			t.Fatalf("kind %d has no rows before the delete", i)
		}
	}

	f.call(t, cookie, http.MethodDelete, harness.ProjectsPath+"/"+tenant.ProjectID, nil).RequireStatus(t, http.StatusOK)
	harness.Exec(t, `update environment set deleted_at = now() - interval '8 days' where project_id = $1`, tenant.ProjectID)
	harness.Exec(t, `update project set deleted_at = now() - interval '8 days' where id = $1`, tenant.ProjectID)
	harness.RunTaskUntil(t, f.s, harness.TaskPurgeSweep, func() bool {
		return harness.One[int](t, `select count(*)::int from project where id = $1`, tenant.ProjectID) == 0
	}, 0)

	harness.Equal(t, "scores, fields and connections of the purged project", evalRows(t, tenant.ProjectID), [3]int{})
	harness.Equal(t, "kept project", evalRows(t, kept.ProjectID), keptRows)
	harness.Equal(t, "other organization", evalRows(t, foreign.ProjectID), foreignRows)
}
