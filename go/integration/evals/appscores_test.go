//go:build integration

package evals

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

const appScoresPath = "/v1/scores"

// appAnswer is the answer of POST /v1/scores.
type appAnswer struct {
	Accepted int `json:"accepted"`
	Errors   []struct {
		Index  int    `json:"index"`
		Reason string `json:"reason"`
	} `json:"errors"`
}

type appScoreSuite struct{ *suite }

// Scores sent by the customer's application with its ingest key.
func TestApplicationScores(t *testing.T) {
	s := harness.StartServer(t)
	f := &appScoreSuite{&suite{s: s, w: harness.SeedWorld(t, s)}}
	t.Run("an ingest key writes a score, sends it again and corrects it", f.lifecycle)
	t.Run("an ingest key cannot read, change or delete scores through the API", f.ingestKeyRefused)
	t.Run("a batch stores the good entries and names the bad ones", f.batch)
	t.Run("a score sent before its trace shows on the trace when it arrives", f.beforeTheTrace)
	t.Run("a score on the span of a turn counts for its answer, one on an inner span does not", f.answerFigures)
	t.Run("a wrong, missing or revoked key is refused as on /v1/traces", f.badKeys)
	t.Run("a score lands only in the environment of its key", f.environments)
}

// appTenant is an organization with its ingest key, the session of its owner and a number, a like and a text field.
type appTenant struct {
	harness.Tenant
	owner  harness.Credential
	target target
}

func (f *appScoreSuite) tenant(t *testing.T, label string) appTenant {
	t.Helper()
	tn, cookie := harness.SeedOwnedTenant(t, label)
	out := appTenant{tn, harness.Credential{Cookie: cookie}, target{tn.ProjectID, tn.EnvironmentID}}
	for name, valueType := range map[string]string{"correctness": "number", "rating": "like", "notes": "text"} {
		f.create(t, out.owner, tn.ProjectID, map[string]any{"name": name, "valueType": valueType})
	}
	return out
}

// entry is one score on trace n; more adds or replaces members.
func entry(n int, field string, more map[string]any) map[string]any {
	out := map[string]any{"traceId": harness.TraceOf(n), "field": field}
	maps.Copy(out, more)
	return out
}

// post sends the body to POST /v1/scores with the headers, as the application does.
func (f *appScoreSuite) post(t *testing.T, headers map[string]string, body []byte) harness.Resp {
	t.Helper()
	h := map[string]string{"Content-Type": "application/json"}
	maps.Copy(h, headers)
	return harness.Raw(t, f.s, http.MethodPost, appScoresPath, h, body)
}

func scoresBody(t *testing.T, entries ...map[string]any) []byte {
	t.Helper()
	data, err := json.Marshal(map[string]any{"scores": entries})
	if err != nil {
		t.Fatalf("encode body: %v", err)
	}
	return data
}

func bearer(secret string) map[string]string {
	return map[string]string{"Authorization": "Bearer " + secret}
}

// send writes the entries with the ingest key and requires 200.
func (f *appScoreSuite) send(t *testing.T, secret string, entries ...map[string]any) appAnswer {
	t.Helper()
	r := f.post(t, bearer(secret), scoresBody(t, entries...))
	r.RequireStatus(t, http.StatusOK)
	return harness.Decode[appAnswer](t, r)
}

// accept sends the entries and requires that all of them are accepted.
func (f *appScoreSuite) accept(t *testing.T, secret string, entries ...map[string]any) {
	t.Helper()
	got := f.send(t, secret, entries...)
	harness.Equal(t, "accepted", got.Accepted, len(entries))
	harness.Equal(t, "errors", len(got.Errors), 0)
}

func (f *appScoreSuite) listed(t *testing.T, tn appTenant, query string) []score {
	t.Helper()
	return (&scoreSuite{f.suite}).scores(t, tn.owner, tn.target, query)
}

// AC1
func (f *appScoreSuite) lifecycle(t *testing.T) {
	tn := f.tenant(t, "app-life")
	first := entry(1, "correctness", map[string]any{
		"spanId": harness.SpanOf(1), "itemRef": "chunk-1", "number": 0.25, "comment": "weak", "author": "reader-1",
	})
	f.accept(t, tn.Secret, first)

	row := harness.Only(t, scoreRows(t, tn.EnvironmentID), "rows")
	harness.Equal(t, "row owner", [3]string{row.TenantID, row.ProjectID, row.Source}, [3]string{tn.TenantID, tn.ProjectID, "end_user"})
	harness.Equal(t, "row target", [4]string{row.TraceID, row.SpanID, row.ItemRef, row.AuthorKey},
		[4]string{harness.TraceOf(1), harness.SpanOf(1), "chunk-1", "reader-1"})
	harness.Equal(t, "row value", harness.Deref(t, row.ValueNum, "value_num"), 0.25)
	harness.Equal(t, "row comment", harness.Deref(t, row.Comment, "comment"), "weak")
	read := harness.Only(t, f.listed(t, tn, ""), "listed")
	harness.Equal(t, "read back", [6]string{read.ID, read.Field, read.Source, read.Author, read.TraceID, harness.Deref(t, read.ItemRef, "itemRef")},
		[6]string{row.ID, "correctness", "end_user", "reader-1", harness.TraceOf(1), "chunk-1"})

	// the same value and comment again writes nothing and counts as accepted
	f.accept(t, tn.Secret, first)
	harness.Equal(t, "rows after the repeat", scoreRows(t, tn.EnvironmentID), []scoreRow{row})

	// another value replaces the score and keeps the old one in the history
	second := maps.Clone(first)
	second["number"] = 0.75
	f.accept(t, tn.Secret, second)
	rows := scoreRows(t, tn.EnvironmentID)
	harness.Equal(t, "rows", len(rows), 2)
	now := harness.Only(t, current(rows), "current rows")
	harness.Equal(t, "current value", harness.Deref(t, now.ValueNum, "value_num"), 0.75)
	harness.Equal(t, "current list", harness.Pluck(f.listed(t, tn, ""), scoreID), []string{now.ID})
	history := f.listed(t, tn, "?includeHistory=true&traceId="+harness.TraceOf(1))
	harness.Equal(t, "history size", len(history), 2)
	harness.Equal(t, "replaced value", harness.Deref(t, indexed(history)[row.ID].Number, "number"), 0.25)
	f.gzipAndSources(t, tn)
}

// gzipAndSources writes a gzip body with a like and a text score and source api.
func (f *appScoreSuite) gzipAndSources(t *testing.T, tn appTenant) {
	t.Helper()
	body := scoresBody(t,
		entry(2, "rating", map[string]any{"like": false, "source": "api"}),
		entry(2, "notes", map[string]any{"text": "checked"}))
	h := bearer(tn.Secret)
	h["Content-Encoding"] = "gzip"
	r := f.post(t, h, harness.Gzip(t, body))
	r.RequireStatus(t, http.StatusOK)
	harness.Equal(t, "accepted", harness.Decode[appAnswer](t, r).Accepted, 2)

	got := map[string]score{}
	for _, s := range f.listed(t, tn, "?traceId="+harness.TraceOf(2)) {
		got[s.Field] = s
	}
	harness.Equal(t, "like", harness.Deref(t, got["rating"].Like, "like"), false)
	harness.Equal(t, "source", [2]string{got["rating"].Source, got["notes"].Source}, [2]string{"api", "end_user"})
	harness.Equal(t, "text", harness.Deref(t, got["notes"].Text, "text"), "checked")
}

// AC1
func (f *appScoreSuite) ingestKeyRefused(t *testing.T) {
	tn := f.tenant(t, "app-closed")
	f.accept(t, tn.Secret, entry(3, "correctness", map[string]any{"number": 0.5}))
	stored := harness.Only(t, f.listed(t, tn, ""), "listed")
	key := harness.Credential{Bearer: tn.Secret}
	before := harness.SnapshotTenant(t, tn.TenantID)
	for _, c := range []struct {
		name, method, path string
		body               any
	}{
		{"list", http.MethodGet, tn.target.route(), nil},
		{"history", http.MethodGet, tn.target.route() + "?includeHistory=true&traceId=" + stored.TraceID, nil},
		{"summary", http.MethodGet, tn.target.route() + "/summary", nil},
		{"write", http.MethodPost, tn.target.route(), body(3, number("correctness", 1))},
		{"delete", http.MethodDelete, tn.target.route() + "/" + stored.ID, nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := harness.API(t, f.s, key, c.method, c.path, c.body)
			if r.Status != http.StatusUnauthorized && r.Status != http.StatusForbidden {
				t.Fatalf("status %d, want 401 or 403: %s", r.Status, r.Body)
			}
		})
	}
	harness.AssertUnchanged(t, tn.TenantID, before)
}

// AC2
func (f *appScoreSuite) batch(t *testing.T) {
	tn := f.tenant(t, "app-batch")
	gone := f.create(t, tn.owner, tn.ProjectID, map[string]any{"name": "old_field", "valueType": "number"})
	f.act(t, tn.owner, tn.ProjectID, gone.ID, "archive")
	half := map[string]any{"number": 0.5}
	// each bad entry is on a trace of its own, so that it can only be refused for its own fault; its reason names one of
	// the words of that fault
	faults := []struct {
		field string
		more  map[string]any
		names []string
	}{
		{"correctness", map[string]any{"number": 1.5}, []string{"number"}},
		{"correctness", map[string]any{"number": -0.1}, []string{"number"}},
		{"correctness", map[string]any{"like": true}, []string{"number"}},
		{"old_field", half, []string{"archived"}},
		{"correctness", nil, []string{"number", "value"}},
		{"correctness", map[string]any{"number": 0.5, "like": true}, []string{"like", "value"}},
		{"correctness", map[string]any{"number": 0.5, "traceId": "xyz"}, []string{"traceid"}},
		{"correctness", map[string]any{"number": 0.5, "spanId": "xyz"}, []string{"spanid"}},
		{"correctness", map[string]any{"number": 0.5, "itemRef": "chunk-1"}, []string{"itemref", "spanid"}},
		{"correctness", map[string]any{"number": 0.5, "source": "human"}, []string{"source"}},
	}
	entries := []map[string]any{entry(4, "correctness", half)}
	var bad []map[string]any
	var indexes []int
	for i, c := range faults {
		bad = append(bad, entry(40+i, c.field, c.more))
		indexes = append(indexes, i+1)
	}
	entries = append(append(entries, bad...), entry(4, "thumbs_from_app", half))

	got := f.send(t, tn.Secret, entries...)
	harness.Equal(t, "accepted", got.Accepted, 2)
	var named []int
	for _, e := range got.Errors {
		named = append(named, e.Index)
	}
	harness.Equal(t, "indexes of the bad entries", named, indexes)
	for i, e := range got.Errors {
		reason := strings.ToLower(e.Reason)
		if !slices.ContainsFunc(faults[i].names, func(word string) bool { return strings.Contains(reason, word) }) {
			t.Errorf("entry %d: reason %q names none of %v", e.Index, e.Reason, faults[i].names)
		}
	}
	stored := scoreRows(t, tn.EnvironmentID)
	harness.Equal(t, "stored rows", len(stored), 2)
	fields := map[string]bool{}
	for _, s := range f.listed(t, tn, "") {
		fields[s.Field] = true
	}
	harness.Equal(t, "stored fields", fields, map[string]bool{"correctness": true, "thumbs_from_app": true})
	made := harness.Find(t, rows(t, tn.ProjectID), "created field", func(r fieldRow) bool { return r.Name == "thumbs_from_app" })
	harness.Equal(t, "hidden from people who annotate", made.Annotatable, false)

	// 200 also when every entry fails
	all := f.send(t, tn.Secret, bad...)
	harness.Equal(t, "accepted of a bad batch", all.Accepted, 0)
	harness.Equal(t, "errors of a bad batch", len(all.Errors), len(bad))
	harness.Equal(t, "rows after the bad batch", scoreRows(t, tn.EnvironmentID), stored)
}

// AC3
func (f *appScoreSuite) beforeTheTrace(t *testing.T) {
	tn := f.tenant(t, "app-early")
	onSpan := entry(5, "correctness", map[string]any{"spanId": harness.SpanOf(5), "number": 0.5})
	f.accept(t, tn.Secret, entry(5, "rating", map[string]any{"like": true}), onSpan)
	early := f.listed(t, tn, "?traceId="+harness.TraceOf(5))
	harness.Equal(t, "scores before the trace", len(early), 2)

	harness.IngestAll(t, f.s, tn.Secret, userTrace(5, "app-user"))
	harness.Equal(t, "spans of the trace", harness.One[int](t,
		`select count(*)::int from span where environment_id = $1 and trace_id = $2`, tn.EnvironmentID, harness.TraceOf(5)), 1)
	harness.Equal(t, "scores of the arrived trace", f.listed(t, tn, "?traceId="+harness.TraceOf(5)), early)
}

// answerScores is what GET .../chat/scores says of the scores of the answers of a conversation.
type answerScores struct {
	TurnCount      int `json:"turnCount"`
	ScoredCount    int `json:"scoredCount"`
	StepScoreCount int `json:"stepScoreCount"`
	Items          []struct {
		TurnRef string  `json:"turnRef"`
		Scores  []score `json:"scores"`
	} `json:"items"`
	NextCursor *string `json:"nextCursor"`
}

// A turn is scored on its trace or on its own span. Two turns of one trace show the same scores, on whichever page of
// the conversation they are.
func (f *appScoreSuite) answerFigures(t *testing.T) {
	tn := f.tenant(t, "app-answers")
	const step, first, second, inner = 1, 2, 3, 4
	at := harness.ISOText(time.Now().Add(-time.Hour))
	span := func(id, parent, start int, attrs ...harness.KeyValue) harness.OTLPSpan {
		o := harness.WireSpanOptions{
			TraceID: harness.TraceOf(1), SpanID: harness.SpanOf(id), Name: "span", Status: map[string]any{"code": 1},
			Start: harness.Nano(at, start), End: harness.Nano(at, start+50), Attributes: attrs,
		}
		if parent != 0 {
			o.ParentSpanID = harness.SpanOf(parent)
		}
		return harness.WireSpan(o)
	}
	agent := []harness.KeyValue{
		harness.Attribute("openinference.span.kind", "AGENT"), harness.Attribute("session.id", "two-turns"),
	}
	harness.IngestSpans(t, f.s, tn.Tenant, span(step, 0, 0), span(first, step, 100, agent...), span(second, step, 200, agent...),
		span(inner, second, 210, harness.Attribute("openinference.span.kind", "TOOL")))
	f.accept(t, tn.Secret, entry(1, "correctness", map[string]any{"spanId": harness.SpanOf(second), "number": 0.75}),
		entry(1, "correctness", map[string]any{"spanId": harness.SpanOf(inner), "number": 0.25}))

	firstTurn := harness.TraceOf(1) + "-" + harness.SpanOf(first)
	route := tn.API() + "/chat/scores?turnRef=" + firstTurn
	ref := harness.OK[struct{ ConversationRef string }](t, harness.Get(t, f.s, tn.owner, route)).ConversationRef
	for _, query := range []string{"&limit=50", "&limit=1", "&limit=1&scoredOnly=true"} {
		t.Run(query, func(t *testing.T) {
			f.assertAnswers(t, tn, tn.API()+"/chat/scores?conversationRef="+ref+query,
				[]string{firstTurn, harness.TraceOf(1) + "-" + harness.SpanOf(second)})
		})
	}
}

// assertAnswers reads every page and requires these turns, each with the score of the span of a turn only.
func (f *appScoreSuite) assertAnswers(t *testing.T, tn appTenant, route string, turns []string) {
	t.Helper()
	var read []string
	for cursor := ""; ; {
		page := harness.OK[answerScores](t, harness.Get(t, f.s, tn.owner, route+cursor))
		harness.Equal(t, "turns, scored and step scores", [3]int{page.TurnCount, page.ScoredCount, page.StepScoreCount}, [3]int{2, 2, 1})
		for _, item := range page.Items {
			read = append(read, item.TurnRef)
			got := harness.Only(t, item.Scores, "scores of "+item.TurnRef)
			harness.Equal(t, "value", harness.Deref(t, got.Number, "number"), 0.75)
		}
		if page.NextCursor == nil {
			break
		}
		cursor = "&cursor=" + *page.NextCursor
	}
	harness.Equal(t, "turns read", read, turns)
}

// AC6
func (f *appScoreSuite) badKeys(t *testing.T) {
	tn := f.tenant(t, "app-keys")
	revoked := harness.SeedIngestKey(t, tn.Tenant, true)
	body := scoresBody(t, entry(6, "correctness", map[string]any{"number": 0.5}))
	trace := userTrace(6, "app-user")
	for name, headers := range map[string]map[string]string{
		"missing": {}, "wrong": bearer("ctx_00000000_" + harness.RandomToken(32)), "not a key": bearer("nope"),
		"revoked": bearer(revoked), "service key": bearer(f.w.A.ServiceKeys[harness.RoleAdmin].Secret),
	} {
		t.Run(name, func(t *testing.T) {
			before := harness.SnapshotWorld(t, f.w)
			mine := harness.SnapshotTenant(t, tn.TenantID)
			h := map[string]string{"Content-Type": "application/json"}
			maps.Copy(h, headers)
			data, err := json.Marshal(trace)
			if err != nil {
				t.Fatalf("encode trace: %v", err)
			}
			onTraces := harness.Raw(t, f.s, http.MethodPost, "/v1/traces", h, data)
			harness.Equal(t, "status on /v1/traces", onTraces.Status, http.StatusUnauthorized)
			r := f.post(t, headers, body)
			harness.Equal(t, "status", r.Status, http.StatusUnauthorized)
			answer := r.Map(t)
			for _, member := range []string{"code", "message"} {
				if _, ok := answer[member]; !ok {
					t.Errorf("error body without %q: %s", member, r.Body)
				}
			}
			// by design, the refusal of a revoked key is recorded on its own row, in the background
			changed := harness.ChangedTables(mine, harness.SnapshotTenant(t, tn.TenantID))
			if name == "revoked" {
				changed = slices.DeleteFunc(changed, func(table string) bool { return table == "api_key" })
			}
			harness.Equal(t, "tables changed", len(changed), 0)
			before.AssertUnchanged(t, f.w)
		})
	}
}

// AC6
func (f *appScoreSuite) environments(t *testing.T) {
	tn := f.tenant(t, "app-env")
	second := harness.SeedEnvironment(t, tn.Tenant, "second")
	other := f.tenant(t, "app-env-other")
	f.accept(t, tn.Secret, entry(7, "correctness", map[string]any{"number": 0.2}))
	mine := scoreRows(t, tn.EnvironmentID)
	theirs := harness.SnapshotTenant(t, tn.TenantID)

	// the same trace, field and author with the key of another organization is a score of its own there
	f.accept(t, other.Secret, entry(7, "correctness", map[string]any{"number": 0.9}))
	harness.AssertUnchanged(t, tn.TenantID, theirs)
	f.accept(t, second.Secret, entry(7, "correctness", map[string]any{"number": 0.4}))

	harness.Equal(t, "rows of the first environment", scoreRows(t, tn.EnvironmentID), mine)
	for env, want := range map[string]float64{second.EnvironmentID: 0.4, other.EnvironmentID: 0.9} {
		row := harness.Only(t, scoreRows(t, env), "rows of "+env)
		harness.Equal(t, "value", harness.Deref(t, row.ValueNum, "value_num"), want)
		harness.Equal(t, "current", row.SupersededAt, nil)
	}
}
