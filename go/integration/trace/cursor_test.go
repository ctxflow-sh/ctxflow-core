//go:build integration

package trace

import (
	"encoding/base64"
	"encoding/json"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

func TestTraceCursors(t *testing.T) {
	e := suite{s: harness.StartServer(t)}
	t.Run("emits bounded v2 cursors and rejects invalid, stale or cross-endpoint sort anchors before maintenance", e.cursors)
}

// encodeCursor writes a cursor as the API does: JSON in base64url, without padding.
func encodeCursor(t *testing.T, value any) string {
	t.Helper()
	data, err := json.Marshal(value)
	if err != nil {
		t.Fatalf("encode cursor: %v", err)
	}
	return base64.RawURLEncoding.EncodeToString(data)
}

// decodeCursor reads a cursor of the API.
func decodeCursor(t *testing.T, cursor string) map[string]any {
	t.Helper()
	data, err := base64.RawURLEncoding.DecodeString(cursor)
	if err != nil {
		t.Fatalf("cursor %q: %v", cursor, err)
	}
	var out map[string]any
	if err := json.Unmarshal(data, &out); err != nil {
		t.Fatalf("cursor %q: %v", cursor, err)
	}
	return out
}

// with returns a copy of the cursor with the key set.
func with(cursor map[string]any, key string, value any) map[string]any {
	out := map[string]any{}
	maps.Copy(out, cursor)
	out[key] = value
	return out
}

// rejects requires the path to answer 400.
func (e suite) rejects(t *testing.T, o owned, path, what string) {
	t.Helper()
	if r := harness.Get(t, e.s, o.cred, path); r.Status != http.StatusBadRequest {
		t.Errorf("%s: GET %s -> %d, want 400: %s", what, path, r.Status, r.Body)
	}
}

func (e suite) cursors(t *testing.T) {
	o := setup(t, "cursor-v2")
	longName, longService := "LongName"+strings.Repeat("n", 2200), "LongService"+strings.Repeat("s", 2200)
	e.uploadFrom(t, o.tenant, longService, makeSpan(301, 31, named(longName)))
	e.uploadFrom(t, o.tenant, longService+"z", makeSpan(302, 32, named(longName+"z")))
	type receipt struct {
		At time.Time `db:"received_at"`
	}
	persisted := harness.Rows[receipt](t, `select received_at from span where tenant_id = $1 order by received_at`, o.tenant.TenantID)
	if len(persisted) != 2 {
		t.Fatalf("%d span rows, want 2", len(persisted))
	}
	from, to := harness.ISOText(persisted[0].At.Add(-time.Second)), harness.ISOText(persisted[1].At.Add(time.Second))
	window := "&from=" + url.QueryEscape(from) + "&to=" + url.QueryEscape(to)
	for _, endpoint := range []string{"spans", "traces"} {
		for _, sort := range []string{"newest", "oldest", "duration_desc"} {
			e.legacyCursor(t, o, endpoint, sort, from, to, window)
		}
		for _, sort := range []string{"name_asc", "service_asc"} {
			e.v2Cursor(t, o, endpoint, sort, longName, longService, window)
		}
		wrongSort := "status_asc"
		if endpoint == "spans" {
			wrongSort = "spans_asc"
		}
		e.rejects(t, o, base(o.tenant)+"/"+endpoint+"?sort="+wrongSort, endpoint+" "+wrongSort)
	}
	e.cursorOfDeletedAnchor(t, o)
	for _, endpoint := range []string{"spans", "traces"} {
		for _, sort := range []string{"name_asc", "service_asc"} {
			for _, mutation := range []string{"missing", "changed"} {
				e.staleAnchor(t, endpoint, sort, mutation)
			}
		}
	}
}

// legacyCursor requires that a version 1 cursor is no longer read: it gets the invalid-cursor error.
func (e suite) legacyCursor(t *testing.T, o owned, endpoint, sort, from, to, window string) {
	t.Helper()
	path := base(o.tenant) + "/" + endpoint + "?sort=" + sort + "&limit=1" + window
	first := e.page(t, o.cred, path)
	last := harness.First(t, first.Items, endpoint)
	requireCursor(t, first)
	value, ref, typ := any(last.ReceivedAt), last.SpanRef, "span"
	switch {
	case sort == "duration_desc":
		value = last.DurationMs
	case endpoint == "traces":
		value = last.LastReceivedAt
	}
	if endpoint == "traces" {
		ref, typ = last.TraceRef, "trace"
	}
	filters, err := json.Marshal(map[string]string{"sort": sort})
	if err != nil {
		t.Fatal(err)
	}
	old := encodeCursor(t, map[string]any{
		"v": 1, "environmentId": o.tenant.EnvironmentID, "type": typ, "window": map[string]string{"from": from, "to": to},
		"filters": string(filters), "sort": sort, "value": value, "ref": ref,
	})
	r := harness.Get(t, e.s, o.cred, path+"&cursor="+url.QueryEscape(old))
	harness.AssertCode(t, r, http.StatusBadRequest, "VALIDATION")
}

// v2Cursor requires that the cursor of a sort by text is bounded and holds none of the text, that it pages on, and that
// a changed cursor, sort or query is refused.
func (e suite) v2Cursor(t *testing.T, o owned, endpoint, sort, longName, longService, window string) {
	t.Helper()
	const q = "Long"
	path := base(o.tenant) + "/" + endpoint + "?sort=" + sort + "&q=" + q + "&limit=1" + window
	first := e.page(t, o.cred, path)
	cursor := requireCursor(t, first)
	if len(cursor) > 2000 {
		t.Errorf("%s %s: cursor of %d characters", endpoint, sort, len(cursor))
	}
	decoded := decodeCursor(t, cursor)
	harness.Equal(t, "cursor version", decoded["v"], 2.0)
	text, err := json.Marshal(decoded)
	if err != nil {
		t.Fatal(err)
	}
	for _, leaked := range []string{longName, longService, q} {
		if strings.Contains(string(text), leaked) {
			t.Errorf("%s %s: the cursor holds %.20q", endpoint, sort, leaked)
		}
	}
	harness.Equal(t, "second page", len(e.page(t, o.cred, path+"&cursor="+url.QueryEscape(cursor)).Items), 1)
	otherType := "trace"
	if endpoint == "traces" {
		otherType = "span"
	}
	for name, malformed := range map[string]map[string]any{
		"version 3": with(decoded, "v", 3), "other type": with(decoded, "type", otherType),
		"NaN key": with(decoded, "key", map[string]any{"kind": "number", "value": "NaN"}),
	} {
		e.rejects(t, o, path+"&cursor="+url.QueryEscape(encodeCursor(t, malformed)), endpoint+" "+sort+" "+name)
	}
	e.rejects(t, o, strings.Replace(path, "sort="+sort, "sort=name_desc", 1)+"&cursor="+url.QueryEscape(cursor), endpoint+" "+sort+" other sort")
	e.rejects(t, o, strings.Replace(path, "q=Long", "q=other", 1)+"&cursor="+url.QueryEscape(cursor), endpoint+" "+sort+" other query")
}

// cursorOfDeletedAnchor requires that a cursor whose anchor row is gone is refused, and that the refusal changes no
// maintenance state: the rebuild cursor stays where it was.
func (e suite) cursorOfDeletedAnchor(t *testing.T, o owned) {
	t.Helper()
	path := base(o.tenant) + "/spans?sort=name_asc&limit=1"
	first := e.page(t, o.cred, path)
	anchor := harness.First(t, first.Items, "spans")
	args := []any{o.tenant.TenantID, o.tenant.ProjectID, o.tenant.EnvironmentID}
	harness.Exec(t, `update span_rebuild_cursor set last_seq = 0 where `+cursorOf, args...)
	before := lastSeq(t, o.tenant)
	harness.Exec(t, `delete from span where tenant_id = $1 and trace_ref = $2 and span_ref = $3`, o.tenant.TenantID, anchor.TraceRef, anchor.SpanRef)
	e.rejects(t, o, path+"&cursor="+url.QueryEscape(requireCursor(t, first)), "cursor of a deleted anchor")
	harness.Equal(t, "rebuild cursor", lastSeq(t, o.tenant), before)
}

// anchorFacts are the name and service of the span row of an anchor.
type anchorFacts struct {
	Name    string `db:"name"`
	Service string `db:"service_name"`
}

// staleAnchor requires that a cursor whose anchor was deleted ("missing") or whose sorted column changed ("changed")
// is refused, and that the refusal leaves the rebuild cursor as it was.
func (e suite) staleAnchor(t *testing.T, endpoint, sort, mutation string) {
	t.Helper()
	o := setup(t, "stale-"+endpoint+"-"+strings.ReplaceAll(sort, "_", "-")+"-"+mutation)
	e.uploadFrom(t, o.tenant, "a-service", makeSpan(401, 41, named("a-first")))
	e.uploadFrom(t, o.tenant, "z-service", makeSpan(402, 42, named("z-second")))
	// Sorts by name and service accept a window of at most one day (`sort_window_too_long`). One clock read: two reads
	// can be 1 ms apart and make the window 1 day + 1 ms.
	now := time.Now()
	from, to := now.Add(-12*time.Hour).UTC(), now.Add(12*time.Hour).UTC()
	requestPath := base(o.tenant) + "/" + endpoint + "?sort=" + sort + "&limit=1&from=" + url.QueryEscape(harness.ISOText(from)) + "&to=" + url.QueryEscape(harness.ISOText(to))
	issued := e.page(t, o.cred, requestPath)
	cursor := requireCursor(t, issued)
	anchor := harness.First(t, issued.Items, endpoint)
	harness.Equal(t, "anchor trace", anchor.TraceID, traceHex(401))
	scope := `tenant_id = $1 and project_id = $2 and environment_id = $3 and trace_ref = $4`
	args := []any{o.tenant.TenantID, o.tenant.ProjectID, o.tenant.EnvironmentID, anchor.TraceRef}
	if mutation == "missing" {
		harness.Exec(t, `delete from span where `+scope, args...)
	} else {
		window := ` and received_at >= $5 and received_at < $6`
		windowArgs := append(slices.Clone(args), from, to)
		original := harness.Rows[anchorFacts](t, `select name, service_name from span where `+scope+window, windowArgs...)
		harness.Equal(t, "original", original, []anchorFacts{{"a-first", "a-service"}})
		e.uploadFrom(t, o.tenant, "zz-service", makeSpan(401, 41, named("zz-changed")))
		changed := harness.Rows[anchorFacts](t, `select name, service_name from span where `+scope+window+` and not exists (
			select 1 from span later where later.tenant_id = span.tenant_id and later.project_id = span.project_id
				and later.environment_id = span.environment_id and later.trace_id = span.trace_id and later.span_id = span.span_id
				and later.seq > span.seq)`, windowArgs...)
		harness.Equal(t, "changed", changed, []anchorFacts{{"zz-changed", "zz-service"}})
	}
	harness.Exec(t, `update span_rebuild_cursor set last_seq = 0 where `+cursorOf, o.tenant.TenantID, o.tenant.ProjectID, o.tenant.EnvironmentID)
	snapshot := lastSeq(t, o.tenant)
	e.rejects(t, o, requestPath+"&cursor="+url.QueryEscape(cursor), endpoint+" "+sort+" "+mutation)
	harness.Equal(t, endpoint+" "+sort+" "+mutation+": rebuild cursor", lastSeq(t, o.tenant), snapshot)
}
