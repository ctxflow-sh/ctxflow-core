//go:build integration

package cli

import (
	"fmt"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

// pageSize is small so that each list takes several pages.
const pageSize = 2

// The window holds everything the test sends now.
var (
	windowFrom = time.Now().Add(-24 * time.Hour).UTC().Format(time.RFC3339)
	windowTo   = time.Now().Add(24 * time.Hour).UTC().Format(time.RFC3339)
)

// pagedList is one paged command and the API request it stands for.
type pagedList struct {
	command []string
	// path and query are those of the API request.
	path  string
	query url.Values
	// list and cursor are where the answer holds the rows and the forward cursor.
	list, cursor []string
	// start is the flag that starts the walk at a given place.
	start string
	// rows is the number of rows the data holds.
	rows int
}

type pagesSuite struct {
	s *harness.Server
	w *harness.World
}

// TestAllPages checks that --all gives every row once, in the order of the API, for the three ways of paging and for a
// cursor inside a nested object.
func TestAllPages(t *testing.T) {
	s := harness.StartServer(t)
	f := &pagesSuite{s: s, w: harness.SeedWorld(t, s)}
	f.ingest(t)
	tenant := f.w.A.Tenant
	environment := []string{"--environment-id", tenant.EnvironmentID}
	window := []string{"--from", windowFrom, "--to", windowTo}
	ranged := func(pairs ...string) url.Values {
		q := url.Values{"from": {windowFrom}, "to": {windowTo}}
		for i := 0; i+1 < len(pairs); i += 2 {
			q.Set(pairs[i], pairs[i+1])
		}
		return q
	}

	t.Run("by nextCursor", func(t *testing.T) {
		f.walk(t, pagedList{
			command: slices.Concat([]string{"traces", "list-spans"}, environment, window),
			path:    tenant.API() + "/spans", query: ranged(),
			list: []string{"items"}, cursor: []string{"nextCursor"}, start: "--cursor", rows: 12,
		})
	})
	t.Run("by olderCursor", func(t *testing.T) {
		f.walk(t, pagedList{
			command: slices.Concat([]string{"ledger", "list-events"}, environment),
			path:    tenant.API() + "/ledger/events", query: url.Values{},
			list: []string{"events"}, cursor: []string{"olderCursor"}, start: "--cursor", rows: 12,
		})
	})
	t.Run("by nextOffset", func(t *testing.T) {
		f.walk(t, pagedList{
			command: slices.Concat([]string{"actions", "list-tool-targets", "--tool-name", "fetch"}, environment, window),
			path:    tenant.API() + "/actions/tools/targets", query: ranged("toolName", "fetch"),
			list: []string{"items"}, cursor: []string{"nextOffset"}, start: "--offset", rows: 5,
		})
	})
	t.Run("by a cursor in a nested object", func(t *testing.T) {
		f.walk(t, pagedList{
			command: slices.Concat([]string{"data", "get-record-detail", "--source", "crm", "--id", "c1"}, environment),
			path:    tenant.API() + "/data/record", query: url.Values{"source": {"crm"}, "id": {"c1"}},
			list: []string{"versions", "items"}, cursor: []string{"versions", "nextCursor"}, start: "--cursor", rows: 5,
		})
	})
	t.Run("as text, each row once", f.text)
}

// ingest sends five calls of the tool fetch to five destinations (two spans each), two more spans and five writes of
// the record crm/c1.
func (f *pagesSuite) ingest(t *testing.T) {
	t.Helper()
	var spans []harness.OTLPSpan
	for i := range 5 {
		spans = append(spans,
			harness.ToolSpan("fetch", harness.SpanOptions{Trace: 1, Span: 10 + i, From: i * 100, To: i*100 + 90}),
			harness.HTTPSpanTo(harness.SpanOptions{Trace: 1, Span: 20 + i, Parent: 10 + i, From: i*100 + 10, To: i*100 + 50},
				"/v1/things-"+strconv.Itoa(i)))
	}
	for i := range 2 {
		spans = append(spans, harness.NewSpan(harness.SpanOptions{Name: "extra-" + strconv.Itoa(i), Trace: 2, Span: 30 + i}))
	}
	secret := f.w.A.Tenant.Secret
	harness.IngestOK(t, f.s, secret, harness.RequestBody("paged", spans...))
	for i := range 5 {
		harness.IngestOK(t, f.s, secret, harness.PipelineBody(harness.PipelineSpan{
			Name: "data.write", Service: "crm-sync", Trace: 100 + i, Span: 200 + i,
			At:     harness.ReadDay1 + "T08:0" + strconv.Itoa(i) + ":00Z",
			Record: &harness.PipelineRecord{Source: "crm", IDs: []string{"c1"}, Versions: []string{"v" + strconv.Itoa(i)}},
		}))
	}
}

// read is the answer of the API to the list with the page size.
func (f *pagesSuite) read(t *testing.T, list pagedList, limit int) map[string]any {
	t.Helper()
	query := url.Values{"limit": {strconv.Itoa(limit)}}
	maps.Copy(query, list.query)
	cred := harness.Bearer(f.w.A.PersonalToken.Secret)
	return harness.API(t, f.s, cred, http.MethodGet, list.path+"?"+query.Encode(), nil).
		RequireStatus(t, http.StatusOK).Map(t)
}

// all runs the command of the list with --all --json and the extra flags.
func (f *pagesSuite) all(t *testing.T, list pagedList, extra ...string) map[string]any {
	t.Helper()
	args := slices.Concat(list.command, []string{"--all", "--limit", strconv.Itoa(pageSize), "--json"}, extra)
	return decodeOutput[map[string]any](t, run(t, client(f.s, f.w.A.PersonalToken.Secret), args...))
}

// walk compares --all with the whole list the API gives in one page.
func (f *pagesSuite) walk(t *testing.T, list pagedList) {
	t.Helper()
	whole := rowsAt(t, f.read(t, list, 100), list.list)
	if len(whole) < list.rows || len(whole) <= 2*pageSize {
		t.Fatalf("the data gives %d rows, want at least %d and more than two pages", len(whole), list.rows)
	}
	first := f.read(t, list, pageSize)
	next := valueAt(t, first, list.cursor)

	// the first answer, with its list completed and its forward cursor null: the rest stays as in the first page
	expected := f.read(t, list, pageSize)
	setAt(t, expected, list.list, whole)
	setAt(t, expected, list.cursor, nil)
	harness.Equal(t, "--all --json", f.all(t, list), expected)

	// --all starts at the cursor or offset given
	var from string
	switch v := next.(type) {
	case string:
		from = v
	case float64:
		from = strconv.FormatFloat(v, 'f', -1, 64)
	default:
		t.Fatalf("no forward cursor in the first page: %v", next)
	}
	harness.Equal(t, "rows of --all from the second page",
		rowsAt(t, f.all(t, list, list.start, from), list.list), whole[pageSize:])
}

func (f *pagesSuite) text(t *testing.T) {
	stdout := run(t, client(f.s, f.w.A.PersonalToken.Secret), "traces", "list-spans", "--all", "--limit", "2",
		"--environment-id", f.w.A.Tenant.EnvironmentID, "--from", windowFrom, "--to", windowTo)
	for _, name := range []string{"extra-0", "extra-1"} {
		harness.Equal(t, "rows of "+name, strings.Count(stdout, name), 1)
	}
}

// objectAt is the object that holds the last name of path.
func objectAt(t *testing.T, answer map[string]any, path []string) map[string]any {
	t.Helper()
	for _, name := range path[:len(path)-1] {
		inner, ok := answer[name].(map[string]any)
		if !ok {
			t.Fatalf("no object %s in %v", name, answer)
		}
		answer = inner
	}
	return answer
}

func valueAt(t *testing.T, answer map[string]any, path []string) any {
	t.Helper()
	value, ok := objectAt(t, answer, path)[path[len(path)-1]]
	if !ok {
		t.Fatalf("no %v in the answer", path)
	}
	return value
}

func setAt(t *testing.T, answer map[string]any, path []string, value any) {
	t.Helper()
	objectAt(t, answer, path)[path[len(path)-1]] = value
}

func rowsAt(t *testing.T, answer map[string]any, path []string) []any {
	t.Helper()
	rows, ok := valueAt(t, answer, path).([]any)
	if !ok {
		t.Fatalf("%v is not a list", path)
	}
	return rows
}

// TestAllPagesWithoutAWindow checks --all on an operation paged by offset that reads a default time window, when the
// user gives neither --from nor --to: every row comes once.
func TestAllPagesWithoutAWindow(t *testing.T) {
	// A page holds 200 tools: one more makes a second page.
	const tools = 201
	s := harness.StartServer(t)
	w := harness.SeedWorld(t, s)
	at := time.Now().Add(-time.Hour).UTC().Format(time.RFC3339)
	names := make([]string, tools)
	spans := make([]harness.OTLPSpan, tools)
	for i := range tools {
		names[i] = fmt.Sprintf("tool-%03d", i)
		spans[i] = harness.ToolSpan(names[i], harness.SpanOptions{At: at, Trace: 1, Span: 0x1000 + i})
	}
	harness.IngestOK(t, s, w.A.Tenant.Secret, harness.RequestBody("many-tools", spans...))

	first := harness.Get(t, s, harness.Bearer(w.A.PersonalToken.Secret), w.A.Tenant.API()+"/actions/tools").
		RequireStatus(t, http.StatusOK).Map(t)
	harness.Equal(t, "the data takes two pages", []any{first["toolCount"], first["nextOffset"]}, []any{float64(tools), 200.0})

	stdout := run(t, client(s, w.A.PersonalToken.Secret),
		"actions", "list-tool-stats", "--environment-id", w.A.Tenant.EnvironmentID, "--all", "--json")

	answer := decodeOutput[struct {
		Items []struct {
			ToolName string `json:"toolName"`
		} `json:"items"`
		NextOffset *int `json:"nextOffset"`
	}](t, stdout)
	got := make([]string, len(answer.Items))
	for i, item := range answer.Items {
		got[i] = item.ToolName
	}
	slices.Sort(got)
	harness.Equal(t, "tools, each once", got, names)
	harness.Equal(t, "forward cursor", answer.NextOffset, (*int)(nil))
}
