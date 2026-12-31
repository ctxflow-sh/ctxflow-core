//go:build integration

package ingest

import (
	"net/http"
	"testing"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

// evaluation is a `gen_ai.evaluation.result` span event.
func evaluation(attrs ...harness.KeyValue) map[string]any {
	return map[string]any{"name": "gen_ai.evaluation.result", "timeUnixNano": harness.SpanNanos(500), "attributes": attrs}
}

// scored is an evaluation event with the name and the value.
func scored(name string, value any, more ...harness.KeyValue) map[string]any {
	attrs := append([]harness.KeyValue{str("gen_ai.evaluation.name", name), harness.Attribute("gen_ai.evaluation.score.value", value)}, more...)
	return evaluation(attrs...)
}

// evaluatedRequest is an export with one span that carries the events.
func evaluatedRequest(n int, events ...any) map[string]any {
	return harness.ExportRequest(harness.ExportOptions{Spans: []harness.OTLPSpan{harness.WireSpan(harness.WireSpanOptions{
		TraceID: harness.TraceOf(n), SpanID: harness.SpanOf(n), Events: events,
	})}})
}

// evaluationRow is a score an evaluation event gave.
type evaluationRow struct {
	ID      string  `db:"id"`
	Field   string  `db:"field"`
	TraceID string  `db:"trace_id"`
	SpanID  string  `db:"span_id"`
	Source  string  `db:"source"`
	Author  string  `db:"author_key"`
	Value   float64 `db:"value_num"`
	Comment *string `db:"comment"`
}

func evaluationRows(t *testing.T, tenant harness.Tenant) []evaluationRow {
	t.Helper()
	return harness.Rows[evaluationRow](t, `select s.id, c.name as field, s.trace_id, s.span_id, s.source, s.author_key, s.value_num,
		s.comment from score s join score_config c on c.id = s.config_id where s.environment_id = $1 order by c.name`, tenant.EnvironmentID)
}

// scoresRoute is the score list of the environment of tenant.
func scoresRoute(tenant harness.Tenant) string {
	return harness.ProjectsPath + "/" + tenant.ProjectID + "/environments/" + tenant.EnvironmentID + "/scores"
}

// listedScore is the part of a listed score the tests read.
type listedScore struct {
	ID, TraceID, Field, Source, Author string
	SpanID, Comment                    *string
	Number                             *float64
}

func (f *ingestSuite) listedScores(t *testing.T, cookie string, tenant harness.Tenant) []listedScore {
	t.Helper()
	return harness.Paged[listedScore](t, f.s, harness.Credential{Cookie: cookie}, scoresRoute(tenant)+"?limit=100")
}

// Scores that arrive as span events of POST /v1/traces.
func TestEvaluationEvents(t *testing.T) {
	f := &ingestSuite{s: harness.StartServer(t)}
	t.Run("the same payload twice gives one score", f.evaluationTwice)
	t.Run("a span rebuild does not bring back a deleted score", f.evaluationDeleted)
	t.Run("an unusable value keeps the span and is counted", f.evaluationUnusable)
}

// AC4
func (f *ingestSuite) evaluationTwice(t *testing.T) {
	tenant, cookie := harness.SeedOwnedTenant(t, "eval-twice")
	request := evaluatedRequest(1, scored("faithfulness", 0.8, str("gen_ai.evaluation.explanation", "cites the source")))
	harness.AssertPartialSuccess(t, harness.PostTraces(t, f.s, tenant.Secret, request), harness.WireJSON)

	first := harness.Only(t, evaluationRows(t, tenant), "scores")
	harness.Equal(t, "score", [5]string{first.Field, first.TraceID, first.SpanID, first.Source, first.Author},
		[5]string{"faithfulness", harness.TraceOf(1), harness.SpanOf(1), "api", ""})
	harness.Equal(t, "value", first.Value, 0.8)
	harness.Equal(t, "comment", harness.Deref(t, first.Comment, "comment"), "cites the source")

	harness.AssertPartialSuccess(t, harness.PostTraces(t, f.s, tenant.Secret, request), harness.WireJSON)
	harness.Equal(t, "scores after the second send", evaluationRows(t, tenant), []evaluationRow{first})
	listed := harness.Only(t, f.listedScores(t, cookie, tenant), "listed")
	harness.Equal(t, "read back", [4]string{listed.ID, listed.Field, listed.Source, listed.Author},
		[4]string{first.ID, "faithfulness", "api", ""})
}

// AC5
func (f *ingestSuite) evaluationDeleted(t *testing.T) {
	tenant, cookie := harness.SeedOwnedTenant(t, "eval-rebuild")
	harness.IngestAll(t, f.s, tenant.Secret, evaluatedRequest(2, scored("faithfulness", 0.8), scored("relevance", 0.6)))
	stored := evaluationRows(t, tenant)
	harness.Equal(t, "scores", len(stored), 2)

	r := harness.API(t, f.s, harness.Credential{Cookie: cookie}, http.MethodDelete, scoresRoute(tenant)+"/"+stored[0].ID, nil)
	r.RequireStatus(t, http.StatusOK)
	harness.Equal(t, "scores after the delete", evaluationRows(t, tenant), stored[1:])

	harness.Exec(t, `delete from span where environment_id = $1`, tenant.EnvironmentID)
	harness.Exec(t, `delete from span_rebuild_cursor where environment_id = $1`, tenant.EnvironmentID)
	f.s.SpanRebuild(t, tenant.EnvironmentID)
	harness.Equal(t, "spans rebuilt", countRows(t, "span", tenant), 1)
	harness.Equal(t, "scores after the rebuild", evaluationRows(t, tenant), stored[1:])
	harness.Equal(t, "listed", harness.Only(t, f.listedScores(t, cookie, tenant), "listed").ID, stored[1].ID)
}

// AC7
func (f *ingestSuite) evaluationUnusable(t *testing.T) {
	tenant, cookie := harness.SeedOwnedTenant(t, "eval-unusable")
	for name, valueType := range map[string]string{"remarks": "text", "old_field": "number"} {
		r := harness.API(t, f.s, harness.Credential{Cookie: cookie}, http.MethodPost,
			harness.ProjectsPath+"/"+tenant.ProjectID+"/score-configs", map[string]any{"name": name, "valueType": valueType})
		r.RequireStatus(t, http.StatusOK)
	}
	harness.Exec(t, `update score_config set archived_at = now() where project_id = $1 and name = 'old_field'`, tenant.ProjectID)

	unusable := []any{
		scored("above", 1.5),
		scored("below", -0.5),
		scored("worded", "high"),
		scored("remarks", 0.5),
		scored("old_field", 0.5),
	}
	request := evaluatedRequest(3, append(unusable, scored("usable", 0.5))...)
	harness.AssertLeftOut(t, harness.PostTraces(t, f.s, tenant.Secret, request), "3 evaluation results left out: no usable name or score; 2 evaluation results left out: the score could not be stored")

	harness.Equal(t, "spans stored", countRows(t, "span", tenant), 1)
	harness.Equal(t, "spans listed", len(f.spans(t, cookie, tenant)), 1)
	only := harness.Only(t, evaluationRows(t, tenant), "scores")
	harness.Equal(t, "the usable score", only.Field, "usable")
	// the tally is written in the background: poll the read
	summary := f.awaitIgnoredTotal(t, cookie, tenant, func(total int) bool { return total >= len(unusable) })
	harness.Equal(t, "total", summary.Total, len(unusable))
	harness.Equal(t, "byReason", summary.ByReason,
		map[string]int{"unknown_key": 0, "over_limit": 0, "unusable_evaluation": len(unusable)})
}
