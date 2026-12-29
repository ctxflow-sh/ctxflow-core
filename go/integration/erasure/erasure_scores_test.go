//go:build integration

package erasure

import (
	"encoding/json"
	"maps"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

// Trace numbers of the score cases.
const (
	scoredUserTrace   = 11 // arrives and names the user
	scoredOtherTrace  = 12 // arrives and names another user
	scoredSharedTrace = 13 // never arrives: scored by the user and by another author
	scoredOnlyTrace   = 14 // never arrives: scored by the user alone
	scoredLateTrace   = 15 // arrives while the request is pending and names the user, scored before
	scoredLinkedTrace = 16 // arrives and names the user: a span link of the first trace points at it
)

// scoreView is what the reads show of the scores of one environment.
type scoreView struct {
	Listed  []harness.Score
	History [][]harness.Score
	Summary []harness.ScoreCount
}

type scoreErasure struct {
	*eraseSuite
	owner       harness.Credential
	user, other string
	// prod, staging and scoresOnly are the environments of the project of the erasure; the last one has no trace.
	prod, staging, scoresOnly harness.Tenant
	// neighbours are another project of the organization and another organization, with the same users and traces.
	neighbours []harness.Tenant
}

// TestEndUserErasureScores checks what the erasure of an end user does with scores and with the annotation queue items
// of their traces.
func TestEndUserErasureScores(t *testing.T) {
	f := startEraseSuite(t, harness.PrivateModels())
	t.Run("hides the scores while pending, brings them back on cancel and deletes them after the grace period", f.scoreErasure)
	t.Run("closes one of two pending requests of a shared conversation, then the other", f.chainedErasures)
	t.Run("deletes the scores of a shared conversation also when the other person was erased before", f.lastOfTheConversation)
	t.Run("accepts a user known only as the author of a score, and no user that nothing names", f.authorOnly)
	t.Run("erases the scores, judge run items and queue items of a user named only under a compatibility key", f.evalsDataUnderCompatKey)
}

func endUserScore(trace int, field, author string, number float64) map[string]any {
	return harness.ScoreEntry(harness.TraceOf(trace), field, map[string]any{"number": number, "author": author})
}

// answered are the attributes of an agent turn of user that also has an answer.
func answered(user, conv string) []harness.KeyValue {
	return append(agentAttributes(user, conv), harness.Attribute("output.value", "answer to "+user))
}

func apiScore(trace int, field, author string, number float64) map[string]any {
	e := endUserScore(trace, field, author, number)
	e["source"] = "api"
	return e
}

func (f *eraseSuite) newScoreErasure(t *testing.T) *scoreErasure {
	t.Helper()
	a := f.w.A
	c := &scoreErasure{
		eraseSuite: f, owner: a.As(harness.RoleOwner), prod: a.Tenant,
		user: f.user("sc-user"), other: f.user("sc-other"),
	}
	c.staging = harness.SeedEnvironment(t, a.Tenant, "sc-staging-"+f.suffix)
	c.scoresOnly = harness.SeedEnvironment(t, a.Tenant, "sc-only-"+f.suffix)
	c.neighbours = []harness.Tenant{harness.SeedProject(t, a.Tenant, "sc-proj-"+f.suffix), f.w.B.Tenant}
	return c
}

// seed ingests the traces and writes the scores, each with a replaced version where the erasure must take both.
func (c *scoreErasure) seed(t *testing.T) {
	t.Helper()
	for _, tenant := range append([]harness.Tenant{c.prod}, c.neighbours...) {
		harness.IngestAll(t, c.s, tenant.Secret,
			c.traceBody("erase-scores", "it.erasure.scores", scoredUserTrace, traceSpan{n: 1, attrs: answered(c.user, "sc-conv")}),
			c.traceBody("erase-scores", "it.erasure.scores", scoredOtherTrace, traceSpan{n: 1, attrs: answered(c.other, "sc-conv-other")}))
		// a span link from a trace of the user to another trace of the same user
		harness.IngestAll(t, c.s, tenant.Secret,
			c.traceBody("erase-scores", "it.erasure.scores", scoredLinkedTrace, traceSpan{n: 1, attrs: agentAttributes(c.user, "sc-conv")}),
			c.linked(scoredUserTrace, scoredLinkedTrace))
	}
	for _, tenant := range append([]harness.Tenant{c.prod}, c.neighbours...) {
		for _, value := range []float64{0.1, 0.9} { // the second write replaces the first
			harness.SendScores(t, c.s, tenant.Secret,
				apiScore(scoredOtherTrace, "quality", c.other, value),
				apiScore(scoredSharedTrace, "quality", c.user, value),
				apiScore(scoredUserTrace, "quality", "", value),
				endUserScore(scoredUserTrace, "rating", c.other, value),
				endUserScore(scoredOtherTrace, "rating", c.user, value),
				endUserScore(scoredOtherTrace, "rating", c.other, value),
				apiScore(scoredOtherTrace, "quality", c.user, value), // source api with the user as author
				endUserScore(scoredSharedTrace, "rating", c.user, value),
				endUserScore(scoredSharedTrace, "rating", c.other, value),
				endUserScore(scoredOnlyTrace, "rating", c.user, value))
		}
	}
	// The other environment of the project: another user's scores stay, the user's own go.
	for _, value := range []float64{0.2, 0.8} {
		harness.SendScores(t, c.s, c.staging.Secret,
			endUserScore(scoredOtherTrace, "rating", c.other, value),
			endUserScore(scoredSharedTrace, "rating", c.user, value))
	}
	harness.SendScores(t, c.s, c.scoresOnly.Secret,
		endUserScore(scoredSharedTrace, "rating", c.user, 0.1),
		apiScore(scoredSharedTrace, "quality", c.user, 0.1),
		endUserScore(scoredSharedTrace, "rating", c.other, 0.1))
	c.judge(t)
	// Scores of a team member and of a judge on the trace of another user stay.
	harness.API(t, c.s, c.owner, http.MethodPost, harness.ProjectsPath+"/"+c.prod.ProjectID+"/environments/"+c.prod.EnvironmentID+"/scores",
		map[string]any{"traceId": harness.TraceOf(scoredOtherTrace), "scores": []any{map[string]any{"field": "quality", "number": 0.6}}}).
		RequireStatus(t, http.StatusOK)
	// SQL on purpose: a run scores one field with one author; this adds a judge score beside every human score.
	harness.Exec(t, `insert into score select (jsonb_populate_record(s, jsonb_build_object('id', gen_random_uuid(), 'source', 'judge',
		'author_key', 'judge-' || $2))).* from score s where s.environment_id = $1 and s.source = 'human'`, c.prod.EnvironmentID, c.suffix)
}

// judge runs the judge over the turns of prod, so that the trace of the user has a run item and a judge score.
func (c *scoreErasure) judge(t *testing.T) {
	t.Helper()
	judge := harness.NewJudge(t, c.s, c.owner, c.prod, harness.NewFakeModel(t, nil))
	run := judge.Launch(t, map[string]any{}, 2)
	harness.Equal(t, "scored turns of the run", judge.Wait(t, run.ID, 2*time.Minute).Scored, 2)
	harness.Find(t, harness.ScoreRows(t, c.prod), "judge score of the trace of the user", func(r harness.ScoreRow) bool {
		return r.Source == "judge" && r.TraceID == harness.TraceOf(scoredUserTrace)
	})
	harness.Equal(t, "run items of the trace of the user",
		traceRows(t, "evaluator_run_item", c.prod.EnvironmentID, harness.TraceOf(scoredUserTrace)), 1)
}

// goes says whether the erasure of the user takes a row of the project.
func (c *scoreErasure) goes(r harness.ScoreRow) bool {
	return r.TraceID == harness.TraceOf(scoredUserTrace) || r.TraceID == harness.TraceOf(scoredLateTrace) || ((r.Source == "end_user" || r.Source == "api") && r.AuthorKey == c.user)
}

// entryError names a refused entry of POST /v1/scores, and refusal is its answer.
type entryError struct {
	Index int `json:"index"`
}

type refusal struct {
	Accepted int          `json:"accepted"`
	Errors   []entryError `json:"errors"`
}

// assertRefused checks that no new score of the user is taken while the request is pending: of either source, on a
// trace of another user as on a trace of the user, also one that would replace a score.
func (c *scoreErasure) assertRefused(t *testing.T) {
	t.Helper()
	before := harness.ScoreRows(t, c.prod)
	entries := []map[string]any{
		apiScore(scoredUserTrace, "late", "", 0.5),
		endUserScore(scoredOtherTrace, "late", c.user, 0.5),
		apiScore(scoredOtherTrace, "late", c.user, 0.5),
		endUserScore(scoredOtherTrace, "rating", c.user, 0.4),
		apiScore(scoredOnlyTrace, "late", c.user, 0.5),
	}
	body, err := json.Marshal(map[string]any{"scores": entries})
	if err != nil {
		t.Fatalf("encode scores: %v", err)
	}
	r := harness.Raw(t, c.s, http.MethodPost, "/v1/scores",
		map[string]string{"Authorization": "Bearer " + c.prod.Secret, "Content-Type": "application/json"}, body)
	got := harness.Decode[refusal](t, r.RequireStatus(t, http.StatusOK))
	refused := harness.Pluck(got.Errors, func(e entryError) int { return e.Index })
	harness.Equal(t, "refused entries of the user", refused, []int{0, 1, 2, 3, 4})
	harness.Equal(t, "accepted entries of the user", got.Accepted, 0)
	harness.Equal(t, "rows after the refusal", harness.ScoreRows(t, c.prod), before)
}

// environments are those of the project of the erasure.
func (c *scoreErasure) environments() []harness.Tenant {
	return []harness.Tenant{c.prod, c.staging, c.scoresOnly}
}

// projectRows is every score row of each environment of the project.
func (c *scoreErasure) projectRows(t *testing.T) [][]harness.ScoreRow {
	t.Helper()
	var out [][]harness.ScoreRow
	for _, tenant := range c.environments() {
		out = append(out, harness.ScoreRows(t, tenant))
	}
	return out
}

// projectViews is what the reads show of each environment of the project.
func (c *scoreErasure) projectViews(t *testing.T) []scoreView {
	t.Helper()
	var out []scoreView
	for _, tenant := range c.environments() {
		out = append(out, c.view(t, c.owner, tenant))
	}
	return out
}

// searchedScores is the scores the lookup of the user counts, per environment that has some.
func (c *scoreErasure) searchedScores(t *testing.T) map[string]int {
	t.Helper()
	found := harness.OKExact[erasureSearch](t, c.act(t, c.owner, c.prod.ProjectID, "search", c.user))
	out := map[string]int{}
	for _, row := range found.Rows {
		if row.Scores != 0 {
			out[row.Environment] = row.Scores
		}
	}
	return out
}

// assertSearch checks that the lookup counts, per environment, the scores of source end_user or api whose author is
// the user, replaced ones included, also in an environment that holds nothing else of the user.
func (c *scoreErasure) assertSearch(t *testing.T) {
	t.Helper()
	want := map[string]int{}
	for _, tenant := range c.environments() {
		name := harness.EnvRowOf(t, tenant.EnvironmentID).Name
		for _, r := range harness.ScoreRows(t, tenant) {
			if (r.Source == "end_user" || r.Source == "api") && r.AuthorKey == c.user {
				want[name]++
			}
		}
	}
	harness.Equal(t, "environments with scores of the user", len(want), 3)
	harness.Equal(t, "scores of the lookup", c.searchedScores(t), want)
}

// view reads the list, the history of every trace and the summary of an environment.
func (c *scoreErasure) view(t *testing.T, cred harness.Credential, tenant harness.Tenant) scoreView {
	t.Helper()
	v := scoreView{Listed: harness.ListScores(t, c.s, cred, tenant), Summary: harness.ScoreSummary(t, c.s, cred, tenant)}
	for _, trace := range []int{scoredUserTrace, scoredOtherTrace, scoredSharedTrace, scoredOnlyTrace, scoredLateTrace} {
		v.History = append(v.History, harness.ScoreHistory(t, c.s, cred, tenant, harness.TraceOf(trace)))
	}
	return v
}

// shown lists the ids of every score a view shows, current or replaced.
func (v scoreView) shown() []string {
	var ids []string
	for _, list := range append(slices.Clone(v.History), v.Listed) {
		ids = append(ids, harness.Pluck(list, func(s harness.Score) string { return s.ID })...)
	}
	slices.Sort(ids)
	return slices.Compact(ids)
}

// kept lists the ids of the rows of the environment that the erasure leaves.
func (c *scoreErasure) kept(t *testing.T, tenant harness.Tenant) []string {
	t.Helper()
	ids := harness.Pluck(harness.Select(harness.ScoreRows(t, tenant), func(r harness.ScoreRow) bool { return !c.goes(r) }),
		func(r harness.ScoreRow) string { return r.ID })
	slices.Sort(ids)
	return ids
}

// assertHidden checks that the reads and the export of the project show exactly what the erasure leaves.
func (c *scoreErasure) assertHidden(t *testing.T) {
	t.Helper()
	var kept []string
	for _, tenant := range c.environments() {
		want := c.kept(t, tenant)
		kept = append(kept, want...)
		v := c.view(t, c.owner, tenant)
		harness.Equal(t, "scores shown", v.shown(), want)
		current := harness.Select(harness.ScoreRows(t, tenant), func(r harness.ScoreRow) bool { return !c.goes(r) && r.SupersededAt == nil })
		counted := 0
		for _, s := range v.Summary {
			counted += s.Count
		}
		harness.Equal(t, "scores counted", counted, len(current))
	}
	exported := harness.Pluck(harness.Select(harness.ExportLines(t, c.s, c.owner, c.prod.ProjectID),
		func(l harness.ExportLine) bool { return l.Type == "score" }), func(l harness.ExportLine) string { return l.ID })
	slices.Sort(exported)
	slices.Sort(kept)
	harness.Equal(t, "scores exported", exported, kept)
	csv := string(harness.Get(t, c.s, c.owner, harness.ProjectsPath+"/"+c.prod.ProjectID+"/export?format=csv&type=scores").
		RequireStatus(t, http.StatusOK).Body)
	for _, tenant := range c.environments() {
		for _, r := range harness.Select(harness.ScoreRows(t, tenant), c.goes) {
			if strings.Contains(csv, r.ID) {
				t.Errorf("the CSV export holds the hidden score %s of trace %s", r.ID, r.TraceID)
			}
		}
	}
}

// neighbourRows is every score row of the neighbours.
func (c *scoreErasure) neighbourRows(t *testing.T) [][]harness.ScoreRow {
	t.Helper()
	var out [][]harness.ScoreRow
	for _, tenant := range c.neighbours {
		out = append(out, harness.ScoreRows(t, tenant))
	}
	return out
}

// linked is one request with a child span of the trace that has a span link to the root of the trace `to`.
func (c *scoreErasure) linked(trace, to int) map[string]any {
	span := c.span(trace, traceSpan{n: 2, parent: 1, name: "linked"})
	span["links"] = []any{map[string]any{"traceId": harness.TraceOf(to), "spanId": harness.SpanOf(to*100 + 1)}}
	return harness.ExportRequest(harness.ExportOptions{Spans: []harness.OTLPSpan{span}})
}

// noRowBeforeErasure names the trace id columns that hold nothing of the user before the erasure is asked, and why.
var noRowBeforeErasure = map[string]string{
	"end_user_erasure_trace.trace_id": "written by the request itself",
}

// assertSeeded checks that every trace id column has a row of the traces of the user before the erasure, so that an
// empty column after it proves something.
func (c *scoreErasure) assertSeeded(t *testing.T, traces ...string) {
	t.Helper()
	columns, held := c.traceColumns(t, traces...)
	empty := harness.Select(columns, func(col string) bool { return !slices.Contains(held, col) })
	harness.Equal(t, "trace id columns without a row of the user", empty, slices.Sorted(maps.Keys(noRowBeforeErasure)))
}

// tracesLeft lists the "table.column" trace id columns that hold one of the traces.
func (c *scoreErasure) tracesLeft(t *testing.T, traces ...string) []string {
	t.Helper()
	_, held := c.traceColumns(t, traces...)
	return held
}

// traceColumns lists every "table.column" trace id column, from the catalogue of the database, and those of them that
// hold one of the traces outside the projects of the neighbours (they use the same trace ids).
func (c *scoreErasure) traceColumns(t *testing.T, traces ...string) (all, held []string) {
	t.Helper()
	type column struct {
		Table  string `db:"table_name"`
		Column string `db:"column_name"`
	}
	columns := harness.Rows[column](t, `select c.table_name, c.column_name from information_schema.columns c
		join information_schema.tables t on t.table_schema = c.table_schema and t.table_name = c.table_name and t.table_type = 'BASE TABLE'
		where c.table_schema = 'public' and c.column_name like '%trace\_id%' order by 1, 2`)
	harness.Find(t, columns, "the score table among them", func(col column) bool { return col.Table == "score" })
	harness.Find(t, columns, "the annotation queue items among them", func(col column) bool { return col.Table == "annotation_queue_item" })
	projects := harness.Pluck(c.neighbours, func(n harness.Tenant) string { return n.ProjectID })
	for _, col := range columns {
		all = append(all, col.Table+"."+col.Column)
		n := harness.One[int](t, `select count(*)::int from "`+col.Table+`" x where x."`+col.Column+`"::text = any($1)
			and not coalesce(to_jsonb(x) ->> 'project_id' = any($2), false)`, traces, projects)
		if n != 0 {
			held = append(held, col.Table+"."+col.Column)
		}
	}
	return all, held
}

// erasureQueues are the annotation queues of a score erasure: one of the environment of the erasure and one of each
// neighbour, each with the trace of the user and the trace of another user.
type erasureQueues struct {
	prod       string
	neighbours []string
}

// seedQueue creates a field for people in the project, a queue of the environment that asks for it and the turns of the
// traces.
func (c *scoreErasure) seedQueue(t *testing.T, cred harness.Credential, tenant harness.Tenant, traces ...int) string {
	t.Helper()
	field := harness.OK[struct {
		ID string `json:"id"`
	}](t, harness.API(t, c.s, cred, http.MethodPost, harness.ProjectsPath+"/"+tenant.ProjectID+"/score-configs",
		map[string]any{"name": "review_" + c.suffix, "valueType": "like"}))
	id := harness.CreateQueue(t, c.s, cred, tenant, "review", field.ID)
	for _, trace := range traces {
		harness.AddToQueue(t, c.s, cred, tenant, id, harness.TraceOf(trace))
	}
	return id
}

// seedQueues makes a member hold the item of the trace of the user, the only one at that time.
func (c *scoreErasure) seedQueues(t *testing.T) erasureQueues {
	t.Helper()
	q := erasureQueues{prod: c.seedQueue(t, c.owner, c.prod, scoredUserTrace)}
	held := harness.NextItem(t, c.s, c.w.A.As(harness.RoleMember), c.prod, q.prod)
	harness.Equal(t, "item held before the erasure", harness.Deref(t, held, "item").TraceID, harness.TraceOf(scoredUserTrace))
	harness.AddToQueue(t, c.s, c.owner, c.prod, q.prod, harness.TraceOf(scoredOtherTrace))
	for i, cred := range []harness.Credential{c.owner, c.w.B.As(harness.RoleOwner)} {
		q.neighbours = append(q.neighbours, c.seedQueue(t, cred, c.neighbours[i], scoredUserTrace, scoredOtherTrace))
	}
	return q
}

// assertNextSkipsUser checks that next never gives the item of the trace of the user while the request is pending: not
// to the person who holds it, and not to another one once no reservation is left.
func (c *scoreErasure) assertNextSkipsUser(t *testing.T, queueID string) {
	t.Helper()
	other := harness.TraceOf(scoredOtherTrace)
	held := harness.NextItem(t, c.s, c.w.A.As(harness.RoleMember), c.prod, queueID)
	harness.Equal(t, "next of the holder of the item of the user", harness.Deref(t, held, "item").TraceID, other)
	harness.EndReservations(t, queueID)
	taken := harness.NextItem(t, c.s, c.w.A.As(harness.RoleAdmin), c.prod, queueID)
	harness.Equal(t, "next of another person", harness.Deref(t, taken, "item").TraceID, other)
	harness.Equal(t, "next with only the item of the user free", harness.NextItem(t, c.s, c.owner, c.prod, queueID), nil)
}

// assertQueuesAfter checks that no item of the traces of the user is left and that the neighbours keep theirs.
func (c *scoreErasure) assertQueuesAfter(t *testing.T, q erasureQueues) {
	t.Helper()
	harness.Equal(t, "queued traces after the erasure", harness.QueuedTraces(t, q.prod), []string{harness.TraceOf(scoredOtherTrace)})
	for _, id := range q.neighbours {
		harness.Equal(t, "queued traces of a neighbour", harness.QueuedTraces(t, id),
			[]string{harness.TraceOf(scoredUserTrace), harness.TraceOf(scoredOtherTrace)})
	}
}

func (f *eraseSuite) scoreErasure(t *testing.T) {
	c := f.newScoreErasure(t)
	c.seed(t)
	queues := c.seedQueues(t)
	rows := c.projectRows(t)
	views := c.projectViews(t)
	neighbours := c.neighbourRows(t)
	bOwner := f.w.B.As(harness.RoleOwner)
	bView := c.view(t, bOwner, f.w.B.Tenant)
	// every row is shown before the erasure, so the hiding below is not vacuous
	harness.Equal(t, "shown before", len(views[0].shown())+len(views[1].shown())+len(views[2].shown()),
		len(rows[0])+len(rows[1])+len(rows[2]))
	c.assertSearch(t)
	c.assertSeeded(t, harness.TraceOf(scoredUserTrace), harness.TraceOf(scoredOnlyTrace), harness.TraceOf(scoredLinkedTrace))

	c.act(t, c.owner, c.prod.ProjectID, "erase", c.user).RequireStatus(t, http.StatusOK)
	c.assertHidden(t)
	c.assertRefused(t)
	c.assertNextSkipsUser(t, queues.prod)
	harness.Equal(t, "scores of the lookup while pending", c.searchedScores(t), map[string]int{})
	second := c.neighbours[0]
	secondView := c.view(t, c.owner, second)
	harness.Equal(t, "second project of the organization while pending", len(secondView.shown()), len(harness.ScoreRows(t, second)))
	harness.Equal(t, "its export while pending", len(harness.Select(harness.ExportLines(t, c.s, c.owner, second.ProjectID),
		func(l harness.ExportLine) bool { return l.Type == "score" })), len(harness.ScoreRows(t, second)))
	harness.Equal(t, "rows while pending", c.projectRows(t), rows)
	harness.Equal(t, "other organization while pending", c.view(t, bOwner, f.w.B.Tenant), bView)

	c.act(t, c.owner, c.prod.ProjectID, "erase/cancel", c.user).RequireStatus(t, http.StatusOK)
	harness.Equal(t, "reads after the cancel", c.projectViews(t), views)
	harness.Equal(t, "rows after the cancel", c.projectRows(t), rows)

	c.eraseForGood(t)
	c.assertQueuesAfter(t, queues)
	harness.Equal(t, "neighbours", c.neighbourRows(t), neighbours)
	harness.Equal(t, "other organization", c.view(t, bOwner, f.w.B.Tenant), bView)
}

// eraseForGood erases again, sends scores while the request is pending, passes the grace period and checks what is left.
func (c *scoreErasure) eraseForGood(t *testing.T) {
	t.Helper()
	c.act(t, c.owner, c.prod.ProjectID, "erase", c.user).RequireStatus(t, http.StatusOK)
	c.assertRefused(t)
	// a late arrival: a score on a trace that only then arrives and names the user
	harness.SendScores(t, c.s, c.prod.Secret, apiScore(scoredLateTrace, "late", "", 0.5))
	harness.IngestAll(t, c.s, c.prod.Secret,
		c.traceBody("erase-scores", "it.erasure.scores", scoredLateTrace, traceSpan{n: 1, attrs: answered(c.user, "sc-conv")}))
	c.assertHidden(t)

	going, staying := 0, map[string][]harness.ScoreRow{}
	for _, tenant := range c.environments() {
		for _, r := range harness.ScoreRows(t, tenant) {
			if c.goes(r) {
				going++
			} else {
				staying[tenant.EnvironmentID] = append(staying[tenant.EnvironmentID], r)
			}
		}
	}
	ageErasures(t, c.prod.TenantID, c.user)
	harness.RunTaskUntil(t, c.s, harness.TaskPurgeSweep, func() bool { return erasuresDone(t, c.prod.TenantID) >= 1 }, 0)

	for _, tenant := range c.environments() {
		harness.Equal(t, "rows left", harness.ScoreRows(t, tenant), staying[tenant.EnvironmentID])
	}
	harness.Equal(t, "tables that still hold a trace of the user",
		c.tracesLeft(t, harness.TraceOf(scoredUserTrace), harness.TraceOf(scoredOnlyTrace), harness.TraceOf(scoredLateTrace),
			harness.TraceOf(scoredLinkedTrace)), []string(nil))
	c.assertAcceptedAgain(t, c.prod, c.user)
	harness.Equal(t, "scores in the counts of the request", harness.One[int](t,
		`select coalesce((counts ->> 'scores')::int, -1) from end_user_erasure where tenant_id = $1 and status = 'done'`, c.prod.TenantID), going)
}

// assertAcceptedAgain checks that, once the erasure is done, new scores by the author are taken and shown.
func (c *scoreErasure) assertAcceptedAgain(t *testing.T, tenant harness.Tenant, user string) {
	t.Helper()
	before := len(harness.ListScores(t, c.s, c.owner, tenant))
	harness.SendScores(t, c.s, tenant.Secret,
		endUserScore(scoredOtherTrace, "after", user, 0.5),
		apiScore(scoredOtherTrace, "after", user, 0.5))
	harness.Equal(t, "listed after the erasure", len(harness.ListScores(t, c.s, c.owner, tenant)), before+2)
}

func (f *eraseSuite) authorOnly(t *testing.T) {
	tenant, cookie := harness.SeedOwnedTenant(t, "sc-author-only")
	cred := harness.Credential{Cookie: cookie}
	user := f.user("author-only")
	harness.SendScores(t, f.s, tenant.Secret, endUserScore(21, "rating", user, 1))
	harness.SendScores(t, f.s, tenant.Secret, endUserScore(21, "rating", user, 0))
	byAPI := f.user("author-api")
	harness.SendScores(t, f.s, tenant.Secret, apiScore(22, "quality", byAPI, 1))

	harness.AssertDefined(t, f.act(t, cred, tenant.ProjectID, "erase", f.user("nobody")), http.StatusNotFound, "NOT_FOUND")

	f.act(t, cred, tenant.ProjectID, "erase", user).RequireStatus(t, http.StatusOK)
	f.act(t, cred, tenant.ProjectID, "erase", byAPI).RequireStatus(t, http.StatusOK)
	harness.Equal(t, "listed while pending", len(harness.ListScores(t, f.s, cred, tenant)), 0)
	harness.Equal(t, "rows while pending", len(harness.ScoreRows(t, tenant)), 3)
	ageErasures(t, tenant.TenantID, "")
	harness.RunTaskUntil(t, f.s, harness.TaskPurgeSweep, func() bool { return erasuresDone(t, tenant.TenantID) == 2 }, 0)
	harness.Equal(t, "rows", len(harness.ScoreRows(t, tenant)), 0)
	harness.SendScores(t, f.s, tenant.Secret, endUserScore(21, "rating", user, 1), apiScore(22, "quality", byAPI, 1))
	harness.Equal(t, "listed after the erasure", len(harness.ListScores(t, f.s, cred, tenant)), 2)
}

// Turns of the shared conversation cases: the first two share one conversation.
const (
	sharedTurnOfUser  = 41
	sharedTurnOfOther = 42
	ownTurnOfUser     = 43
	ownTurnOfOther    = 44
)

type sharedConversation struct {
	*eraseSuite
	tenant               harness.Tenant
	cred                 harness.Credential
	user, other          string
	shared, mine, theirs string // conversation refs
}

func (c *sharedConversation) scoresRoute() string {
	return harness.ProjectsPath + "/" + c.tenant.ProjectID + "/environments/" + c.tenant.EnvironmentID + "/scores"
}

// score writes a like and then its correction, so that each target has a history.
func (c *sharedConversation) score(t *testing.T, key, target, field string) {
	t.Helper()
	for _, like := range []bool{true, false} {
		harness.API(t, c.s, c.cred, http.MethodPost, c.scoresRoute(), map[string]any{
			key: target, "scores": []any{map[string]any{"field": field, "like": like}},
		}).RequireStatus(t, http.StatusOK)
	}
}

func (f *eraseSuite) newSharedConversation(t *testing.T) *sharedConversation {
	t.Helper()
	tenant, cookie := harness.SeedOwnedTenant(t, "sc-shared")
	c := &sharedConversation{
		eraseSuite: f, tenant: tenant, cred: harness.Credential{Cookie: cookie},
		user: f.user("shared-user"), other: f.user("shared-other"),
	}
	for name, appliesTo := range map[string]string{"good": "answer", "solved": "conversation"} {
		harness.API(t, f.s, c.cred, http.MethodPost, harness.ProjectsPath+"/"+tenant.ProjectID+"/score-configs",
			map[string]any{"name": name, "valueType": "like", "appliesTo": appliesTo}).RequireStatus(t, http.StatusOK)
	}
	for _, turn := range []struct {
		n             int
		session, user string
	}{
		{sharedTurnOfUser, "both", c.user},
		{sharedTurnOfOther, "both", c.other},
		{ownTurnOfUser, "of-user", c.user},
		{ownTurnOfOther, "of-other", c.other},
	} {
		harness.IngestOK(t, f.s, tenant.Secret, harness.ConversationTurn(turn.n, turn.session, turn.user))
		c.score(t, "traceId", harness.TraceOf(turn.n), "good")
	}
	c.shared = harness.ConversationRefOf(t, f.s, c.cred, tenant, "both", 2)
	c.mine = harness.ConversationRefOf(t, f.s, c.cred, tenant, "of-user", 1)
	c.theirs = harness.ConversationRefOf(t, f.s, c.cred, tenant, "of-other", 1)
	for _, ref := range []string{c.shared, c.mine, c.theirs} {
		c.score(t, "conversationRef", ref, "solved")
	}
	return c
}

// targets counts the score rows of the environment by the trace or the conversation they point to.
func (c *sharedConversation) targets(t *testing.T) map[string]int {
	t.Helper()
	out := map[string]int{}
	for _, r := range harness.ScoreRows(t, c.tenant) {
		out[r.TraceID+r.ConversationRef]++
	}
	return out
}

// assertLeft checks the score rows, the list and the export: two versions of each target and nothing else.
func (c *sharedConversation) assertLeft(t *testing.T, targets ...string) {
	t.Helper()
	want := map[string]int{}
	for _, target := range targets {
		want[target] = 2
	}
	harness.Equal(t, "score rows by target", c.targets(t), want)
	listed := map[string]int{}
	for _, s := range harness.ListScores(t, c.s, c.cred, c.tenant) {
		if s.ConversationRef != nil {
			listed[*s.ConversationRef]++
		} else {
			listed[s.TraceID]++
		}
	}
	exported := map[string]int{}
	for _, l := range harness.ExportLines(t, c.s, c.cred, c.tenant.ProjectID) {
		if l.Type != "score" {
			continue
		}
		if l.ConversationRef != nil && *l.ConversationRef != "" {
			exported[*l.ConversationRef]++
		} else {
			exported[harness.Deref(t, l.TraceID, "trace_id of a score of an answer")]++
		}
	}
	harness.Equal(t, "export by target", exported, want)
	for target := range want {
		want[target] = 1 // the list shows the current one
	}
	harness.Equal(t, "listed by target", listed, want)
}

// close passes the grace period of the pending request of the user and runs the sweep until done requests are closed.
func (c *sharedConversation) close(t *testing.T, user string, done int) {
	t.Helper()
	ageErasures(t, c.tenant.TenantID, user)
	harness.RunTaskUntil(t, c.s, harness.TaskPurgeSweep, func() bool { return erasuresDone(t, c.tenant.TenantID) == done }, 0)
}

// answersOfOther are the turns of the other person, and everything is every target the case scores.
func (c *sharedConversation) answersOfOther() []string {
	return []string{harness.TraceOf(sharedTurnOfOther), harness.TraceOf(ownTurnOfOther)}
}

func (c *sharedConversation) everything() []string {
	return append([]string{harness.TraceOf(sharedTurnOfUser), harness.TraceOf(ownTurnOfUser), c.shared, c.mine, c.theirs},
		c.answersOfOther()...)
}

// assertGone checks that the reads of the scores show nothing on the targets.
func (c *sharedConversation) assertGone(t *testing.T, targets ...string) {
	t.Helper()
	for _, s := range harness.ListScores(t, c.s, c.cred, c.tenant) {
		target := s.TraceID
		if s.ConversationRef != nil {
			target = *s.ConversationRef
		}
		harness.AssertLacks(t, "gone targets", targets, target)
	}
}

// assertNothingLeft checks that no score is stored or listed.
func (c *sharedConversation) assertNothingLeft(t *testing.T) {
	t.Helper()
	harness.Equal(t, "score rows", len(harness.ScoreRows(t, c.tenant)), 0)
	harness.Equal(t, "listed", len(harness.ListScores(t, c.s, c.cred, c.tenant)), 0)
}

// At the close of a request, the scores of every conversation where the user took part are deleted, also when the
// conversation stays alive because of another person; the scores of the answers of the other person stay, and the audit
// of the request is complete. Both people of one conversation may have a request pending at the same time.
func (f *eraseSuite) chainedErasures(t *testing.T) {
	c := f.newSharedConversation(t)
	rows := harness.ScoreRows(t, c.tenant)
	c.assertLeft(t, c.everything()...)

	// a cancelled request deletes nothing, also after a sweep
	c.act(t, c.cred, c.tenant.ProjectID, "erase", c.user).RequireStatus(t, http.StatusOK)
	c.act(t, c.cred, c.tenant.ProjectID, "erase/cancel", c.user).RequireStatus(t, http.StatusOK)
	harness.RunTask[sweepResult](t, c.s, harness.TaskPurgeSweep)
	harness.Equal(t, "rows after the cancel", harness.ScoreRows(t, c.tenant), rows)
	c.assertLeft(t, c.everything()...)

	c.act(t, c.cred, c.tenant.ProjectID, "erase", c.user).RequireStatus(t, http.StatusOK)
	c.act(t, c.cred, c.tenant.ProjectID, "erase", c.other).RequireStatus(t, http.StatusOK)
	harness.Equal(t, "rows while both are pending", harness.ScoreRows(t, c.tenant), rows)

	// the first request closes while the second is pending
	c.close(t, c.user, 1)
	left := map[string]int{c.theirs: 2}
	for _, target := range c.answersOfOther() {
		left[target] = 2
	}
	harness.Equal(t, "score rows by target after the first close", c.targets(t), left)
	c.assertGone(t, harness.TraceOf(sharedTurnOfUser), harness.TraceOf(ownTurnOfUser), c.shared, c.mine)
	c.assertAudit(t, 8) // two versions of two answers and of two conversations

	c.close(t, c.other, 2)
	c.assertNothingLeft(t)
	c.assertAudit(t, 8, 6)
}

// The other person is erased first, so at the close of the user nobody else of the conversation is left.
func (f *eraseSuite) lastOfTheConversation(t *testing.T) {
	c := f.newSharedConversation(t)
	c.act(t, c.cred, c.tenant.ProjectID, "erase", c.other).RequireStatus(t, http.StatusOK)
	c.close(t, c.other, 1)
	mine := []string{harness.TraceOf(sharedTurnOfUser), harness.TraceOf(ownTurnOfUser), c.mine}
	c.assertLeft(t, mine...)
	c.assertAudit(t, 8)

	// the conversation is alive because of the user, and is scored again
	c.score(t, "conversationRef", c.shared, "solved")
	c.assertLeft(t, append([]string{c.shared}, mine...)...)
	c.act(t, c.cred, c.tenant.ProjectID, "erase", c.user).RequireStatus(t, http.StatusOK)
	c.close(t, c.user, 2)
	c.assertNothingLeft(t)
	c.assertAudit(t, 8, 8)
}

// assertAudit checks the audits of the closed requests, oldest first: complete, with the number of score rows that went.
func (c *sharedConversation) assertAudit(t *testing.T, scores ...int) {
	t.Helper()
	type audit struct {
		Complete bool `db:"complete"`
		Scores   int  `db:"scores"`
	}
	got := harness.Rows[audit](t, `select complete, coalesce((row_counts ->> 'scores')::int, -1) as scores
		from purge_audit where tenant_id = $1 and scope = 'end_user' and event = 'purged' order by purged_at`, c.tenant.TenantID)
	want := make([]audit, len(scores))
	for i, n := range scores {
		want[i] = audit{true, n}
	}
	harness.Equal(t, "audits", got, want)
}

// evalsDataUnderCompatKey checks that the erasure of a user whose traces name them only under a key of the compatibility
// table (the Vercel AI SDK metadata userId) takes the Evals data of those traces: scores, judge run items and annotation
// queue items. Another user's data stays.
func (f *eraseSuite) evalsDataUnderCompatKey(t *testing.T) {
	const key = "ai.telemetry.metadata.userId"
	const mine, theirs = 31, 32
	tenant, cookie := harness.SeedOwnedTenant(t, "sc-compat-key")
	cred := harness.Credential{Cookie: cookie}
	user, other := f.user("compat-key"), f.user("compat-key-other")
	turn := func(u string) []harness.KeyValue {
		return []harness.KeyValue{
			harness.Attribute("openinference.span.kind", "AGENT"), harness.Attribute(key, u), harness.Attribute("session.id", "conv-"+u),
			harness.Attribute("input.value", "private text of "+u), harness.Attribute("output.value", "answer to "+u),
		}
	}
	harness.IngestAll(t, f.s, tenant.Secret,
		f.traceBody("erase-compat", "it.erasure.compat", mine, traceSpan{n: 1, attrs: turn(user)}),
		f.traceBody("erase-compat", "it.erasure.compat", theirs, traceSpan{n: 1, attrs: turn(other)}))
	harness.SendScores(t, f.s, tenant.Secret, apiScore(mine, "quality", "", 0.7), apiScore(theirs, "quality", "", 0.3))
	judge := harness.NewJudge(t, f.s, cred, tenant, harness.NewFakeModel(t, nil))
	run := judge.Launch(t, map[string]any{}, 2)
	harness.Equal(t, "scored turns of the run", judge.Wait(t, run.ID, 2*time.Minute).Scored, 2)
	c := &scoreErasure{eraseSuite: f, owner: cred}
	queue := c.seedQueue(t, cred, tenant, mine, theirs)

	// seeded: the user is found, and every kind of Evals data holds a row of their trace
	harness.Equal(t, "traces found under the key", f.searchRow(t, cred, tenant.ProjectID, user).Traces, 1)
	mineID, theirID := harness.TraceOf(mine), harness.TraceOf(theirs)
	count := func(table, trace string) int { return traceRows(t, table, tenant.EnvironmentID, trace) }
	for _, table := range []string{"score", "evaluator_run_item", "annotation_queue_item"} {
		if count(table, mineID) == 0 || count(table, theirID) == 0 {
			t.Fatalf("%s holds no row of both traces before the erasure: the case would prove nothing", table)
		}
	}
	theirScores, theirItems := count("score", theirID), count("evaluator_run_item", theirID)

	f.act(t, cred, tenant.ProjectID, "erase", user).RequireStatus(t, http.StatusOK)
	// pending: the reads already hide the trace of the user
	harness.AssertLacks(t, "traces while pending", f.traces(t, cred, tenant), mineID)
	ageErasures(t, tenant.TenantID, user)
	harness.RunTaskUntil(t, f.s, harness.TaskPurgeSweep, func() bool { return erasuresDone(t, tenant.TenantID) == 1 }, 0)

	for _, table := range []string{"score", "evaluator_run_item", "annotation_queue_item"} {
		harness.Equal(t, table+" rows of the user after the erasure", count(table, mineID), 0)
	}
	harness.Equal(t, "scores of the other user", count("score", theirID), theirScores)
	harness.Equal(t, "judge run items of the other user", count("evaluator_run_item", theirID), theirItems)
	harness.Equal(t, "queued traces", harness.QueuedTraces(t, queue), []string{theirID})
	harness.Equal(t, "tables that mention the user", harness.TablesMentioning(t, user), []string(nil))
	// read back
	harness.Equal(t, "traces", f.traces(t, cred, tenant), []string{theirID})
	for _, sc := range harness.ListScores(t, f.s, cred, tenant) {
		if sc.TraceID == mineID {
			t.Errorf("the score list shows the score %s of the erased trace", sc.ID)
		}
	}
}
