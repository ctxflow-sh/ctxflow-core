//go:build integration

package export

import (
	"net/http"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

const modelKey = "sk-export-4f1c9a7b2d8e6035"

// TestProjectExportScores checks the score fields and scores of the export, as NDJSON and as CSV.
func TestProjectExportScores(t *testing.T) {
	f := &suite{s: harness.StartServer(t)}
	t.Run("writes the score fields and, per environment, the scores with their history and no model key", f.scores)
}

func (f *suite) scores(t *testing.T) {
	tenant, cookie := harness.SeedOwnedTenant(t, "export-scores")
	cred := harness.Credential{Cookie: cookie}
	staging := harness.SeedEnvironment(t, tenant, "staging")
	foreign := harness.SeedTenant(t, "export-scores-other")
	for _, e := range []harness.Tenant{tenant, staging, foreign} {
		for _, value := range []string{"first", awkward} { // the second write replaces the first
			harness.SendScores(t, f.s, e.Secret, harness.ScoreEntry(harness.TraceOf(1), "notes",
				map[string]any{"text": value, "comment": formula, "author": "reader"}))
		}
	}
	harness.SendScores(t, f.s, tenant.Secret, harness.ScoreEntry(harness.TraceOf(2), "rating", map[string]any{"like": true}))
	harness.API(t, f.s, cred, http.MethodPost, harness.ProjectsPath+"/"+tenant.ProjectID+"/llm-connections",
		map[string]any{"name": "judge", "provider": "openai", "apiKey": modelKey}).RequireStatus(t, http.StatusOK)

	body := string(f.get(t, cred, tenant.ProjectID, "").RequireStatus(t, http.StatusOK).Body)
	lines := harness.ParseExportLines(t, body)
	ofType := func(typ string) []harness.ExportLine {
		return harness.Select(lines, func(l harness.ExportLine) bool { return l.Type == typ })
	}
	fields, scores := ofType("score_field"), ofType("score")
	harness.Equal(t, "field names", slices.Sorted(slices.Values(harness.Pluck(fields, func(l harness.ExportLine) string { return l.Name }))),
		[]string{"notes", "rating"})
	harness.Equal(t, "end counts", lines[len(lines)-1].Counts, harness.ExportCounts{ScoreField: 2, Score: 5})
	assertFieldsFirst(t, lines)
	assertScoreLines(t, scores, fields, tenant)
	assertScoreLines(t, scores, fields, staging)
	harness.Equal(t, "score lines", len(scores), 5)
	if strings.Contains(body, foreign.EnvironmentID) || strings.Contains(body, foreign.ProjectID) {
		t.Error("the export holds scores of another organization")
	}
	f.scoresCSV(t, cred, tenant.ProjectID, scores, fields, body)
}

// assertFieldsFirst checks that every score field line comes before the first score line.
func assertFieldsFirst(t *testing.T, lines []harness.ExportLine) {
	t.Helper()
	first := slices.IndexFunc(lines, func(l harness.ExportLine) bool { return l.Type == "score" })
	if first < 0 || slices.ContainsFunc(lines[first:], func(l harness.ExportLine) bool { return l.Type == "score_field" }) {
		t.Errorf("score fields are not before the scores (first score at %d)", first)
	}
}

// assertScoreLines checks that the score lines of an environment are its rows, current and replaced, with their values.
func assertScoreLines(t *testing.T, scores, fields []harness.ExportLine, env harness.Tenant) {
	t.Helper()
	mine := harness.Select(scores, func(l harness.ExportLine) bool { return l.EnvironmentID == env.EnvironmentID })
	rows := harness.ScoreRows(t, env)
	harness.Equal(t, "score lines of "+env.EnvironmentID, len(mine), len(rows))
	for _, r := range rows {
		line := harness.Find(t, mine, "the line of score "+r.ID, func(l harness.ExportLine) bool { return l.ID == r.ID })
		harness.Find(t, fields, "the field of the score", func(l harness.ExportLine) bool { return l.ID == line.FieldID })
		harness.Equal(t, "value of "+r.ID, []any{line.ValueNum, line.ValueText, line.Comment, line.Source, *line.TraceID},
			[]any{r.ValueNum, r.ValueText, r.Comment, r.Source, r.TraceID})
		harness.Equal(t, "replaced mark of "+r.ID, line.SupersededAt != nil, r.SupersededAt != nil)
	}
}

// scoresCSV checks the two CSV tables of the scores against the NDJSON lines.
func (f *suite) scoresCSV(t *testing.T, cred harness.Credential, projectID string, scores, fields []harness.ExportLine, ndjson string) {
	t.Helper()
	bodies := []string{ndjson}
	table := func(typ string) ([]string, [][]string) {
		body := f.get(t, cred, projectID, "?format=csv&type="+typ).RequireStatus(t, http.StatusOK).Body
		bodies = append(bodies, string(body))
		return parseCSV(t, body)
	}
	header, rows := table("scores")
	id, comment, text := column(t, header, "id"), column(t, header, "comment"), column(t, header, "value_text")
	ids := func(list []harness.ExportLine) []string {
		return slices.Sorted(slices.Values(harness.Pluck(list, func(l harness.ExportLine) string { return l.ID })))
	}
	harness.Equal(t, "CSV score ids", slices.Sorted(slices.Values(harness.Pluck(rows, func(r []string) string { return r[id] }))), ids(scores))
	count := func(col int, want string) int {
		return len(harness.Select(rows, func(r []string) bool { return r[col] == want }))
	}
	harness.Equal(t, "formula comments, quoted for spreadsheets", count(comment, "'"+formula), 4)
	harness.Equal(t, "awkward texts", count(text, awkward), 2)

	fieldHeader, fieldRows := table("score_fields")
	fieldID := column(t, fieldHeader, "id")
	harness.Equal(t, "CSV field ids", slices.Sorted(slices.Values(harness.Pluck(fieldRows, func(r []string) string { return r[fieldID] }))), ids(fields))

	for i, body := range append(bodies, string(f.get(t, cred, projectID, "?format=csv&type=events").Body),
		string(f.get(t, cred, projectID, "?format=csv&type=text").Body)) {
		if strings.Contains(body, modelKey) {
			t.Errorf("export %s holds the model key", strconv.Itoa(i))
		}
	}
}
