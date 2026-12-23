//go:build integration

package evals

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

// score is a score as the API returns it.
type score struct {
	ID      string `json:"id"`
	TraceID string `json:"traceId"`
	// ConversationRef is set, and TraceID empty, for a score of a whole conversation.
	ConversationRef *string  `json:"conversationRef"`
	SpanID          *string  `json:"spanId"`
	ItemRef         *string  `json:"itemRef"`
	FieldID         string   `json:"fieldId"`
	Field           string   `json:"field"`
	ValueType       string   `json:"valueType"`
	Number          *float64 `json:"number"`
	Like            *bool    `json:"like"`
	Text            *string  `json:"text"`
	Comment         *string  `json:"comment"`
	TextExpired     bool     `json:"textExpired"`
	Source          string   `json:"source"`
	Author          string   `json:"author"`
	AuthorName      *string  `json:"authorName"`
	CreatedAt       string   `json:"createdAt"`
	SupersededAt    *string  `json:"supersededAt"`
}

type written struct {
	Scores         []score `json:"scores"`
	CommentDropped bool    `json:"commentDropped"`
}

type window struct {
	From *string `json:"from"`
	To   string  `json:"to"`
}

type summary struct {
	Items  []fieldSummary `json:"items"`
	Window window         `json:"window"`
}

type fieldSummary struct {
	FieldID   string     `json:"fieldId"`
	Field     string     `json:"field"`
	ValueType string     `json:"valueType"`
	AppliesTo string     `json:"appliesTo"`
	Archived  bool       `json:"archived"`
	Source    string     `json:"source"`
	Count     int        `json:"count"`
	Average   *float64   `json:"average"`
	Days      []scoreDay `json:"days"`
}

type scoreDay struct {
	Day     string   `json:"day"`
	Count   int      `json:"count"`
	Average *float64 `json:"average"`
}

// scoreRow is a row of the score table.
type scoreRow struct {
	ID        string `db:"id"`
	TenantID  string `db:"tenant_id"`
	ProjectID string `db:"project_id"`
	ConfigID  string `db:"config_id"`
	TraceID   string `db:"trace_id"`
	// ConversationRef is set, and TraceID empty, for a score of a whole conversation.
	ConversationRef string     `db:"conversation_ref"`
	SpanID          string     `db:"span_id"`
	ItemRef         string     `db:"item_ref"`
	ValueNum        *float64   `db:"value_num"`
	ValueText       *string    `db:"value_text"`
	Source          string     `db:"source"`
	AuthorKey       string     `db:"author_key"`
	Comment         *string    `db:"comment"`
	CreatedAt       time.Time  `db:"created_at"`
	SupersededAt    *time.Time `db:"superseded_at"`
}

// target is the environment a case writes its scores in.
type target struct{ project, env string }

func (g target) route() string {
	return harness.ProjectsPath + "/" + g.project + "/environments/" + g.env + "/scores"
}

type scoreSuite struct{ *suite }

func TestScores(t *testing.T) {
	s := harness.StartServer(t)
	f := &scoreSuite{&suite{s: s, w: harness.SeedWorld(t, s)}}
	t.Run("two people score one field and turn: two current scores", f.twoAuthors)
	t.Run("the same score sent again changes nothing", f.repeat)
	t.Run("a correction keeps the replaced score in the history", f.correction)
	t.Run("concurrent corrections of one author leave one current score", f.concurrentCorrections)
	t.Run("a refused score writes nothing, also inside a batch", f.refusedValues)
	t.Run("a viewer reads and cannot write", f.viewer)
	t.Run("a member deletes their own score, an admin or owner any", f.deletes)
	t.Run("another organization, project or environment never sees or changes a score", f.scoreIsolation)
	t.Run("a trace with a pending erasure is not listed or counted until cancelled", f.pendingErasure)
	t.Run("averages and counts are those of the current scores", f.summaries)
	t.Run("the score of a whole conversation is written, corrected and read with its history", f.conversationScore)
}

// newTarget creates a project through the API, so it has the default fields, and returns its environment.
func (f *scoreSuite) newTarget(t *testing.T, name string) target {
	t.Helper()
	p := f.newProject(t, name)
	return target{p, harness.First(t, harness.EnvRowsOf(t, p), "environment of the project").ID}
}

func (f *scoreSuite) cred(t *testing.T, name string) harness.Credential {
	t.Helper()
	return harness.CredentialNamed(t, f.w.A, name)
}

// body is a write on the whole trace n.
func body(n int, scores ...map[string]any) map[string]any {
	return map[string]any{"traceId": harness.TraceOf(n), "scores": scores}
}

func number(field string, v float64) map[string]any {
	return map[string]any{"field": field, "number": v}
}

func like(v bool) map[string]any { return map[string]any{"field": "rating", "like": v} }

func (f *scoreSuite) write(t *testing.T, cred harness.Credential, g target, b map[string]any) []score {
	t.Helper()
	got := harness.OKExact[written](t, harness.API(t, f.s, cred, http.MethodPost, g.route(), b))
	harness.Equal(t, "commentDropped", got.CommentDropped, false)
	return got.Scores
}

func (f *scoreSuite) one(t *testing.T, cred harness.Credential, g target, b map[string]any) score {
	t.Helper()
	return harness.Only(t, f.write(t, cred, g, b), "written scores")
}

func (f *scoreSuite) scores(t *testing.T, cred harness.Credential, g target, query string) []score {
	t.Helper()
	if query == "" {
		query = "?limit=100"
	}
	// a page can hold fewer items than the limit: the list ends at a null cursor
	return append([]score{}, harness.Paged[score](t, f.s, cred, g.route()+query)...)
}

func (f *scoreSuite) summary(t *testing.T, cred harness.Credential, g target) []fieldSummary {
	t.Helper()
	return harness.OKExact[summary](t, harness.API(t, f.s, cred, http.MethodGet, g.route()+"/summary", nil)).Items
}

func (f *scoreSuite) remove(t *testing.T, cred harness.Credential, g target, id string) harness.Resp {
	t.Helper()
	return harness.API(t, f.s, cred, http.MethodDelete, g.route()+"/"+id, nil)
}

func scoreRows(t *testing.T, env string) []scoreRow {
	t.Helper()
	return harness.Rows[scoreRow](t, `select id, tenant_id, project_id, config_id, coalesce(trace_id, '') as trace_id,
		coalesce(conversation_ref, '') as conversation_ref, span_id, item_ref, value_num,
		value_text, source, author_key, comment, created_at, superseded_at from score
		where environment_id = $1 order by created_at, id`, env)
}

func current(rows []scoreRow) []scoreRow {
	return harness.Select(rows, func(r scoreRow) bool { return r.SupersededAt == nil })
}

func scoreID(s score) string { return s.ID }

func rowID(r scoreRow) string { return r.ID }

func indexed(scores []score) map[string]score {
	out := map[string]score{}
	for _, s := range scores {
		out[s.ID] = s
	}
	return out
}

// AC1
func (f *scoreSuite) twoAuthors(t *testing.T) {
	g := f.newTarget(t, "Two authors")
	b := body(1, like(true))
	b["spanId"] = harness.SpanOf(1)
	mine := f.one(t, f.owner(), g, b)
	b["scores"] = []map[string]any{like(false)}
	theirs := f.one(t, f.cred(t, "cookie:member"), g, b)

	for _, c := range []struct {
		got   score
		role  harness.Role
		like  bool
		value float64
	}{{mine, harness.RoleOwner, true, 1}, {theirs, harness.RoleMember, false, 0}} {
		author := f.w.A.UserIDs[c.role]
		harness.Equal(t, "source and author", [2]string{c.got.Source, c.got.Author}, [2]string{"human", author})
		harness.Equal(t, "like", c.got.Like, &c.like)
		harness.Equal(t, "conversationRef of a score of an answer", c.got.ConversationRef, nil)
		harness.Equal(t, "span", harness.Deref(t, c.got.SpanID, "spanId"), harness.SpanOf(1))
		harness.Equal(t, "supersededAt", c.got.SupersededAt, nil)
		r := harness.Find(t, scoreRows(t, g.env), "row", func(r scoreRow) bool { return r.ID == c.got.ID })
		harness.Equal(t, "row owner", [4]string{r.TenantID, r.ProjectID, r.Source, r.AuthorKey},
			[4]string{f.w.A.Tenant.TenantID, g.project, "human", author})
		harness.Equal(t, "row target", [3]string{r.TraceID, r.SpanID, r.ItemRef}, [3]string{harness.TraceOf(1), harness.SpanOf(1), ""})
		harness.Equal(t, "row value", r.ValueNum, &c.value)
		harness.Equal(t, "row current", r.SupersededAt, nil)
	}
	// a named member is shown by their display name
	name := harness.One[string](t, `select name from "user" where id = $1`, mine.Author)
	if name == "" || strings.Contains(name, "@") {
		t.Fatalf("the seeded owner has no display name to assert: %q", name)
	}
	harness.Equal(t, "authorName", mine.AuthorName, &name)
	harness.Equal(t, "rows", len(scoreRows(t, g.env)), 2)
	listed := f.scores(t, f.owner(), g, "")
	harness.Equal(t, "listed", len(listed), 2)
	harness.Equal(t, "read back of the first", indexed(listed)[mine.ID], mine)
	harness.Equal(t, "read back of the second", indexed(listed)[theirs.ID], theirs)
	harness.Equal(t, "by author", f.scores(t, f.owner(), g, "?author="+theirs.Author), []score{theirs})
}

// AC2
func (f *scoreSuite) repeat(t *testing.T) {
	g := f.newTarget(t, "Repeat")
	for _, name := range []string{"cookie:owner", "service-key:admin"} {
		t.Run(name, func(t *testing.T) {
			b := body(2, map[string]any{"field": "correctness", "number": 0.4, "comment": "half"}, map[string]any{"field": "notes", "text": "checked"})
			first := f.write(t, f.cred(t, name), g, b)
			rows, before := scoreRows(t, g.env), harness.SnapshotTenant(t, f.w.A.Tenant.TenantID)
			harness.Equal(t, "answer of the repeat", f.write(t, f.cred(t, name), g, b), first)
			harness.Equal(t, "rows", scoreRows(t, g.env), rows)
			harness.AssertUnchanged(t, f.w.A.Tenant.TenantID, before)
		})
	}
	harness.Equal(t, "rows of both authors", len(scoreRows(t, g.env)), 4)
}

// AC3
func (f *scoreSuite) correction(t *testing.T) {
	g := f.newTarget(t, "Correction")
	old := f.one(t, f.owner(), g, body(3, number("correctness", 0.2)))
	fixed := f.one(t, f.owner(), g, body(3, map[string]any{"field": "correctness", "number": 0.9, "comment": "read again"}))
	harness.Equal(t, "corrected value", harness.Deref(t, fixed.Number, "number"), 0.9)
	harness.Equal(t, "comment", harness.Deref(t, fixed.Comment, "comment"), "read again")

	rows := scoreRows(t, g.env)
	harness.Equal(t, "rows", len(rows), 2)
	harness.Equal(t, "current row", harness.Only(t, current(rows), "current rows").ID, fixed.ID)
	replaced := harness.Only(t, harness.Select(rows, func(r scoreRow) bool { return r.SupersededAt != nil }), "superseded rows")
	harness.Equal(t, "superseded value", harness.Deref(t, replaced.ValueNum, "value_num"), 0.2)

	harness.Equal(t, "current list", f.scores(t, f.owner(), g, "?traceId="+harness.TraceOf(3)), []score{fixed})
	history := f.scores(t, f.owner(), g, "?includeHistory=true&traceId="+harness.TraceOf(3))
	harness.Equal(t, "history size", len(history), 2)
	harness.Equal(t, "current in the history", indexed(history)[fixed.ID], fixed)
	was := indexed(history)[replaced.ID]
	harness.Equal(t, "replaced author and time", [2]string{was.Author, was.CreatedAt}, [2]string{old.Author, old.CreatedAt})
	harness.Equal(t, "replaced value", harness.Deref(t, was.Number, "number"), 0.2)
	harness.ParseTime(t, harness.Deref(t, was.SupersededAt, "supersededAt"))

	r := harness.API(t, f.s, f.owner(), http.MethodGet, g.route()+"?includeHistory=true", nil)
	harness.AssertCode(t, r, http.StatusBadRequest, "VALIDATION")
}

// AC4: several rounds, each on its own trace, so that the requests overlap in some of them.
func (f *scoreSuite) concurrentCorrections(t *testing.T) {
	g := f.newTarget(t, "Concurrent scores")
	for round := range 12 {
		trace := 100 + round
		if round%2 == 0 {
			f.one(t, f.owner(), g, body(trace, number("correctness", 0)))
		}
		var bodies []any
		for _, v := range []float64{0.1, 0.2, 0.3, 0.4, 0.5, 0.6} {
			bodies = append(bodies, body(trace, number("correctness", v)))
		}
		answers := harness.APIConcurrently(t, f.s, f.owner(), http.MethodPost, g.route(), bodies)
		f.assertOneCurrent(t, g, harness.TraceOf(trace), answers)
	}
}

func (f *scoreSuite) assertOneCurrent(t *testing.T, g target, traceID string, answers []harness.Resp) {
	t.Helper()
	var accepted []string
	for _, r := range answers {
		if r.Status >= http.StatusInternalServerError {
			t.Fatalf("status %d: %s", r.Status, r.Body)
		}
		if r.Status == http.StatusOK {
			accepted = append(accepted, harness.Only(t, harness.OK[written](t, r).Scores, "scores").ID)
		}
	}
	rows := harness.Select(scoreRows(t, g.env), func(r scoreRow) bool { return r.TraceID == traceID })
	now := harness.Only(t, current(rows), "current rows of "+traceID)
	harness.AssertHas(t, "accepted writes", accepted, now.ID)
	listed := f.scores(t, f.owner(), g, "?traceId="+traceID)
	harness.Equal(t, "read back", harness.Pluck(listed, scoreID), []string{now.ID})
}

// AC5
func (f *scoreSuite) refusedValues(t *testing.T) {
	g := f.newTarget(t, "Refused scores")
	gone := f.create(t, f.owner(), g.project, map[string]any{"name": "old_field", "valueType": "number"})
	f.act(t, f.owner(), g.project, gone.ID, "archive")
	rows := rows(t, g.project)
	for _, c := range []struct {
		name   string
		entry  map[string]any
		status int
	}{
		{"like for a number field", map[string]any{"field": "correctness", "like": true}, 400},
		{"text for a number field", map[string]any{"field": "correctness", "text": "good"}, 400},
		{"number for a like field", map[string]any{"field": "rating", "number": 0.5}, 400},
		{"number for a text field", map[string]any{"field": "notes", "number": 0.5}, 400},
		{"no value", map[string]any{"field": "correctness"}, 400},
		{"above 1", number("correctness", 1.01), 400},
		{"below 0", number("correctness", -0.01), 400},
		{"archived field by name", number("old_field", 0.5), 0},
		{"archived field by id", map[string]any{"fieldId": gone.ID, "number": 0.5}, 0},
		{"unknown field name from a person", number("nobody_made_this", 0.5), 404},
		{"unknown field id", map[string]any{"fieldId": "no-such-field", "number": 0.5}, 404},
	} {
		t.Run(c.name, func(t *testing.T) {
			for _, b := range []map[string]any{body(5, c.entry), body(5, number("groundedness", 1), c.entry)} {
				before := harness.SnapshotTenant(t, f.w.A.Tenant.TenantID)
				assertRefused(t, harness.API(t, f.s, f.owner(), http.MethodPost, g.route(), b), c.status)
				harness.AssertUnchanged(t, f.w.A.Tenant.TenantID, before)
			}
		})
	}
	t.Run("a key batch with a new name and a bad value creates no field", func(t *testing.T) {
		b := body(5, number("from_the_key", 0.5), number("correctness", 2))
		r := harness.API(t, f.s, f.cred(t, "service-key:admin"), http.MethodPost, g.route(), b)
		assertRefused(t, r, 400)
	})
	harness.Equal(t, "score rows", len(scoreRows(t, g.env)), 0)
	harness.Equal(t, "fields", rowsNames(t, g.project), harness.Pluck(rows, func(r fieldRow) string { return r.Name }))
	f.write(t, f.owner(), g, body(5, number("correctness", 0), number("groundedness", 1)))
}

func rowsNames(t *testing.T, projectID string) []string {
	t.Helper()
	return harness.Pluck(rows(t, projectID), func(r fieldRow) string { return r.Name })
}

// assertRefused requires the status; 0 is any client error, where the contract does not fix one.
func assertRefused(t *testing.T, r harness.Resp, status int) {
	t.Helper()
	if status == 0 {
		if r.Status < 400 || r.Status > 499 {
			t.Fatalf("status %d, want a client error: %s", r.Status, r.Body)
		}
		status = r.Status
	}
	harness.AssertEnvelope(t, r, status)
}

// AC6
func (f *scoreSuite) viewer(t *testing.T) {
	g := f.newTarget(t, "Viewer")
	stored := f.one(t, f.owner(), g, body(6, like(true)))
	for _, name := range []string{"cookie:viewer", "service-key:viewer"} {
		t.Run(name, func(t *testing.T) {
			cred := f.cred(t, name)
			before := harness.SnapshotTenant(t, f.w.A.Tenant.TenantID)
			harness.Equal(t, "listed", f.scores(t, cred, g, ""), []score{stored})
			harness.Equal(t, "summary count", harness.Only(t, f.summary(t, cred, g), "summary").Count, 1)
			r := harness.API(t, f.s, cred, http.MethodPost, g.route(), body(6, like(false)))
			harness.AssertCode(t, r, http.StatusForbidden, "FORBIDDEN")
			harness.AssertCode(t, f.remove(t, cred, g, stored.ID), http.StatusForbidden, "FORBIDDEN")
			harness.AssertUnchanged(t, f.w.A.Tenant.TenantID, before)
		})
	}
}

// AC6
func (f *scoreSuite) deletes(t *testing.T) {
	g := f.newTarget(t, "Deletes")
	member := f.cred(t, "cookie:member")
	ofOwner := f.one(t, f.owner(), g, body(7, like(true)))
	ofKey := f.one(t, f.cred(t, "service-key:admin"), g, body(7, like(true)))
	harness.Equal(t, "authorName of a key", ofKey.AuthorName, nil)
	f.one(t, member, g, body(7, like(true)))
	own := f.one(t, member, g, body(7, like(false)))

	t.Run("a key with the member role deletes none, one with the admin role any", func(t *testing.T) { f.keyDeletes(t, g, ofOwner.ID) })
	t.Run("a member cannot delete the score of another", func(t *testing.T) {
		before := harness.SnapshotTenant(t, f.w.A.Tenant.TenantID)
		for _, id := range []string{ofOwner.ID, ofKey.ID} {
			harness.AssertCode(t, f.remove(t, member, g, id), http.StatusForbidden, "FORBIDDEN")
		}
		harness.AssertUnchanged(t, f.w.A.Tenant.TenantID, before)
	})
	t.Run("a member deletes their own, with the versions it replaced", func(t *testing.T) {
		f.assertDeleted(t, member, g, own.ID, 2)
		harness.AssertLacks(t, "authors", harness.Pluck(scoreRows(t, g.env), func(r scoreRow) string { return r.AuthorKey }), own.Author)
		harness.Equal(t, "rows left", len(scoreRows(t, g.env)), 2)
		harness.AssertCode(t, f.remove(t, member, g, own.ID), http.StatusNotFound, "NOT_FOUND")
	})
	t.Run("an admin deletes the score of another", func(t *testing.T) {
		f.assertDeleted(t, f.cred(t, "cookie:admin"), g, ofOwner.ID, 1)
	})
	t.Run("an owner deletes the score of another", func(t *testing.T) {
		theirs := f.one(t, member, g, body(7, like(true)))
		f.assertDeleted(t, f.owner(), g, theirs.ID, 1)
	})
	harness.Equal(t, "rows left", harness.Pluck(scoreRows(t, g.env), rowID), []string{ofKey.ID})
	harness.Equal(t, "listed", f.scores(t, f.owner(), g, ""), []score{ofKey})
}

// keyDeletes writes and corrects an api score with a member key, which it cannot delete then, nor the human score.
func (f *scoreSuite) keyDeletes(t *testing.T, g target, human string) {
	t.Helper()
	memberKey := f.cred(t, "service-key:member")
	f.write(t, memberKey, g, body(9, number("correctness", 0.1)))
	own := f.one(t, memberKey, g, body(9, number("correctness", 0.2)))
	rows, before := scoreRows(t, g.env), harness.SnapshotTenant(t, f.w.A.Tenant.TenantID)
	for _, id := range []string{own.ID, human} {
		harness.AssertCode(t, f.remove(t, memberKey, g, id), http.StatusForbidden, "FORBIDDEN")
	}
	harness.Equal(t, "rows and history", scoreRows(t, g.env), rows)
	harness.AssertUnchanged(t, f.w.A.Tenant.TenantID, before)
	f.assertDeleted(t, f.cred(t, "service-key:admin"), g, own.ID, 2)
}

func (f *scoreSuite) assertDeleted(t *testing.T, cred harness.Credential, g target, id string, rows int) {
	t.Helper()
	got := harness.OKExact[struct {
		Deleted int `json:"deleted"`
	}](t, f.remove(t, cred, g, id))
	harness.Equal(t, "deleted", got.Deleted, rows)
	harness.AssertLacks(t, "rows", harness.Pluck(scoreRows(t, g.env), rowID), id)
	harness.AssertLacks(t, "listed", harness.Pluck(f.scores(t, f.owner(), g, ""), scoreID), id)
}

// AC7
func (f *scoreSuite) scoreIsolation(t *testing.T) {
	mine := f.newTarget(t, "Isolated scores")
	stored := f.one(t, f.owner(), mine, body(8, number("correctness", 0.5)))
	sibling := f.newTarget(t, "Sibling scores")
	second := harness.SeedEnvironment(t, harness.Tenant{TenantID: f.w.A.Tenant.TenantID, ProjectID: mine.project}, "second")
	otherEnv := target{mine.project, second.EnvironmentID}
	theirs := target{f.w.B.Tenant.ProjectID, f.w.B.Tenant.EnvironmentID}

	t.Run("another organization", func(t *testing.T) { f.foreignOrganization(t, mine, theirs, stored.ID) })
	for name, g := range map[string]target{"another project": sibling, "another environment": otherEnv} {
		t.Run(name, func(t *testing.T) {
			harness.Equal(t, "listed", f.scores(t, f.owner(), g, "?traceId="+stored.TraceID), []score{})
			harness.Equal(t, "summary", f.summary(t, f.owner(), g), []fieldSummary{})
			harness.AssertCode(t, f.remove(t, f.owner(), g, stored.ID), http.StatusNotFound, "NOT_FOUND")
			// the same author, field and trace here is a score of its own: the one of mine is not replaced
			f.one(t, f.owner(), g, body(8, number("correctness", 0.1)))
		})
	}
	t.Run("project of one path, environment of another", func(t *testing.T) {
		before := harness.SnapshotTenant(t, f.w.A.Tenant.TenantID)
		mixed := target{sibling.project, mine.env}
		harness.AssertCode(t, harness.API(t, f.s, f.owner(), http.MethodGet, mixed.route(), nil), http.StatusNotFound, "NOT_FOUND")
		harness.AssertCode(t, f.remove(t, f.owner(), mixed, stored.ID), http.StatusNotFound, "NOT_FOUND")
		harness.AssertUnchanged(t, f.w.A.Tenant.TenantID, before)
	})
	harness.Equal(t, "score of mine", f.scores(t, f.owner(), mine, ""), []score{stored})
}

func (f *scoreSuite) foreignOrganization(t *testing.T, mine, theirs target, id string) {
	t.Helper()
	before := harness.SnapshotWorld(t, f.w)
	for _, cred := range []harness.Credential{f.w.B.As(harness.RoleOwner), harness.Bearer(f.w.B.ServiceKeys[harness.RoleAdmin].Secret)} {
		for _, r := range []harness.Resp{
			harness.API(t, f.s, cred, http.MethodGet, mine.route(), nil),
			harness.API(t, f.s, cred, http.MethodGet, mine.route()+"/summary", nil),
			harness.API(t, f.s, cred, http.MethodPost, mine.route(), body(8, number("correctness", 0.1))),
			f.remove(t, cred, mine, id),
			f.remove(t, cred, theirs, id),
		} {
			harness.AssertCode(t, r, http.StatusNotFound, "NOT_FOUND")
		}
		harness.Equal(t, "their list", f.scores(t, cred, theirs, "?traceId="+harness.TraceOf(8)), []score{})
	}
	before.AssertUnchanged(t, f.w)
}

// userTrace is one agent turn of the end user in trace n.
func userTrace(n int, user string) map[string]any {
	now := time.Now().UTC().Format(time.RFC3339)
	return harness.ExportRequest(harness.ExportOptions{Spans: []harness.OTLPSpan{harness.WireSpan(harness.WireSpanOptions{
		TraceID: harness.TraceOf(n), SpanID: harness.SpanOf(n), Name: "agent", Start: harness.Nano(now, 0), End: harness.Nano(now, 500),
		Attributes: []harness.KeyValue{harness.Attribute("openinference.span.kind", "AGENT"), harness.Attribute("user.id", user)},
	})}})
}

// AC8
func (f *scoreSuite) pendingErasure(t *testing.T) {
	tenant, cookie := harness.SeedOwnedTenant(t, "score-erase")
	cred := harness.Credential{Cookie: cookie}
	g := target{tenant.ProjectID, tenant.EnvironmentID}
	f.create(t, cred, g.project, map[string]any{"name": "correctness", "valueType": "number"})
	harness.IngestAll(t, f.s, tenant.Secret, userTrace(1, "score-alice"), userTrace(2, "score-bob"))
	onSpan := body(1, number("correctness", 0.2))
	onSpan["spanId"] = harness.SpanOf(1)
	f.write(t, cred, g, body(1, number("correctness", 0)))
	f.write(t, cred, g, onSpan)
	f.write(t, cred, g, body(2, number("correctness", 1)))
	all := f.scores(t, cred, g, "")
	counted := f.summary(t, cred, g)
	f.assertCounted(t, counted, "correctness", "human", 3, 0.4)

	users := harness.ProjectsPath + "/" + g.project + "/end-users"
	alice := map[string]any{"userId": "score-alice"}
	harness.API(t, f.s, cred, http.MethodPost, users+"/erase", alice).RequireStatus(t, http.StatusOK)

	listed := f.scores(t, cred, g, "")
	harness.Equal(t, "listed while pending", harness.Pluck(listed, func(s score) string { return s.TraceID }), []string{harness.TraceOf(2)})
	harness.Equal(t, "history while pending", f.scores(t, cred, g, "?includeHistory=true&traceId="+harness.TraceOf(1)), []score{})
	f.assertCounted(t, f.summary(t, cred, g), "correctness", "human", 1, 1)

	harness.API(t, f.s, cred, http.MethodPost, users+"/erase/cancel", alice).RequireStatus(t, http.StatusOK)
	harness.Equal(t, "listed after the cancel", f.scores(t, cred, g, ""), all)
	harness.Equal(t, "summary after the cancel", f.summary(t, cred, g), counted)
}

// assertCounted checks the count and average of a field and source, and that its days add up to the count.
func (f *scoreSuite) assertCounted(t *testing.T, items []fieldSummary, field, source string, count int, average float64) {
	t.Helper()
	got := harness.Only(t, harness.Select(items, func(s fieldSummary) bool { return s.Field == field && s.Source == source }),
		"summary of "+field+" by "+source)
	harness.Equal(t, field+" count", got.Count, count)
	assertNear(t, field+" average", got.Average, average)
	// every score of a case is written within one run: one UTC day, two when the run crosses midnight
	days := 0
	for _, d := range got.Days {
		days += d.Count
	}
	harness.Equal(t, field+" count of the days", days, count)
	if len(got.Days) == 1 {
		assertNear(t, field+" average of the day", got.Days[0].Average, average)
	}
}

func assertNear(t *testing.T, what string, got *float64, want float64) {
	t.Helper()
	v := harness.Deref(t, got, what)
	if v < want-1e-9 || v > want+1e-9 {
		t.Errorf("%s %v, want %v", what, v, want)
	}
}

// assertDays moves the human scores of trace 2 two days back and checks the count and average of each UTC day. SQL: the
// server dates a score when it is written, so the API cannot write one on an earlier day.
func (f *scoreSuite) assertDays(t *testing.T, g target) {
	t.Helper()
	today := time.Now().UTC().Truncate(24 * time.Hour)
	earlier := today.Add(-48 * time.Hour)
	// every score at noon of its day, so that the run cannot cross midnight between two of them
	harness.Exec(t, `update score set created_at = case when trace_id = $2 and source = 'human' then $3::timestamptz
		else $4::timestamptz end where environment_id = $1 and superseded_at is null`,
		g.env, harness.TraceOf(2), earlier.Add(12*time.Hour), today.Add(-12*time.Hour))
	query := "/summary?from=" + earlier.Format(time.RFC3339) + "&to=" + today.Add(24*time.Hour).Format(time.RFC3339)
	items := harness.OKExact[summary](t, harness.API(t, f.s, f.owner(), http.MethodGet, g.route()+query, nil)).Items
	got := harness.Only(t, harness.Select(items, func(s fieldSummary) bool { return s.Field == "correctness" && s.Source == "human" }),
		"summary of correctness by human")
	// the series may hold days with no score: they count nothing
	scored := harness.Select(got.Days, func(d scoreDay) bool { return d.Count > 0 })
	days := map[string]int{}
	for _, d := range scored {
		days[d.Day] = d.Count
	}
	yesterday := today.Add(-24 * time.Hour).Format(time.DateOnly)
	harness.Equal(t, "count of each day", days, map[string]int{earlier.Format(time.DateOnly): 1, yesterday: 2})
	for _, d := range scored {
		assertNear(t, "average of "+d.Day, d.Average, map[int]float64{1: 0.5, 2: 0.65}[d.Count])
	}
}

// AC9
func (f *scoreSuite) summaries(t *testing.T) {
	g := f.newTarget(t, "Summary")
	member, key := f.cred(t, "cookie:member"), f.cred(t, "service-key:admin")
	f.write(t, f.owner(), g, body(1, number("correctness", 0), like(false), map[string]any{"field": "notes", "text": "first"}))
	f.write(t, f.owner(), g, body(1, number("correctness", 1), like(true)))
	f.write(t, f.owner(), g, body(2, number("correctness", 0.5), like(true)))
	f.write(t, member, g, body(1, number("correctness", 0.3), like(false)))
	removed := f.one(t, member, g, body(2, number("correctness", 0.9)))
	f.write(t, key, g, body(1, number("correctness", 0.25)))
	f.assertDeleted(t, member, g, removed.ID, 1)

	items := f.summary(t, f.owner(), g)
	harness.Equal(t, "field and source pairs", len(items), 4)
	f.assertCounted(t, items, "correctness", "human", 3, 0.6)
	f.assertCounted(t, items, "correctness", "api", 1, 0.25)
	f.assertCounted(t, items, "rating", "human", 3, 2.0/3)
	notes := harness.Find(t, items, "summary of notes", func(s fieldSummary) bool { return s.Field == "notes" })
	harness.Equal(t, "notes", [2]any{notes.Count, notes.Average}, [2]any{1, (*float64)(nil)})

	correctness := harness.Find(t, items, "correctness", func(s fieldSummary) bool { return s.Field == "correctness" })
	for query, want := range map[string]int{
		"?fieldId=" + correctness.FieldID:                                    4,
		"?fieldId=" + correctness.FieldID + "&source=human":                  3,
		"?fieldId=" + correctness.FieldID + "&minValue=0.5":                  2,
		"?fieldId=" + correctness.FieldID + "&maxValue=0.1":                  0,
		"?fieldId=" + correctness.FieldID + "&traceId=" + harness.TraceOf(1): 3,
	} {
		harness.Equal(t, "current scores of "+query, len(f.scores(t, f.owner(), g, query)), want)
	}
	harness.Equal(t, "current rows", len(current(scoreRows(t, g.env))), 8)
	f.assertDays(t, g)
}

// conversationTarget is a project with the default fields and one conversation of one turn in its own environment.
func (f *scoreSuite) conversationTarget(t *testing.T) (target, string) {
	t.Helper()
	p := f.newProject(t, "Conversation scores")
	tenant := harness.SeedEnvironment(t, harness.Tenant{TenantID: f.w.A.Tenant.TenantID, ProjectID: p}, "conversation")
	harness.IngestOK(t, f.s, tenant.Secret, harness.ConversationTurn(1, "scored-session", "dave"))
	return target{p, tenant.EnvironmentID}, harness.ConversationRefOf(t, f.s, f.owner(), tenant, "scored-session", 1)
}

// conversationBody is a write on the whole conversation ref.
func conversationBody(ref string, scores ...map[string]any) map[string]any {
	return map[string]any{"conversationRef": ref, "scores": scores}
}

// CHAT decisions on the score of a conversation: a score points to a trace or to a conversation, never to both or none;
// history and roles are those of a score of an answer; a field is for one of the two kinds.
func (f *scoreSuite) conversationScore(t *testing.T) {
	g, ref := f.conversationTarget(t)
	f.refusedKinds(t, g, ref)
	byRef := "?conversationRef=" + ref

	first := f.one(t, f.owner(), g, conversationBody(ref, map[string]any{"field": "resolved", "like": true, "comment": "solved"}))
	harness.Equal(t, "conversationRef", harness.Deref(t, first.ConversationRef, "conversationRef"), ref)
	harness.Equal(t, "trace, source and author", [3]string{first.TraceID, first.Source, first.Author},
		[3]string{"", "human", f.w.A.UserIDs[harness.RoleOwner]})
	row := harness.Only(t, scoreRows(t, g.env), "score rows")
	harness.Equal(t, "row target", [4]string{row.TraceID, row.ConversationRef, row.SpanID, row.ItemRef}, [4]string{"", ref, "", ""})
	harness.Equal(t, "row value", harness.Deref(t, row.ValueNum, "value_num"), 1.0)
	harness.Equal(t, "read back", f.scores(t, f.owner(), g, byRef), []score{first})

	fixed := f.one(t, f.owner(), g, conversationBody(ref, map[string]any{"field": "resolved", "like": false}))
	rows := scoreRows(t, g.env)
	harness.Equal(t, "rows after the correction", len(rows), 2)
	harness.Equal(t, "current row", harness.Only(t, current(rows), "current rows").ID, fixed.ID)
	harness.Equal(t, "current list", f.scores(t, f.owner(), g, byRef), []score{fixed})
	history := indexed(f.scores(t, f.owner(), g, byRef+"&includeHistory=true"))
	harness.Equal(t, "history size", len(history), 2)
	harness.Equal(t, "replaced value", history[first.ID].Like, first.Like)
	harness.ParseTime(t, harness.Deref(t, history[first.ID].SupersededAt, "supersededAt"))
}

func (f *scoreSuite) refusedKinds(t *testing.T, g target, ref string) {
	t.Helper()
	resolved := map[string]any{"field": "resolved", "like": true}
	both := conversationBody(ref, resolved)
	both["traceId"] = harness.TraceOf(1)
	for _, c := range []struct {
		name   string
		body   map[string]any
		status int
	}{
		{"field of an answer on a conversation", conversationBody(ref, like(true)), 400},
		{"one field of each kind on a conversation", conversationBody(ref, resolved, like(true)), 400},
		{"field of a conversation on a trace", body(1, resolved), 400},
		{"trace and conversation", both, 400},
		{"no target", map[string]any{"scores": []any{resolved}}, 400},
		{"unknown conversation", conversationBody("AAAAAAAAAAAAAAAAAAAAAA", resolved), 404},
	} {
		t.Run(c.name, func(t *testing.T) {
			before := harness.SnapshotTenant(t, f.w.A.Tenant.TenantID)
			harness.AssertEnvelope(t, harness.API(t, f.s, f.owner(), http.MethodPost, g.route(), c.body), c.status)
			harness.AssertUnchanged(t, f.w.A.Tenant.TenantID, before)
		})
	}
	harness.Equal(t, "score rows", len(scoreRows(t, g.env)), 0)
}
