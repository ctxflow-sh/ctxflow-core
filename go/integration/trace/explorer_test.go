//go:build integration

package trace

import (
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

func TestTraceExplorer(t *testing.T) {
	e := suite{s: harness.StartServer(t)}
	t.Run("stores unknown OTLP spans atomically and returns safe resource/scope metadata", e.storesUnknownSpans)
	t.Run("filters every supported field on spans and traces and preserves full trace summaries", e.filters)
	t.Run("rejects malformed or mismatched explorer queries without database leakage", e.rejectsMalformed)
	t.Run("keeps the highest receipt sequence for duplicate and late spans", e.keepsLatestVersion)
	t.Run("returns observed trace detail for missing roots and bounds oversized trees", e.traceDetail)
}

// spanFacts are the facts of a span that the explorer shows besides its refs.
type spanFacts struct {
	TraceID, SpanID, Name, Kind, Status string
	ServiceName, ScopeName              *string
	ScopeVersion                        *string
	DurationMs                          *float64
}

func factsOf(it item) spanFacts {
	return spanFacts{
		TraceID: it.TraceID, SpanID: it.SpanID, Name: it.Name, Kind: it.Kind, Status: it.Status, ServiceName: it.ServiceName,
		ScopeName: it.ScopeName, ScopeVersion: it.ScopeVersion, DurationMs: it.DurationMs,
	}
}

// unsafeContent matches what the answer must not show: the content of a span.
var unsafeContent = regexp.MustCompile(`(?i)private-content-marker|attributes|payload`)

func (e suite) storesUnknownSpans(t *testing.T) {
	o := setup(t, "unknown-spans")
	e.upload(t, o.tenant, makeSpan(1, 1, marked("input.value", "private-content-marker"), withStatus(2)))
	if got := harness.Rows[int64](t, `select seq from evidence_event where tenant_id = $1 and kind = 'span'`, o.tenant.TenantID); len(got) != 1 {
		t.Errorf("%d span events in the ledger, want 1", len(got))
	}
	projected := harness.Rows[string](t, `select to_jsonb(s)::text from span s where tenant_id = $1`, o.tenant.TenantID)
	if len(projected) != 1 {
		t.Fatalf("%d span rows, want 1", len(projected))
	}
	if strings.Contains(projected[0], "private-content-marker") {
		t.Errorf("the span row holds the content of the span: %s", projected[0])
	}
	r := harness.Get(t, e.s, o.cred, base(o.tenant)+"/spans").RequireStatus(t, http.StatusOK)
	result := harness.Decode[itemPage](t, r)
	harness.Equal(t, "indexing state", result.Indexing.State, "ready")
	if len(result.Items) != 1 {
		t.Fatalf("%d spans, want 1: %s", len(result.Items), r.Body)
	}
	span := result.Items[0]
	harness.Equal(t, "span", factsOf(span), spanFacts{
		TraceID: traceHex(1), SpanID: spanHex(1), Name: "unknown-1", Kind: "server", Status: "error", ServiceName: new("checkout"),
		ScopeName: new("integration-scope"), ScopeVersion: new("1.2"), DurationMs: new(1000.0),
	})
	for _, ref := range []string{span.TraceRef, span.SpanRef} {
		if !refPattern.MatchString(ref) {
			t.Errorf("ref %q is not 22 characters of base64url", ref)
		}
	}
	if m := unsafeContent.Find(r.Body); m != nil {
		t.Errorf("the answer shows %q: %s", m, r.Body)
	}
}

// receivedAts lists the receipt times of the items.
func receivedAts(items []item) []string {
	return harness.Pluck(items, func(it item) string { return it.ReceivedAt })
}

// durationsOf lists the durations of the items; the test fails when one has none.
func durationsOf(t *testing.T, items []item) []float64 {
	t.Helper()
	return harness.Pluck(items, func(it item) float64 { return harness.Deref(t, it.DurationMs, "duration of "+it.Name) })
}

// sortedCopy returns the items sorted.
func sortedCopy(items []string, descending bool) []string {
	out := slices.Sorted(slices.Values(items))
	if descending {
		slices.Reverse(out)
	}
	return out
}

func (e suite) filters(t *testing.T) {
	o := setup(t, "filters")
	e.filterBasics(t, o)
	e.filterMatrix(t, o)
	e.filterCombinations(t, o)
}

// filterBasics sends four spans in three traces and reads pages, orders and the simple filters.
func (e suite) filterBasics(t *testing.T, o owned) {
	t.Helper()
	root := base(o.tenant)
	e.uploadFrom(t, o.tenant, "cart", makeSpan(10, 1, named("alpha"), withStatus(2)), makeSpan(10, 2, named("sibling")))
	e.uploadFrom(t, o.tenant, "billing", makeSpan(11, 3, named("beta"), endingAt(harness.SpanNanos(3000))))
	e.uploadFrom(t, o.tenant, "shipping", makeSpan(12, 4, named("gamma"), endingAt(harness.SpanNanos(2000))))
	first := e.page(t, o.cred, root+"/spans?limit=1&sort=newest")
	if len(first.Items) != 1 {
		t.Fatalf("%d spans in a page of limit 1", len(first.Items))
	}
	second := e.page(t, o.cred, root+"/spans?limit=1&sort=newest&cursor="+url.QueryEscape(requireCursor(t, first)))
	harness.Equal(t, "window of the second page", second.Window, first.Window)
	if got := harness.First(t, second.Items, "second page").SpanRef; got == first.Items[0].SpanRef {
		t.Errorf("the second page repeats the span %s", got)
	}
	oldest, newest := e.page(t, o.cred, root+"/spans?sort=oldest"), e.page(t, o.cred, root+"/spans?sort=newest")
	harness.Equal(t, "oldest first", receivedAts(oldest.Items), sortedCopy(receivedAts(oldest.Items), false))
	harness.Equal(t, "newest first", receivedAts(newest.Items), sortedCopy(receivedAts(newest.Items), true))
	harness.Equal(t, "durations by duration_desc", durationsOf(t, e.page(t, o.cred, root+"/spans?sort=duration_desc").Items),
		[]float64{3000, 2000, 1000, 1000})
	for _, query := range []string{"service=cart", "status=error", "q=alpha", "traceId=" + traceHex(10) + "&spanId=" + spanHex(1)} {
		filtered := e.page(t, o.cred, root+"/spans?"+query).Items
		if !slices.ContainsFunc(filtered, func(it item) bool { return it.Name == "alpha" }) {
			t.Errorf("%s: no span alpha in %d spans", query, len(filtered))
		}
		for _, it := range filtered {
			if query == "service=cart" && harness.Deref(t, it.ServiceName, "service of "+it.Name) != "cart" || query != "service=cart" && it.Name != "alpha" {
				t.Errorf("%s: the span %s of the service %v does not match", query, it.Name, it.ServiceName)
			}
		}
	}
	traces := e.page(t, o.cred, root+"/traces?q=alpha")
	if len(traces.Items) != 1 {
		t.Fatalf("%d traces for q=alpha, want 1", len(traces.Items))
	}
	harness.Equal(t, "trace of alpha", [3]any{traces.Items[0].TraceID, traces.Items[0].SpanCount, traces.Items[0].ErrorCount},
		[3]any{traceHex(10), 2, 1})
	traceFirst := e.page(t, o.cred, root+"/traces?limit=1")
	traceSecond := e.page(t, o.cred, root+"/traces?limit=1&cursor="+url.QueryEscape(requireCursor(t, traceFirst)))
	harness.Equal(t, "window of the second page of traces", traceSecond.Window, traceFirst.Window)
	if got := harness.First(t, traceSecond.Items, "second page of traces").TraceRef; got == harness.First(t, traceFirst.Items, "first page of traces").TraceRef {
		t.Errorf("the second page repeats the trace %s", got)
	}
}

// idsOf lists the span ids (endpoint spans) or the trace ids (endpoint traces) that the route answers for the query,
// sorted.
func (e suite) idsOf(t *testing.T, o owned, endpoint, query string) []string {
	t.Helper()
	items := e.page(t, o.cred, base(o.tenant)+"/"+endpoint+"?"+query).Items
	ids := harness.Pluck(items, func(it item) string {
		if endpoint == "spans" {
			return it.SpanID
		}
		return it.TraceID
	})
	slices.Sort(ids)
	return ids
}

// expectedIDs are the ids a query must answer: the span labels for the span list and the trace labels for the trace list.
func expectedIDs(endpoint string, spans, traces []int) []string {
	labels, id := traces, traceHex
	if endpoint == "spans" {
		labels, id = spans, spanHex
	}
	ids := harness.Pluck(labels, id)
	slices.Sort(ids)
	return ids
}

// filterMatrix adds spans of other services and statuses, and checks each filter on both lists.
func (e suite) filterMatrix(t *testing.T, o owned) {
	t.Helper()
	// A has cart/ok and billing/error; B has cart/error plus a sibling.
	e.uploadFrom(t, o.tenant, "cart", makeSpan(101, 11, named("cart-ok")))
	e.uploadFrom(t, o.tenant, "billing", makeSpan(101, 12, named("billing-error"), withStatus(2)))
	e.uploadFrom(t, o.tenant, "cart", makeSpan(102, 13, named("percent%_span"), withStatus(2)), makeSpan(102, 14, named("other-sibling"), withStatus(0)))
	e.uploadFrom(t, o.tenant, "decoy", makeSpan(103, 15, named("percentXXspan")))
	for _, endpoint := range []string{"spans", "traces"} {
		for _, c := range []struct {
			query         string
			spans, traces []int
		}{
			{"service=cart", []int{1, 2, 11, 13, 14}, []int{10, 101, 102}},
			{"status=unset", []int{14}, []int{102}},
			{"status=ok", []int{2, 3, 4, 11, 15}, []int{10, 11, 12, 101, 103}},
			{"status=error", []int{1, 12, 13}, []int{10, 101, 102}},
			{"traceId=" + traceHex(101), []int{11, 12}, []int{101}},
			{"q=%25", []int{13}, []int{102}},
			{"q=_", []int{13}, []int{102}},
			{"q=%25_", []int{13}, []int{102}},
		} {
			harness.Equal(t, endpoint+" "+c.query, e.idsOf(t, o, endpoint, c.query), expectedIDs(endpoint, c.spans, c.traces))
		}
	}
	harness.Equal(t, "span by spanId", e.idsOf(t, o, "spans", "spanId="+spanHex(13)), []string{spanHex(13)})
}

// receiptWindow is the receipt time of the span 13 as the API writes it (milliseconds), and the instants one
// millisecond after and before it.
func receiptWindow(t *testing.T, tenant harness.Tenant) (instant, next, previous string) {
	t.Helper()
	type receipt struct {
		At time.Time `db:"received_at"`
	}
	persisted := harness.Rows[receipt](t, `select received_at from span where tenant_id = $1 and span_id = $2`, tenant.TenantID, spanHex(13))
	if len(persisted) != 1 {
		t.Fatalf("%d rows of the span 13, want 1", len(persisted))
	}
	at := persisted[0].At.Truncate(time.Millisecond)
	format := harness.ISOText
	return format(at), format(at.Add(time.Millisecond)), format(at.Add(-time.Millisecond))
}

// listOf is one list of the explorer (spans or traces) of an environment, read with a query.
type listOf struct {
	e        suite
	o        owned
	endpoint string
}

func (l listOf) request(t *testing.T, query string) []item {
	t.Helper()
	return l.e.page(t, l.o.cred, base(l.o.tenant)+"/"+l.endpoint+"?"+query).Items
}

// assertWhole checks that a list of traces keeps the whole summary of a trace it finds; the list of spans has none.
func (l listOf) assertWhole(t *testing.T, what string, items []item) {
	t.Helper()
	if l.endpoint != "traces" {
		return
	}
	for _, it := range items {
		harness.Equal(t, what+" of "+it.TraceID, [2]int{it.SpanCount, it.ErrorCount}, [2]int{2, 1})
	}
}

// searches checks the searches on text and ids.
func (l listOf) searches(t *testing.T) {
	t.Helper()
	for _, q := range []string{"percent%_span", traceHex(102), spanHex(13)} {
		result := l.request(t, "q="+url.QueryEscape(q))
		if !slices.ContainsFunc(result, func(it item) bool { return it.TraceID == traceHex(102) }) {
			t.Errorf("%s q=%s: the trace %s is not in the answer", l.endpoint, q, traceHex(102))
		}
		l.assertWhole(t, "q="+q, slices.DeleteFunc(slices.Clone(result), func(it item) bool { return it.TraceID != traceHex(102) }))
	}
	for _, it := range l.request(t, "q="+url.QueryEscape("%_")) {
		harness.Equal(t, l.endpoint+" q=%_ trace", it.TraceID, traceHex(102))
	}
}

// combinations checks the filters one with another.
func (l listOf) combinations(t *testing.T) {
	t.Helper()
	for _, status := range []string{"unset", "ok", "error"} {
		result := l.request(t, "status="+status+"&traceId="+traceHex(102))
		want := 1
		if status == "ok" {
			want = 0
		}
		harness.Equal(t, l.endpoint+" status="+status+" count", len(result), want)
		l.assertWhole(t, "status="+status, result)
	}
	harness.Equal(t, l.endpoint+" service, status and another trace", len(l.request(t, "service=cart&status=error&traceId="+traceHex(101))), 0)
	match := l.request(t, "service=cart&status=error&traceId="+traceHex(102))
	harness.Equal(t, l.endpoint+" service, status and trace", len(match), 1)
	l.assertWhole(t, "service, status and trace", match)
}

// bounds checks that the window starts at its from and ends before its to.
func (l listOf) bounds(t *testing.T, instant, next, previous string) {
	t.Helper()
	if got := l.request(t, "from="+url.QueryEscape(instant)+"&to="+url.QueryEscape(next)+"&traceId="+traceHex(102)); len(got) == 0 {
		t.Errorf("%s: the window that starts at the receipt time holds nothing", l.endpoint)
	}
	if got := l.request(t, "from="+url.QueryEscape(previous)+"&to="+url.QueryEscape(instant)+"&traceId="+traceHex(102)); len(got) != 0 {
		t.Errorf("%s: the window that ends at the receipt time holds %d items", l.endpoint, len(got))
	}
}

// filterCombinations checks the searches on text and ids, the combinations of filters and the bounds of the window, on
// both lists.
func (e suite) filterCombinations(t *testing.T, o owned) {
	t.Helper()
	instant, next, previous := receiptWindow(t, o.tenant)
	for _, endpoint := range []string{"spans", "traces"} {
		l := listOf{e, o, endpoint}
		l.searches(t)
		l.combinations(t)
		l.bounds(t, instant, next, previous)
	}
}

// leaks matches what a query error must not show: SQL and the database.
var leaks = regexp.MustCompile(`(?i)select\s|from\s+span|postgres|parameters`)

func (e suite) rejectsMalformed(t *testing.T) {
	o := setup(t, "invalid")
	other := harness.SeedEnvironment(t, o.tenant, "other")
	e.upload(t, o.tenant, makeSpan(20, 1), makeSpan(21, 2))
	first := e.page(t, o.cred, base(o.tenant)+"/spans?limit=1")
	cursor := url.QueryEscape(requireCursor(t, first))
	for _, path := range []string{
		base(o.tenant) + "/spans?traceId=xyz",
		base(o.tenant) + "/spans?spanId=xyz",
		base(o.tenant) + "/traces/not-a-ref",
		base(o.tenant) + "/spans?cursor=%%%",
		base(other) + "/spans?limit=1&cursor=" + cursor,
		base(o.tenant) + "/spans?limit=1&status=error&cursor=" + cursor,
		base(o.tenant) + "/spans?limit=1&sort=oldest&cursor=" + cursor,
		base(o.tenant) + "/spans?from=" + harness.Day(1) + "T00:00:00Z&to=" + harness.Day(0) + "T00:00:00Z",
		base(o.tenant) + "/traces?from=" + harness.Day(-400) + "T00:00:00Z&to=" + harness.Day(0) + "T00:00:00Z",
	} {
		r := harness.Get(t, e.s, o.cred, path)
		if r.Status != http.StatusBadRequest {
			t.Errorf("GET %s -> %d, want 400: %s", path, r.Status, r.Body)
		}
		if m := leaks.Find(r.Body); m != nil {
			t.Errorf("GET %s shows %q: %s", path, m, r.Body)
		}
	}
}

// seqRow is a row of the evidence ledger, as the duplicate test reads it.
type seqRow struct {
	Seq      int64   `db:"seq"`
	Hash     string  `db:"hash"`
	PrevHash *string `db:"prev_hash"`
}

func (e suite) keepsLatestVersion(t *testing.T) {
	o := setup(t, "duplicate")
	e.upload(t, o.tenant, makeSpan(30, 1, named("first")))
	e.upload(t, o.tenant, makeSpan(30, 1, named("latest"), startingAt(harness.SpanNanos(-86_400_000)), endingAt(harness.SpanNanos(-86_398_000))))
	events := harness.Rows[seqRow](t, `select seq, hash, prev_hash from evidence_event where tenant_id = $1 order by seq`, o.tenant.TenantID)
	if len(events) == 0 {
		t.Fatal("no event in the ledger")
	}
	for i, event := range events {
		var want *string
		if i > 0 {
			want = &events[i-1].Hash
		}
		harness.Equal(t, fmt.Sprintf("prev_hash of event %d", i), event.PrevHash, want)
	}
	type version struct {
		Seq  int64  `db:"seq"`
		Name string `db:"name"`
	}
	rows := harness.Rows[version](t, `select seq, name from span where tenant_id = $1 and not exists (
		select 1 from span later where later.tenant_id = span.tenant_id and later.project_id = span.project_id
			and later.environment_id = span.environment_id and later.trace_id = span.trace_id and later.span_id = span.span_id
			and later.seq > span.seq)`, o.tenant.TenantID)
	if len(rows) != 1 {
		t.Fatalf("%d latest versions of the span, want 1", len(rows))
	}
	harness.Equal(t, "seq of the latest version", rows[0].Seq, events[len(events)-1].Seq)
	harness.Equal(t, "name of the latest version", rows[0].Name, "latest")
	items := e.page(t, o.cred, base(o.tenant)+"/spans").Items
	if len(items) != 1 {
		t.Fatalf("%d spans, want 1", len(items))
	}
	harness.Equal(t, "the span", [2]any{items[0].Name, harness.Deref(t, items[0].DurationMs, "duration")}, [2]any{"latest", 2000.0})
}

// detail is a trace detail, as these tests read it.
type detail struct {
	Observation        string `json:"observation"`
	Truncated          bool   `json:"truncated"`
	MissingParentCount int    `json:"missingParentCount"`
	Summary            struct {
		TraceID   string `json:"traceId"`
		RootCount int    `json:"rootCount"`
	} `json:"summary"`
	Spans []struct {
		SpanRef string `json:"spanRef"`
	} `json:"spans"`
}

// traceDetail reads the detail of the only trace of the environment that has the trace id.
func (e suite) traceDetail(t *testing.T) {
	o := setup(t, "detail")
	e.upload(t, o.tenant, makeSpan(40, 1, childOf(9999)), makeSpan(40, 2), makeSpan(40, 3))
	small := harness.Decode[detail](t, e.detailOf(t, o, 40))
	harness.Equal(t, "detail", [4]any{small.Observation, small.Truncated, small.MissingParentCount, [2]any{small.Summary.TraceID, small.Summary.RootCount}},
		[4]any{"observed", false, 1, [2]any{traceHex(40), 2}})
	if len(small.Spans) != 3 {
		t.Errorf("%d spans in the detail, want 3", len(small.Spans))
	}
	for _, s := range small.Spans {
		if !refPattern.MatchString(s.SpanRef) {
			t.Errorf("span ref %q is not 22 characters of base64url", s.SpanRef)
		}
	}

	large := make([]harness.OTLPSpan, 1001)
	for i := range large {
		large[i] = makeSpan(41, i+1)
	}
	e.upload(t, o.tenant, large...)
	body := e.detailOf(t, o, 41)
	big := harness.Decode[detail](t, body)
	harness.Equal(t, "large detail", [2]any{big.Truncated, big.Observation}, [2]any{true, "observed"})
	if len(big.Spans) != 1000 {
		t.Errorf("%d spans in the detail of 1001 spans, want 1000", len(big.Spans))
	}
	repeated := harness.Decode[detail](t, e.detailOf(t, o, 41))
	harness.Equal(t, "span refs of a second read", repeated.Spans, big.Spans)
	harness.Get(t, e.s, o.cred, base(o.tenant)+"/traces/"+strings.Repeat("a", 22)).RequireStatus(t, http.StatusNotFound)
}

// detailOf reads the detail of the trace labelled n: the list finds its ref, the route answers 200.
func (e suite) detailOf(t *testing.T, o owned, n int) harness.Resp {
	t.Helper()
	found := e.page(t, o.cred, base(o.tenant)+"/traces?traceId="+traceHex(n))
	ref := harness.First(t, found.Items, "trace "+traceHex(n)).TraceRef
	return harness.Get(t, e.s, o.cred, base(o.tenant)+"/traces/"+ref).RequireStatus(t, http.StatusOK)
}
