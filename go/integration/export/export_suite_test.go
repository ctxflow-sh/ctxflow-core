//go:build integration

// Package export tests the export of a project: the NDJSON and CSV files, who may ask for them, what they hold and the
// daily limit.
package export

import (
	"encoding/csv"
	"encoding/json"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

const (
	// awkward is a text with a comma, quotes and a newline: it must survive the CSV round trip.
	awkward = "a,b \"quoted\"\nsecond line"
	// formula starts like a spreadsheet formula: CSV prefixes it with a quote, NDJSON keeps it.
	formula = `=HYPERLINK("http://x")`
)

// eventColumns and textColumns are the CSV header of type=events and type=text: the fields of an event and a text line, in
// order.
var (
	eventColumns = []string{
		"environment_id", "seq", "kind", "received_at", "event_time", "trace_id", "span_id", "hash",
		"prev_hash", "content_hash", "redacted_at", "payload",
	}
	textColumns = []string{
		"environment_id", "seq", "trace_id", "span_id", "location", "position", "key", "value", "bytes",
		"truncated", "received_at", "expired_at",
	}
)

// suite is a server and what its cases share.
type suite struct {
	s *harness.Server
}

// exportPath is the export route of a project, with the query.
func exportPath(projectID, query string) string {
	return harness.ProjectsPath + "/" + projectID + "/export" + query
}

// get downloads the export of a project as cred.
func (f *suite) get(t *testing.T, cred harness.Credential, projectID, query string) harness.Resp {
	t.Helper()
	return harness.Get(t, f.s, cred, exportPath(projectID, query))
}

// lines downloads the NDJSON export as cred and decodes it, with the shape of every line checked.
func (f *suite) lines(t *testing.T, cred harness.Credential, projectID string) []harness.ExportLine {
	t.Helper()
	return harness.ParseExportLines(t, string(f.get(t, cred, projectID, "").RequireStatus(t, http.StatusOK).Body))
}

// ingest posts count spans whose ids start with the hex prefix, each with an input text, so span_text gets rows. Without
// text each span gets "<prefix> text <i>".
func (f *suite) ingest(t *testing.T, tenant harness.Tenant, prefix string, count int, text string) {
	t.Helper()
	texts := make([]harness.InputText, count)
	for i := range texts {
		value := text
		if value == "" {
			value = prefix + " text " + strconv.Itoa(i)
		}
		texts[i] = harness.InputText{SpanID: prefix + strings.Repeat("0", 16-len(prefix)-len(strconv.FormatInt(int64(i), 16))) + strconv.FormatInt(int64(i), 16), Text: value}
	}
	harness.IngestOK(t, f.s, tenant.Secret, harness.InputTextRequest("export-it", texts...))
}

// parseCSV reads an RFC 4180 body: quoted fields, doubled quotes, CRLF or LF records. It returns the header and the
// records, and fails the test when the body has no header.
func parseCSV(t *testing.T, body []byte) (header []string, records [][]string) {
	t.Helper()
	r := csv.NewReader(strings.NewReader(string(body)))
	r.FieldsPerRecord = -1
	rows, err := r.ReadAll()
	if err != nil {
		t.Fatalf("the body is not CSV: %v\n%s", err, body)
	}
	return harness.First(t, rows, "CSV records"), rows[1:]
}

// column is the index of a column name in a header.
func column(t *testing.T, header []string, name string) int {
	t.Helper()
	for i, h := range header {
		if h == name {
			return i
		}
	}
	t.Fatalf("no column %q in %v", name, header)
	return -1
}

// assertEnvelope checks an error of the export route: the envelope has the code and the status, and the route is outside
// the contract, so its errors are not declared and defined is false.
func assertEnvelope(t *testing.T, res harness.Resp, status int, code string) {
	t.Helper()
	if e := harness.AssertCode(t, res, status, code); e.Defined {
		t.Errorf("%s: the export route is outside the contract, so defined is false: %s", code, res.Body)
	}
}

var (
	ndjsonDisposition = regexp.MustCompile(`^attachment; filename="export-a-\d{4}-\d{2}-\d{2}\.ndjson"$`)
	csvDisposition    = regexp.MustCompile(`^attachment; filename="export-csv-events-\d{4}-\d{2}-\d{2}\.csv"$`)
)

// TestProjectExportNDJSON checks the export of a project as NDJSON and as CSV.
func TestProjectExportNDJSON(t *testing.T) {
	f := &suite{s: harness.StartServer(t)}
	t.Run("counts match what was ingested and nothing of another project appears", f.counts)
	t.Run("CSV: events and text tables, awkward values round-trip, bad query is 400", f.csv)
	t.Run("export: owner and admin get 200, member and viewer 403", f.roles)
}

func (f *suite) counts(t *testing.T) {
	a1 := harness.SeedTenant(t, "export-a")
	a2 := harness.SeedEnvironment(t, a1, "staging")
	b := harness.SeedTenant(t, "export-b")
	// 1,100 spans in one environment: more than one page of the export.
	f.ingest(t, a1, "aa", 1100, "")
	f.ingest(t, a2, "ab", 3, awkward)
	f.ingest(t, b, "bb", 4, "")
	cred := harness.Credential{Cookie: harness.SeedSession(t, a1)}

	res := f.get(t, cred, a1.ProjectID, "").RequireStatus(t, http.StatusOK)
	if got := res.Header.Get("Content-Type"); !strings.Contains(got, "application/x-ndjson") {
		t.Errorf("content-type %q, want application/x-ndjson", got)
	}
	if got := res.Header.Get("Content-Disposition"); !ndjsonDisposition.MatchString(got) {
		t.Errorf("content-disposition %q", got)
	}
	body := string(res.Body)
	lines := harness.ParseExportLines(t, body)
	first, last := harness.First(t, lines, "export lines"), lines[len(lines)-1]
	harness.Equal(t, "first line", first.Type, "manifest")
	harness.Equal(t, "last line", last.Type, "end")

	events := harness.Select(lines, func(l harness.ExportLine) bool { return l.Type == "event" })
	texts := harness.Select(lines, func(l harness.ExportLine) bool { return l.Type == "text" })
	harness.Equal(t, "event lines", len(events), harness.One[int](t, `select count(*)::int from evidence_event where project_id = $1`, a1.ProjectID))
	harness.Equal(t, "text lines", len(texts), harness.One[int](t, `select count(*)::int from span_text where project_id = $1`, a1.ProjectID))
	// One ledger event per span, plus the resource and scope events.
	harness.Equal(t, "span events", len(harness.Select(events, func(e harness.ExportLine) bool { return e.Kind == "span" })), 1103)
	harness.Equal(t, "text lines", len(texts), 1103)
	harness.Equal(t, "end counts", last.Counts, harness.ExportCounts{Event: len(events), Text: len(texts)})
	harness.Equal(t, "manifest project", first.Project.ID, a1.ProjectID)
	harness.Equal(t, "manifest environments",
		slices.Sorted(slices.Values(harness.Pluck(first.Environments, func(e harness.ExportEnvEntry) string { return e.ID }))),
		slices.Sorted(slices.Values([]string{a1.EnvironmentID, a2.EnvironmentID})))

	assertSeqGapless(t, events, a1, a2)
	assertNothingOf(t, body, lines, b, a1, a2)
}

// assertSeqGapless checks that, per environment, seq is ascending and gapless from 1.
func assertSeqGapless(t *testing.T, events []harness.ExportLine, envs ...harness.Tenant) {
	t.Helper()
	for _, env := range envs {
		mine := harness.Select(events, func(e harness.ExportLine) bool { return e.EnvironmentID == env.EnvironmentID })
		for i, e := range mine {
			if e.Seq != i+1 {
				t.Fatalf("environment %s: event %d has seq %d, want %d", env.EnvironmentID, i, e.Seq, i+1)
			}
		}
	}
}

// assertNothingOf checks that the export holds nothing of the project other, and that every event and text line is of
// one of the environments of the project.
func assertNothingOf(t *testing.T, body string, lines []harness.ExportLine, other harness.Tenant, envs ...harness.Tenant) {
	t.Helper()
	for _, unwanted := range []string{other.EnvironmentID, other.ProjectID, "bb text"} {
		if strings.Contains(body, unwanted) {
			t.Errorf("the export holds %q of the other project", unwanted)
		}
	}
	for _, l := range harness.Select(lines, func(l harness.ExportLine) bool { return l.Type == "event" || l.Type == "text" }) {
		if !slices.ContainsFunc(envs, func(e harness.Tenant) bool { return e.EnvironmentID == l.EnvironmentID }) {
			t.Fatalf("a line of environment %s, which is not of the project", l.EnvironmentID)
		}
	}
}

func (f *suite) csv(t *testing.T) {
	a1 := harness.SeedTenant(t, "export-csv")
	a2 := harness.SeedEnvironment(t, a1, "staging")
	f.ingest(t, a1, "ca", 5, "")
	f.ingest(t, a2, "cb", 2, awkward)
	f.ingest(t, a1, "cc", 1, formula)
	cred := harness.Credential{Cookie: harness.SeedSession(t, a1)}

	events := f.get(t, cred, a1.ProjectID, "?format=csv&type=events")
	harness.Equal(t, "content-type", events.Header.Get("Content-Type"), "text/csv; charset=utf-8")
	if got := events.Header.Get("Content-Disposition"); !csvDisposition.MatchString(got) {
		t.Errorf("content-disposition %q", got)
	}
	header, eventRows := parseCSV(t, events.Body)
	harness.Equal(t, "events header", header, eventColumns)
	harness.Equal(t, "event rows", len(eventRows), harness.One[int](t, `select count(*)::int from evidence_event where project_id = $1`, a1.ProjectID))
	payload := column(t, eventColumns, "payload")
	for _, r := range eventRows {
		if len(r) != len(eventColumns) {
			t.Fatalf("a row has %d columns, want %d: %q", len(r), len(eventColumns), r)
		}
		if !json.Valid([]byte(r[payload])) {
			t.Fatalf("the payload is not JSON: %q", r[payload])
		}
	}

	text := f.get(t, cred, a1.ProjectID, "?format=csv&type=text")
	if got := text.Header.Get("Content-Disposition"); !strings.Contains(got, "-text-") {
		t.Errorf("content-disposition %q has no -text-", got)
	}
	textHeader, textRows := parseCSV(t, text.Body)
	harness.Equal(t, "text header", textHeader, textColumns)
	harness.Equal(t, "text rows", len(textRows), 8)
	value := column(t, textColumns, "value")
	valueCount := func(want string) int {
		return len(harness.Select(textRows, func(r []string) bool { return len(r) > value && r[value] == want }))
	}
	harness.Equal(t, "awkward values", valueCount(awkward), 2)
	harness.Equal(t, "formula values", valueCount("'"+formula), 1)

	for _, q := range []string{"?format=csv", "?format=xml", "?format=csv&type=nope"} {
		harness.Equal(t, q, f.get(t, cred, a1.ProjectID, q).Status, http.StatusBadRequest)
	}
}

func (f *suite) roles(t *testing.T) {
	tenant := harness.SeedTenant(t, "export-roles")
	for _, c := range []struct {
		role harness.Role
		want int
	}{{harness.RoleOwner, http.StatusOK}, {harness.RoleAdmin, http.StatusOK}, {harness.RoleMember, http.StatusForbidden}, {harness.RoleViewer, http.StatusForbidden}} {
		cred := harness.Credential{Cookie: harness.SeedMember(t, tenant, harness.MemberOpts{Role: c.role}).Cookie}
		harness.Equal(t, string(c.role), f.get(t, cred, tenant.ProjectID, "").Status, c.want)
	}
}
