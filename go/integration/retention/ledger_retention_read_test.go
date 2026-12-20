//go:build integration

package retention

import (
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"testing"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

// The three traces of a dated environment: received before the floor, exactly on it, and now.
const (
	readBefore  = 1
	readOnFloor = 2
	readAfter   = 3
	// readRetentionDays is the ledger retention the cases set.
	readRetentionDays = 3
)

type ledgerReadSuite struct {
	s *harness.Server
}

// readTenant is an environment with its owner session.
type readTenant struct {
	tenant harness.Tenant
	cred   harness.Credential
}

func TestLedgerRetentionRead(t *testing.T) {
	l := &ledgerReadSuite{s: harness.StartServer(t)}
	t.Run("hides what was received before the floor in window reads, detail reads and the export; keeps the rest", l.hides)
	t.Run("ledger viewer reads hide what was received before the retention start, and what the stored floor cut", func(t *testing.T) {
		t.Run("hides the events received before the retention start from the list, get, find and timeline counts", l.viewerHides)
		t.Run("starts every read above the stored floor after the ledger sweep and reports the floor", l.viewerFloor)
	})
	t.Run("an environment without retention keeps reading everything (AC-3), also next to one that has it", l.keeps)
}

func readTrace(n int) string { return fmt.Sprintf("%032x", n) }

// ingestTrace posts one span (with an input text, so span_text gets a row) of trace n.
func (l *ledgerReadSuite) ingestTrace(t *testing.T, tenant harness.Tenant, n int) {
	t.Helper()
	span := harness.WireSpan(harness.WireSpanOptions{
		TraceID: readTrace(n), SpanID: fmt.Sprintf("%016x", n), Name: fmt.Sprintf("retention-%d", n), Kind: 2,
		Status:     map[string]any{"code": 1},
		Attributes: []harness.KeyValue{harness.Attribute("input.value", fmt.Sprintf("retention text %d", n))},
	})
	harness.IngestOK(t, l.s, tenant.Secret, harness.ExportRequest(harness.ExportOptions{
		Resource: []harness.KeyValue{harness.Attribute("service.name", "retention-read")}, Spans: []harness.OTLPSpan{span},
	}))
}

// quietSweeps marks every sweep task as run a minute ago, so no request of the case claims a sweep that would delete the
// old rows.
func quietSweeps(t *testing.T) {
	t.Helper()
	harness.Exec(t, `update job_run set started_at = now() - interval '1 minute' where name = any($1)`,
		[]string{string(harness.TaskTextSweep), string(harness.TaskPurgeSweep), string(harness.TaskLedgerSweep), string(harness.TaskAuthSweep)})
}

// readFloor is today's retention floor in UTC: the day boundary readRetentionDays back (the definition of the sweep cut). The server
// computes it at read time, so a case does not start close to UTC midnight, or the floor would move a day mid-test.
func readFloor(t *testing.T) time.Time {
	t.Helper()
	const margin = 120 * time.Second
	now := time.Now().UTC()
	if toMidnight := now.Truncate(24 * time.Hour).Add(24 * time.Hour).Sub(now); toMidnight < margin {
		time.Sleep(toMidnight + time.Second)
	}
	return harness.One[struct {
		Floor time.Time `db:"floor"`
	}](t, `select (date_trunc('day', now() at time zone 'UTC' - make_interval(days => $1::int)) at time zone 'UTC') as floor`, readRetentionDays).Floor
}

// receivedAt moves every row of trace n to at. The ledger is append-only, so its update runs with the triggers off.
func receivedAt(t *testing.T, tenant harness.Tenant, n int, at time.Time) {
	t.Helper()
	env, trace := tenant.EnvironmentID, readTrace(n)
	harness.ExecWithoutTriggers(t, `update evidence_event set received_at = $1 where environment_id = $2 and trace_id = $3`, at, env, trace)
	for _, table := range []string{"span_text", "span"} {
		harness.Exec(t, `update `+table+` set received_at = $1 where environment_id = $2 and trace_id = $3`, at, env, trace)
	}
}

// seedDated seeds an environment with the three traces dated before the floor, on it and after it.
func (l *ledgerReadSuite) seedDated(t *testing.T, label string, floor time.Time) readTenant {
	t.Helper()
	tenant, cookie := harness.SeedOwnedTenant(t, label)
	for _, n := range []int{readBefore, readOnFloor, readAfter} {
		l.ingestTrace(t, tenant, n)
	}
	// The rows are dated out of order, which the ledger sweep refuses: the retention is cleared at the end so that a
	// later sweep of the package does not meet this environment.
	t.Cleanup(func() {
		harness.Exec(t, `update environment set ledger_retention_days = null where id = $1`, tenant.EnvironmentID)
	})
	receivedAt(t, tenant, readBefore, floor.Add(-time.Hour))
	receivedAt(t, tenant, readOnFloor, floor)
	return readTenant{tenant: tenant, cred: harness.Credential{Cookie: cookie}}
}

// tracePage is a page of spans or traces: only the trace id of each item is read.
type tracePage struct {
	Items []struct {
		TraceID string `json:"traceId"`
	} `json:"items"`
}

// traceDetail is the trace detail read: only the trace id of each span is read.
type traceDetail struct {
	Spans []struct {
		TraceID string `json:"traceId"`
	} `json:"spans"`
}

// windowTraces lists the trace ids a window read returns (/spans and /traces), sorted and without repeats. The window
// is 30 days up to tomorrow: it covers the three dated traces (a read accepts at most 90 days).
func (l *ledgerReadSuite) windowTraces(t *testing.T, r readTenant, path string) []string {
	t.Helper()
	const layout = "2006-01-02T15:04:05.000Z"
	now := time.Now().UTC()
	query := url.Values{"from": {now.Add(-30 * 24 * time.Hour).Format(layout)}, "to": {now.Add(24 * time.Hour).Format(layout)}, "limit": {"100"}}
	page := harness.GetJSON[tracePage](t, l.s, r.cred, "/api/v1/environments/"+r.tenant.EnvironmentID+"/"+path+"?"+query.Encode())
	var ids []string
	for _, item := range page.Items {
		ids = append(ids, item.TraceID)
	}
	slices.Sort(ids)
	return slices.Compact(ids)
}

// detailTraces lists the trace ids of the trace detail read of trace n: empty when the trace is not found (404).
func (l *ledgerReadSuite) detailTraces(t *testing.T, r readTenant, n int) []string {
	t.Helper()
	res := harness.Get(t, l.s, r.cred, "/api/v1/environments/"+r.tenant.EnvironmentID+"/traces/"+harness.StableRef(r.tenant.EnvironmentID, readTrace(n)))
	if res.Status == http.StatusNotFound {
		return nil
	}
	var ids []string
	for _, span := range harness.Decode[traceDetail](t, res.RequireStatus(t, http.StatusOK)).Spans {
		ids = append(ids, span.TraceID)
	}
	return ids
}

// exportedTraces lists the trace ids that appear in the export of the project, in ledger events and in text rows.
func (l *ledgerReadSuite) exportedTraces(t *testing.T, r readTenant) (events, texts []string) {
	t.Helper()
	for _, line := range harness.ExportLines(t, l.s, r.cred, r.tenant.ProjectID) {
		if line.TraceID == nil {
			continue
		}
		switch line.Type {
		case "event":
			events = append(events, *line.TraceID)
		case "text":
			texts = append(texts, *line.TraceID)
		}
	}
	slices.Sort(events)
	slices.Sort(texts)
	return slices.Compact(events), slices.Compact(texts)
}

// setRetention sets the ledger retention of the environment through the API.
func (l *ledgerReadSuite) setRetention(t *testing.T, r readTenant) {
	t.Helper()
	patch := harness.API(t, l.s, r.cred, http.MethodPatch, ledgerSettingsPath(r.tenant.ProjectID, r.tenant.EnvironmentID),
		map[string]any{"ledgerRetentionDays": readRetentionDays})
	harness.Equal(t, "settings", harness.OKExact[ledgerRetentionSettings](t, patch), ledgerRetentionSettings{LedgerRetentionDays: new(readRetentionDays)})
}

// assertReads checks the four reads of an environment: the window reads of spans and traces, the export events and
// texts all list the traces in want, and the detail read finds the traces in want.
func (l *ledgerReadSuite) assertReads(t *testing.T, r readTenant, want []string) {
	t.Helper()
	harness.Equal(t, "window read of spans", l.windowTraces(t, r, "spans"), want)
	harness.Equal(t, "window read of traces", l.windowTraces(t, r, "traces"), want)
	events, texts := l.exportedTraces(t, r)
	harness.Equal(t, "export events", events, want)
	harness.Equal(t, "export texts", texts, want)
}

func (l *ledgerReadSuite) hides(t *testing.T) {
	floor := readFloor(t)
	quietSweeps(t)
	r := l.seedDated(t, "ret-read-on", floor)
	all := []string{readTrace(readBefore), readTrace(readOnFloor), readTrace(readAfter)}
	visible := all[1:]

	// No retention yet (AC-3): everything reads as before.
	l.assertReads(t, r, all)
	harness.Equal(t, "detail of the oldest trace", l.detailTraces(t, r, readBefore), []string{readTrace(readBefore)})

	l.setRetention(t, r)

	// AC-1: window reads hide the span received before the floor; AC-4: the others stay. AC-2: the export hides the old
	// ledger events and text rows too.
	l.assertReads(t, r, visible)
	// AC-2: detail read of the old trace finds nothing; the visible ones still resolve.
	harness.Equal(t, "detail of the oldest trace", l.detailTraces(t, r, readBefore), []string(nil))
	harness.Equal(t, "detail of the trace on the floor", l.detailTraces(t, r, readOnFloor), []string{readTrace(readOnFloor)})
	harness.Equal(t, "detail of the newest trace", l.detailTraces(t, r, readAfter), []string{readTrace(readAfter)})

	// The sweep did not run: the old rows are still physically there, so the read hid them on its own.
	type physical struct {
		Spans  int `db:"spans"`
		Events int `db:"events"`
		Texts  int `db:"texts"`
	}
	old := harness.One[physical](t, `select
		(select count(*)::int from span where environment_id = $1 and trace_id = $2) as spans,
		(select count(*)::int from evidence_event where environment_id = $1 and trace_id = $2) as events,
		(select count(*)::int from span_text where environment_id = $1 and trace_id = $2) as texts`, r.tenant.EnvironmentID, readTrace(readBefore))
	if old.Spans != 1 || old.Events == 0 || old.Texts == 0 {
		t.Errorf("rows of the hidden trace: %+v, want 1 span, events and texts", old)
	}
}

func (l *ledgerReadSuite) keeps(t *testing.T) {
	floor := readFloor(t)
	quietSweeps(t)
	r := l.seedDated(t, "ret-read-off", floor)
	all := []string{readTrace(readBefore), readTrace(readOnFloor), readTrace(readAfter)}
	// Another organization with the retention set must not change this environment's reads.
	other := l.seedDated(t, "ret-read-other", floor)
	l.setRetention(t, other)

	l.assertReads(t, r, all)
	harness.Equal(t, "detail of the oldest trace", l.detailTraces(t, r, readBefore), []string{readTrace(readBefore)})
}

// ledgerEventsOf reads the events of the environment page by page with the list read, newest first.
func (l *ledgerReadSuite) ledgerEventsOf(t *testing.T, r readTenant, limit string) []harness.LedgerEvent {
	t.Helper()
	var events []harness.LedgerEvent
	page := harness.LedgerList(t, l.s, r.cred, r.tenant, "limit", limit)
	for pages := 1; ; pages++ {
		events = append(events, page.Events...)
		if page.OlderCursor == nil {
			return events
		}
		if pages > 200 {
			t.Fatal("the older cursors do not end")
		}
		page = harness.LedgerList(t, l.s, r.cred, r.tenant, "limit", limit, "cursor", *page.OlderCursor)
	}
}

// timelineTotal is the events the timeline counts over the last 30 days to tomorrow in one bucket, with the answer.
func (l *ledgerReadSuite) timelineTotal(t *testing.T, r readTenant) (int, harness.LedgerTimeline) {
	t.Helper()
	const layout = "2006-01-02T15:04:05.000Z"
	now := time.Now().UTC()
	tl := harness.LedgerTimelineOf(t, l.s, r.cred, r.tenant, "from", now.Add(-30*24*time.Hour).Format(layout), "to", now.Add(24*time.Hour).Format(layout), "buckets", "1")
	return harness.Only(t, tl.Buckets, "the one bucket").Events, tl
}

// assertStartsAt checks that an `at` read starts the page at the oldest readable event, with the cursors the events
// around it call for: a newer cursor when newer events exist, and none older.
func (l *ledgerReadSuite) assertStartsAt(t *testing.T, r readTenant, at int, oldest, head int) {
	t.Helper()
	page := harness.LedgerList(t, l.s, r.cred, r.tenant, "at", fmt.Sprint(at), "limit", "3")
	harness.Equal(t, fmt.Sprintf("seqs of the page at %d", at), harness.LedgerSeqs(page.Events), []int{oldest})
	harness.Equal(t, fmt.Sprintf("older cursor of the page at %d", at), page.OlderCursor, (*string)(nil))
	if (page.NewerCursor != nil) != (head > oldest) {
		t.Errorf("page at %d: newer cursor %v, want one only when events newer than seq %d exist", at, page.NewerCursor, oldest)
	}
	if page.NewerCursor != nil {
		next := harness.LedgerList(t, l.s, r.cred, r.tenant, "limit", "3", "cursor", *page.NewerCursor)
		harness.Equal(t, "the page toward the head", harness.LedgerSeqs(next.Events)[0], min(head, oldest+3))
	}
}

// assertViewerReads checks the four ledger reads of the environment against the rows that may be read.
func (l *ledgerReadSuite) assertViewerReads(t *testing.T, r readTenant, limit string, readable, hidden []harness.EventRow) {
	t.Helper()
	newestFirst := slices.Clone(readable)
	slices.Reverse(newestFirst)
	harness.AssertLedgerEvents(t, "events listed", l.ledgerEventsOf(t, r, limit), newestFirst)
	for _, row := range readable {
		harness.OK[harness.LedgerEvent](t, harness.Get(t, l.s, r.cred, harness.LedgerPath(r.tenant, fmt.Sprintf("events/%d", row.Seq))))
		harness.OK[harness.LedgerEvent](t, harness.Get(t, l.s, r.cred, harness.LedgerPath(r.tenant, "hashes/"+row.Hash)))
	}
	for _, row := range hidden {
		harness.AssertCode(t, harness.Get(t, l.s, r.cred, harness.LedgerPath(r.tenant, fmt.Sprintf("events/%d", row.Seq))), http.StatusNotFound, "NOT_FOUND")
		harness.AssertCode(t, harness.Get(t, l.s, r.cred, harness.LedgerPath(r.tenant, "hashes/"+row.Hash)), http.StatusNotFound, "NOT_FOUND")
	}
	total, _ := l.timelineTotal(t, r)
	harness.Equal(t, "events counted by the timeline", total, len(readable))
}

func (l *ledgerReadSuite) viewerHides(t *testing.T) {
	floor := readFloor(t)
	quietSweeps(t)
	r := l.seedDated(t, "ret-viewer-on", floor)
	// The ledger is received in order: the resource, the scope and the span of trace 1 are dated before the floor, the span
	// of trace 2 exactly on it (it is read: the start is inclusive) and the one of trace 3 now. The dating is by SQL, with
	// the triggers off.
	for seq, at := range map[int]time.Time{1: floor.Add(-3 * time.Hour), 2: floor.Add(-2 * time.Hour)} {
		harness.ExecWithoutTriggers(t, `update evidence_event set received_at = $1 where environment_id = $2 and seq = $3`, at, r.tenant.EnvironmentID, seq)
	}
	rows := harness.Events(t, r.tenant)
	before := harness.Select(rows, func(e harness.EventRow) bool { return e.ReceivedAt.Before(floor) })
	if len(before) != 3 || len(rows) != 5 {
		t.Fatalf("%d events, of which %d before the floor: %+v", len(rows), len(before), before)
	}

	// Without retention: everything is read, no retention start.
	l.assertViewerReads(t, r, "2", rows, nil)
	page := harness.LedgerList(t, l.s, r.cred, r.tenant)
	harness.Equal(t, "retentionFrom without retention", page.RetentionFrom, (*time.Time)(nil))

	l.setRetention(t, r)
	readable := harness.Select(rows, func(e harness.EventRow) bool { return !e.ReceivedAt.Before(floor) })
	l.assertViewerReads(t, r, "2", readable, before)
	page = harness.LedgerList(t, l.s, r.cred, r.tenant)
	harness.Equal(t, "retentionFrom", harness.Deref(t, page.RetentionFrom, "retentionFrom").UTC(), floor.UTC())
	harness.Equal(t, "head is the last event", page.Head, harness.LedgerHead{Seq: 5, Hash: &rows[4].Hash})
	harness.Equal(t, "no stored floor before a sweep", page.Floor, (*harness.LedgerFloor)(nil))
	harness.Equal(t, "seqs of a page", harness.LedgerSeqs(harness.LedgerList(t, l.s, r.cred, r.tenant, "limit", "4").Events), []int{5, 4})
	// the timeline starts at the retention start, and counts nothing before it
	_, tl := l.timelineTotal(t, r)
	harness.Equal(t, "timeline from is raised to the retention start", tl.From.UTC(), floor.UTC())
	harness.Equal(t, "timeline retentionFrom", harness.Deref(t, tl.RetentionFrom, "retentionFrom").UTC(), floor.UTC())
	// a window that ends at or before the retention start has no bucket
	over := harness.LedgerTimelineOf(t, l.s, r.cred, r.tenant, "from", harness.ISOText(floor.Add(-48*time.Hour)), "to", harness.ISOText(floor))
	harness.Equal(t, "buckets of a window before the retention start", len(over.Buckets), 0)
	harness.Equal(t, "from of that window is its to", [2]time.Time{over.From.UTC(), over.To.UTC()}, [2]time.Time{floor.UTC(), floor.UTC()})
	// an at on an event received before the retention start (seq 3) starts at the oldest readable event (seq 4)
	l.assertStartsAt(t, r, 3, 4, 5)
	l.assertStartsAt(t, r, 1, 4, 5)
	// an at above the head starts at the head, with no newer cursor
	above := harness.LedgerList(t, l.s, r.cred, r.tenant, "at", "99", "limit", "1")
	harness.Equal(t, "page at above the head", [2]any{harness.LedgerSeqs(above.Events), above.NewerCursor}, [2]any{[]int{5}, (*string)(nil)})
}

func (l *ledgerReadSuite) viewerFloor(t *testing.T) {
	floor := readFloor(t)
	quietSweeps(t)
	sweep := &ledgerSweepSuite{s: l.s}
	tenant, cookie, boundary := sweep.oldBatch(t)
	r := readTenant{tenant: tenant, cred: harness.Credential{Cookie: cookie}}
	harness.IngestFixtureInto(t, l.s, tenant, "ctxobs", harness.IngestOptions{Transform: harness.RenewIDs("dead", "")})
	rows := harness.Events(t, tenant)
	cutRow := harness.Find(t, rows, "the last event of the old batch", func(e harness.EventRow) bool { return e.Seq == boundary.Seq })
	l.setRetention(t, r)
	harness.RunTaskUntil(t, l.s, harness.TaskLedgerSweep, func() bool {
		return ledgerRetentionCount(t, tenant.EnvironmentID, "evidence_event", fmt.Sprintf(`and seq <= %d`, boundary.Seq)) == 0
	}, 0)

	// The stored floor is the last event the sweep deleted. Nothing at or below it is read, the chain goes on at seq + 1.
	readable := harness.Select(rows, func(e harness.EventRow) bool { return e.Seq > boundary.Seq })
	hidden := harness.Select(rows, func(e harness.EventRow) bool { return e.Seq <= boundary.Seq })
	l.assertViewerReads(t, r, "100", readable, hidden)
	page := harness.LedgerList(t, l.s, r.cred, tenant)
	stored := harness.Deref(t, page.Floor, "floor")
	harness.Equal(t, "floor", [2]any{stored.Seq, stored.Hash}, [2]any{boundary.Seq, boundary.Hash})
	if !stored.ReceivedAt.Equal(cutRow.ReceivedAt) {
		t.Errorf("floor receivedAt %v, want the time of the last deleted event %v", stored.ReceivedAt, cutRow.ReceivedAt)
	}
	harness.Equal(t, "retentionFrom", harness.Deref(t, page.RetentionFrom, "retentionFrom").UTC(), floor.UTC())
	harness.Equal(t, "head", page.Head, harness.LedgerHead{Seq: rows[len(rows)-1].Seq, Hash: &rows[len(rows)-1].Hash})
	oldest := harness.OK[harness.LedgerEvent](t, harness.Get(t, l.s, r.cred, harness.LedgerPath(tenant, fmt.Sprintf("events/%d", boundary.Seq+1))))
	harness.Equal(t, "the event above the floor links to the floor", oldest.PrevHash, &boundary.Hash)
	// an at on or below the stored floor, or on an event before the retention start, starts at the oldest readable event
	head := rows[len(rows)-1].Seq
	l.assertStartsAt(t, r, boundary.Seq, boundary.Seq+1, head)
	l.assertStartsAt(t, r, 1, boundary.Seq+1, head)
	_, tl := l.timelineTotal(t, r)
	harness.Equal(t, "floor of the timeline", tl.Floor, page.Floor)
}
