//go:build integration

package trace

import (
	"cmp"
	"fmt"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

func TestTraceSorting(t *testing.T) {
	e := suite{s: harness.StartServer(t)}
	t.Run("globally sorts every supported span and trace column before keyset pagination", e.sortsEveryColumn)
}

// fixture is a span of the sorting test: the labels of its trace and span, what the explorer sorts by and its OTLP status.
type fixture struct {
	trace, span int
	name        string
	// service is "" for a span of a resource with no service.name.
	service string
	status  int
	// duration is the length in ms; nil: the span ends at 0.
	duration *int
}

// statusNames are the status names of the OTLP status codes.
var statusNames = []string{"unset", "ok", "error"}

// ends is the end of the fixture in OTLP nanoseconds (the spans start at 1700000000 s).
func (f fixture) ends() string {
	if f.duration == nil {
		return "0"
	}
	return strconv.FormatInt(1_700_000_000_000_000_000+int64(*f.duration)*1_000_000, 10)
}

// sortRow is a span, or a trace, as the sorting test expects the explorer to rank it.
type sortRow struct {
	ref      string
	name     string
	service  string
	status   string
	duration *int
	received int64
	spans    int
	errors   int
}

// key is the value of the column of the row: nil, a string or a number.
func (r sortRow) key(column string) any {
	switch column {
	case "received":
		return float64(r.received)
	case "duration":
		if r.duration == nil {
			return nil
		}
		return float64(*r.duration)
	case "name":
		return r.name
	case "service":
		if r.service == "" {
			return nil
		}
		return r.service
	case "status":
		return r.status
	case "spans":
		return float64(r.spans)
	}
	return float64(r.errors)
}

// ordering is a sort of the explorer: its parameter, the column and the direction (1 ascending, -1 descending).
type ordering struct {
	sort, column string
	direction    int
}

var (
	commonOrderings = []ordering{
		{"newest", "received", -1},
		{"oldest", "received", 1},
		{"duration_desc", "duration", -1},
		{"duration_asc", "duration", 1},
		{"name_asc", "name", 1},
		{"name_desc", "name", -1},
		{"service_asc", "service", 1},
		{"service_desc", "service", -1},
	}
	spanOrderings  = append(slices.Clone(commonOrderings), ordering{"status_asc", "status", 1}, ordering{"status_desc", "status", -1})
	traceOrderings = append(slices.Clone(commonOrderings), ordering{"spans_asc", "spans", 1}, ordering{"spans_desc", "spans", -1},
		ordering{"errors_asc", "errors", 1}, ordering{"errors_desc", "errors", -1})
)

// compareKeys orders two column values: a missing value sorts last whatever the direction, text is compared in lower
// case, numbers as numbers; refs break ties.
func compareKeys(a, b sortRow, o ordering, rank map[string]int) int {
	av, bv := a.key(o.column), b.key(o.column)
	if av == nil || bv == nil {
		switch av {
		case bv:
			return cmp.Compare(rank[a.ref], rank[b.ref])
		case nil:
			return 1
		}
		return -1
	}
	var c int
	if as, ok := av.(string); ok {
		c = strings.Compare(strings.ToLower(as), strings.ToLower(bv.(string)))
	} else {
		c = cmp.Compare(av.(float64), bv.(float64))
	}
	if c == 0 {
		return cmp.Compare(rank[a.ref], rank[b.ref])
	}
	return o.direction * c
}

// spanRowOf is a span row of the database: the refs and the receipt time.
type spanRowOf struct {
	TraceID    string    `db:"trace_id"`
	SpanID     string    `db:"span_id"`
	TraceRef   string    `db:"trace_ref"`
	SpanRef    string    `db:"span_ref"`
	ReceivedAt time.Time `db:"received_at"`
}

// sortFixtures are the spans of the sorting test: five in their own traces, then spans 26 and 27 in the trace 201.
func sortFixtures() (single []fixture, extra []fixture, tied []fixture) {
	single = []fixture{
		{201, 21, "Alpha", "Zulu", 2, new(1000)},
		{202, 22, "alpha", "beta", 1, new(1000)},
		{203, 23, "B" + strings.Repeat("x", 2100), "Long" + strings.Repeat("s", 2100), 0, new(3000)},
		{204, 24, "zeta", "", 2, nil},
		{205, 25, "Gamma", "beta", 1, new(2000)},
	}
	extra = []fixture{
		{201, 26, "omega", "Zulu", 2, new(1000)},
		{201, 27, "Aardvark", "Aardvark service", 1, new(1000)},
	}
	tied = []fixture{{206, 28, "Tie", "tie", 1, new(1000)}, {207, 29, "tie", "tie", 1, new(1000)}}
	return single, extra, tied
}

// rowsOf are the spans of the fixtures as the explorer ranks them, with the receipt time of their span row.
func rowsOf(fixtures []fixture, byID map[string]spanRowOf) []sortRow {
	rows := make([]sortRow, len(fixtures))
	for i, f := range fixtures {
		db := byID[spanHex(f.span)]
		rows[i] = sortRow{
			ref: db.SpanRef, name: f.name, service: f.service, status: statusNames[f.status], duration: f.duration,
			received: db.ReceivedAt.UnixMilli(), spans: 1,
		}
		if f.status == 2 {
			rows[i].errors = 1
		}
	}
	return rows
}

// tracesOf are the traces of the fixtures as the explorer ranks them: a trace is named and served as its first span by
// name, and the trace 201 holds three spans, two of them failed.
func tracesOf(fixtures []fixture, all []spanRowOf) []sortRow {
	var rows []sortRow
	for _, f := range fixtures {
		if f.trace == 201 && f.span != 21 {
			continue
		}
		var members []spanRowOf
		var received int64
		for _, row := range all {
			if row.TraceID == traceHex(f.trace) {
				members = append(members, row)
				received = max(received, row.ReceivedAt.UnixMilli())
			}
		}
		row := sortRow{
			ref: members[0].TraceRef, name: f.name, service: f.service, duration: f.duration, received: received, spans: len(members),
		}
		switch {
		case f.trace == 201:
			row.name, row.service, row.errors = "Aardvark", "Aardvark service", 2
		case f.status == 2:
			row.errors = len(members)
		}
		rows = append(rows, row)
	}
	return rows
}

// pagedRefs reads the explorer sorted by sort, two items to a page, and returns the refs in order; the test fails when
// the pages go on past the number of items there are.
func (e suite) pagedRefs(t *testing.T, o owned, endpoint, sortName string, total int) []string {
	t.Helper()
	var refs []string
	cursor := ""
	for {
		path := fmt.Sprintf("%s/%s?sort=%s&limit=2", base(o.tenant), endpoint, sortName)
		if cursor != "" {
			path += "&cursor=" + url.QueryEscape(cursor)
		}
		p := e.page(t, o.cred, path)
		for _, it := range p.Items {
			refs = append(refs, map[string]string{"spans": it.SpanRef, "traces": it.TraceRef}[endpoint])
		}
		if len(refs) > total {
			t.Fatalf("%s %s: more than %d items", endpoint, sortName, total)
		}
		if p.NextCursor == nil {
			return refs
		}
		cursor = *p.NextCursor
	}
}

func (e suite) sortsEveryColumn(t *testing.T) {
	o := setup(t, "sorting")
	single, extra, tied := sortFixtures()
	for _, f := range single {
		e.uploadFrom(t, o.tenant, f.service, makeSpan(f.trace, f.span, named(f.name), withStatus(f.status), endingAt(f.ends())))
	}
	e.uploadFrom(t, o.tenant, "Zulu", makeSpan(201, 26, named("omega"), withStatus(2)))
	e.uploadFrom(t, o.tenant, "Aardvark service", makeSpan(201, 27, named("Aardvark"), withStatus(1)))
	e.uploadFrom(t, o.tenant, "tie", makeSpan(206, 28, named("Tie")), makeSpan(207, 29, named("tie")))
	all := harness.Rows[spanRowOf](t, `select trace_id, span_id, trace_ref, span_ref, received_at from span where tenant_id = $1`, o.tenant.TenantID)
	if len(all) != 9 {
		t.Fatalf("%d span rows, want 9", len(all))
	}
	byID := map[string]spanRowOf{}
	for _, row := range all {
		byID[row.SpanID] = row
	}
	if a, b := byID[spanHex(28)], byID[spanHex(29)]; a.ReceivedAt.UnixMilli() != b.ReceivedAt.UnixMilli() {
		t.Errorf("the tied spans were received at %s and %s", a.ReceivedAt, b.ReceivedAt)
	}
	representatives := e.page(t, o.cred, base(o.tenant)+"/traces?traceId="+traceHex(201))
	rep := harness.First(t, representatives.Items, "trace 201")
	harness.Equal(t, "trace 201", item{SpanCount: rep.SpanCount, ErrorCount: rep.ErrorCount, SpanNames: rep.SpanNames, ServiceNames: rep.ServiceNames},
		item{SpanCount: 3, ErrorCount: 2, SpanNames: []string{"Aardvark", "Alpha", "omega"}, ServiceNames: []string{"Aardvark service", "Zulu"}})

	fixtures := slices.Concat(single, extra, tied)
	for _, c := range []struct {
		endpoint  string
		rows      []sortRow
		orderings []ordering
		refs      string
	}{
		{"spans", rowsOf(fixtures, byID), spanOrderings, `select span_ref as ref from span where tenant_id = $1 order by span_ref`},
		{
			"traces", tracesOf(slices.Concat(single, tied), all), traceOrderings,
			`select distinct trace_ref as ref from span where tenant_id = $1 order by ref`,
		},
	} {
		ranked := harness.Rows[string](t, c.refs, o.tenant.TenantID)
		rank := map[string]int{}
		for i, ref := range ranked {
			rank[ref] = i
		}
		for _, ord := range c.orderings {
			expected := slices.Clone(c.rows)
			slices.SortFunc(expected, func(a, b sortRow) int { return compareKeys(a, b, ord, rank) })
			want := make([]string, len(expected))
			for i, row := range expected {
				want[i] = row.ref
			}
			got := e.pagedRefs(t, o, c.endpoint, ord.sort, len(want))
			harness.Equal(t, c.endpoint+" "+ord.sort, got, want)
			if distinct := len(slices.Compact(slices.Sorted(slices.Values(got)))); distinct != len(want) {
				t.Errorf("%s %s: %d distinct refs among %d", c.endpoint, ord.sort, distinct, len(got))
			}
		}
	}
}
