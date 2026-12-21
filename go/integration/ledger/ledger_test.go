//go:build integration

// Package ledger tests the evidence ledger: the chain rows POST /v1/traces writes, and chain verify (a valid chain,
// each kind of tampering, who may call it, another organization).
package ledger

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

type ledgerSuite struct {
	s *harness.Server
	w *harness.World
}

func TestLedger(t *testing.T) {
	s := harness.StartServer(t)
	l := &ledgerSuite{s: s, w: harness.SeedWorld(t, s)}
	t.Run("ledger rows written by POST /v1/traces", func(t *testing.T) {
		t.Run("keeps seq gapless and hash-linked over several requests, in slices of 500, and verifies", l.gapless)
		t.Run("serializes concurrent requests of one chain: no gap, no fork, chain verifies", l.concurrent)
		t.Run("writes only the chain of the key: the other environment and organization are untouched", l.isolation)
	})
	t.Run("chain verify: tampering (done as superuser: a state the API cannot reach)", l.tampering)
	t.Run("ledger viewer reads (the chain is dated by SQL: a state the API cannot reach)", func(t *testing.T) {
		t.Run("lists from the head: the whole chain, head, no floor, no retention start, no cursors; an empty chain", l.listHead)
		t.Run("pages from the head to the oldest event with the older cursor and back with the newer cursor", l.listPages)
		t.Run("at and atTime start the page at an event and go to older events", l.listAt)
		t.Run("from and to keep the events received in the window, cursors included", l.listWindow)
		t.Run("answers 400 for invalid combinations and values, and for the cursor of another window or environment; accepts limit 500 and answers 400 for 501", l.listInvalid)
		t.Run("gets an event by seq and by hash (uppercase too) with its links and payload", l.getByHash)
		t.Run("answers 404 and 400 for the seq and the hash that no event matches", l.getFailures)
		t.Run("returns a tombstone as redacted, with no trace, span or refs", l.tombstone)
		t.Run("gives a span event the refs of the Traces read of the same span", l.refs)
		t.Run("opens with getLedgerEvent the span of every ledgerSeq of listSpans, getTrace and a span link of getTurn", l.spanLedgerSeq)
		t.Run("counts the events of every kind per bucket of the window", l.timeline)
		t.Run("builds exact buckets for a window from year 1 to 9999 and for a window of a few milliseconds", l.timelineEdges)
		t.Run("answers 400 for a timeline with bad values and out of the buckets range", l.timelineInvalid)
		t.Run("defaults a missing to to now and a missing from to 24 hours before to", l.timelineDefaults)
	})
	t.Run("chain verify: who may call it", func(t *testing.T) {
		t.Run("lets owners and admins verify (valid chain), refuses members and viewers with 403 and the ingest key with 401, and changes nothing", l.whoMayCall)
		t.Run("answers 404 for the environment of another organization and for an unknown one", l.otherOrganization)
	})
}

func verifyPath(environmentID string) string {
	return "/api/v1/environments/" + environmentID + "/chain/verify"
}

// verify calls chain verify as cookie on the environment of tenant.
func (l *ledgerSuite) verify(t *testing.T, cookie string, tenant harness.Tenant) harness.Resp {
	t.Helper()
	return harness.Get(t, l.s, harness.Credential{Cookie: cookie}, verifyPath(tenant.EnvironmentID))
}

// ingest posts a request with the spans ids and requires 200.
func (l *ledgerSuite) ingest(t *testing.T, tenant harness.Tenant, ids ...string) {
	t.Helper()
	harness.IngestOK(t, l.s, tenant.Secret, harness.SpansRequest("svc", ids...))
}

func (l *ledgerSuite) gapless(t *testing.T) {
	tenant, cookie := harness.SeedOwnedTenant(t, "rows")
	empty := harness.OKExact[harness.VerifyBody](t, l.verify(t, cookie, tenant))
	harness.Equal(t, "verify of an empty chain", empty, harness.VerifyBody{OK: true})

	// 600 spans in one request: more than one slice of 500 rows
	ids := make([]string, 600)
	for i := range ids {
		ids[i] = fmt.Sprintf("%016x", i+1)
	}
	l.ingest(t, tenant, ids...)
	rows := harness.Events(t, tenant)
	if len(rows) != 602 {
		t.Fatalf("%d ledger rows, want 602", len(rows))
	}
	harness.Equal(t, "kinds of the first rows", []string{rows[0].Kind, rows[1].Kind}, []string{"resource", "scope"})
	spanIDs := make([]string, 0, len(ids))
	for _, r := range rows[2:] {
		if r.Kind != "span" || r.SpanID == nil {
			t.Fatalf("seq %d: kind %s, span id %v, want a span row", r.Seq, r.Kind, r.SpanID)
		}
		spanIDs = append(spanIDs, *r.SpanID)
	}
	harness.Equal(t, "span ids in order", spanIDs, ids)
	harness.AssertChain(t, rows, tenant)
	if n := distinctReceivedAt(rows); n != 1 {
		t.Errorf("%d distinct received_at, want 1", n)
	}

	l.ingest(t, tenant, "00000000000000f1")
	after := harness.Events(t, tenant)
	if len(after) != 603 {
		t.Fatalf("%d ledger rows, want 603", len(after))
	}
	harness.Equal(t, "the first 602 rows are as they were", after[:602], rows)
	harness.AssertChain(t, after, tenant)
	if after[602].PrevHash == nil || *after[602].PrevHash != rows[601].Hash {
		t.Errorf("prev_hash of seq 603 is %v, want %s", after[602].PrevHash, rows[601].Hash)
	}
	harness.Equal(t, "chain head", harness.HeadOf(t, tenant), harness.ChainHead{Seq: 603, Hash: after[602].Hash})
	harness.Equal(t, "usage counter", harness.Rows[int](t,
		`select spans::int from usage_counter where environment_id = $1`, tenant.EnvironmentID), []int{601})

	verified := harness.OKExact[harness.VerifyBody](t, l.verify(t, cookie, tenant))
	harness.Equal(t, "verify", verified, harness.VerifyBody{OK: true, Checked: 603})
	// verify writes no ledger row
	harness.Equal(t, "rows after verify", harness.Events(t, tenant), after)
}

// distinctReceivedAt counts the distinct received_at instants of rows.
func distinctReceivedAt(rows []harness.EventRow) int {
	seen := map[int64]bool{}
	for _, r := range rows {
		seen[r.ReceivedAt.UnixMilli()] = true
	}
	return len(seen)
}

func (l *ledgerSuite) concurrent(t *testing.T) {
	tenant, cookie := harness.SeedOwnedTenant(t, "concurrent")
	const requests = 6
	bodies := make([]any, requests)
	for i := range bodies {
		bodies[i] = harness.SpansRequest("svc", strings.Repeat(fmt.Sprintf("c%d", i), 8))
	}
	statuses := make([]int, requests)
	for i, r := range harness.PostTracesConcurrently(t, l.s, tenant.Secret, bodies) {
		statuses[i] = r.Status
	}
	harness.Equal(t, "statuses", statuses, []int{200, 200, 200, 200, 200, 200})
	rows := harness.Events(t, tenant)
	spans := 0
	for _, r := range rows {
		if r.Kind == "span" {
			spans++
		}
	}
	if spans != requests {
		t.Errorf("%d span rows, want %d", spans, requests)
	}
	harness.AssertChain(t, rows, tenant)
	harness.Equal(t, "head seq", harness.HeadOf(t, tenant).Seq, len(rows))
	harness.Equal(t, "verify", harness.OKExact[harness.VerifyBody](t, l.verify(t, cookie, tenant)), harness.VerifyBody{OK: true, Checked: len(rows)})
}

func (l *ledgerSuite) isolation(t *testing.T) {
	tenant, _ := harness.SeedOwnedTenant(t, "isolation")
	before := harness.SnapshotWorld(t, l.w)
	l.ingest(t, tenant, "a1a1a1a1a1a1a1a1")
	before.AssertUnchanged(t, l.w)
	harness.Equal(t, "ledger rows of the organization", harness.Rows[int](t,
		`select count(*)::int from evidence_event where tenant_id = $1`, tenant.TenantID), []int{3})
}

// chainOfFive is a verified chain of 5 rows: resource, scope and three spans (seq 3, 4, 5).
func (l *ledgerSuite) chainOfFive(t *testing.T, label string) (harness.Tenant, string, []harness.EventRow) {
	t.Helper()
	tenant, cookie := harness.SeedOwnedTenant(t, label)
	l.ingest(t, tenant, "b1b1b1b1b1b1b1b1", "b2b2b2b2b2b2b2b2", "b3b3b3b3b3b3b3b3")
	rows := harness.Events(t, tenant)
	if len(rows) != 5 {
		t.Fatalf("%d ledger rows, want 5", len(rows))
	}
	harness.AssertChain(t, rows, tenant)
	harness.Equal(t, "verify before the tamper", harness.OKExact[harness.VerifyBody](t, l.verify(t, cookie, tenant)), harness.VerifyBody{OK: true, Checked: 5})
	return tenant, cookie, rows
}

// tamperRow runs an update of evidence_event on the row seq 4 of the tenant, with the triggers off.
func tamperRow(t *testing.T, tenant harness.Tenant, set string, args ...any) {
	t.Helper()
	tamperAt(t, tenant, 4, set, args...)
}

// tamperAt runs `update evidence_event set <set>` on the row seq of the tenant, with the triggers off. The arguments
// of set start at $3.
func tamperAt(t *testing.T, tenant harness.Tenant, seq int, set string, args ...any) {
	t.Helper()
	harness.ExecWithoutTriggers(t, `update evidence_event set `+set+` where environment_id = $1 and seq = $2`,
		append([]any{tenant.EnvironmentID, seq}, args...)...)
}

func (l *ledgerSuite) tampering(t *testing.T) {
	cases := []struct {
		name   string
		reason string
		seq    int
		tamper func(t *testing.T, tenant harness.Tenant)
	}{
		{"a deleted row", "gap in seq", 4, func(t *testing.T, tenant harness.Tenant) {
			harness.ExecWithoutTriggers(t, `delete from evidence_event where environment_id = $1 and seq = 4`, tenant.EnvironmentID)
		}},
		{"a wrong prev_hash", "prev_hash mismatch", 4, func(t *testing.T, tenant harness.Tenant) {
			tamperRow(t, tenant, `prev_hash = $3`, strings.Repeat("0", 64))
		}},
		{"an unknown kind", "unknown kind", 4, func(t *testing.T, tenant harness.Tenant) {
			tamperRow(t, tenant, `kind = 'bogus'`)
		}},
		{"a tombstone with the payload of a span", "malformed tombstone", 4, func(t *testing.T, tenant harness.Tenant) {
			tamperRow(t, tenant, `redacted_at = now()`)
		}},
		{"an edited payload", "hash mismatch", 4, func(t *testing.T, tenant harness.Tenant) {
			tamperRow(t, tenant, `payload = jsonb_set(payload, '{span,name}', '"edited"')`)
		}},
		{"an edited hash", "hash mismatch", 4, func(t *testing.T, tenant harness.Tenant) {
			tamperRow(t, tenant, `hash = $3`, strings.Repeat("f", 64))
		}},
		{"an edited content_hash", "content_hash mismatch", 4, func(t *testing.T, tenant harness.Tenant) {
			tamperRow(t, tenant, `content_hash = $3`, strings.Repeat("e", 64))
		}},
		{"an indexed column that differs from the payload", "indexed columns do not match the payload", 4, func(t *testing.T, tenant harness.Tenant) {
			tamperRow(t, tenant, `trace_id = $3`, strings.Repeat("1", 32))
		}},
		{"a span whose resource is not in the chain (forged with valid hashes, last row)", "span references a missing resource or scope", 5, l.forgeResource},
		{"a head with another hash", "chain head mismatch", 5, func(t *testing.T, tenant harness.Tenant) {
			harness.ExecWithoutTriggers(t, `update evidence_chain_head set hash = $2 where environment_id = $1`, tenant.EnvironmentID, strings.Repeat("a", 64))
		}},
		{"a head with another seq", "chain head mismatch", 5, func(t *testing.T, tenant harness.Tenant) {
			harness.ExecWithoutTriggers(t, `update evidence_chain_head set seq = 3 where environment_id = $1`, tenant.EnvironmentID)
		}},
	}
	for _, c := range cases {
		t.Run("answers 200 ok:false with the reason and seq for "+c.name, func(t *testing.T) {
			tenant, cookie, _ := l.chainOfFive(t, "tamper")
			beforeB := harness.SnapshotTenant(t, l.w.B.Tenant.TenantID)
			c.tamper(t, tenant)
			before := harness.SnapshotTenant(t, tenant.TenantID)

			got := harness.OKExact[harness.VerifyBody](t, l.verify(t, cookie, tenant))
			harness.Equal(t, "verify", got, harness.VerifyBody{Error: &harness.VerifyError{Seq: c.seq, Reason: c.reason}})
			// verify changes only the usage counter, and another organization is not affected
			assertOnlyVerifyCounter(t, tenant.TenantID, before)
			harness.AssertUnchanged(t, l.w.B.Tenant.TenantID, beforeB)
		})
	}
}

// forgeResource points the last span at a resource that is not in the chain, and recomputes the hashes of the row and
// of the head so that only the reference is wrong.
func (l *ledgerSuite) forgeResource(t *testing.T, tenant harness.Tenant) {
	t.Helper()
	tamperAt(t, tenant, 5, `payload = jsonb_set(payload, '{resource_hash}', to_jsonb($3::text))`, strings.Repeat("d", 64))
	rows := harness.Events(t, tenant)
	if len(rows) != 5 {
		t.Fatalf("%d ledger rows, want 5", len(rows))
	}
	last := rows[4]
	hash := harness.EventHash(t, last, rows[3].Hash, tenant)
	tamperAt(t, tenant, 5, `content_hash = $3, hash = $4`, harness.ContentHash(t, last.Payload), hash)
	harness.ExecWithoutTriggers(t, `update evidence_chain_head set hash = $2 where environment_id = $1`, tenant.EnvironmentID, hash)
}

func (l *ledgerSuite) whoMayCall(t *testing.T) {
	a, b := l.w.A, l.w.B
	l.ingest(t, a.Tenant, "d1d1d1d1d1d1d1d1", "d2d2d2d2d2d2d2d2")
	rows := harness.Events(t, a.Tenant)
	harness.AssertChain(t, rows, a.Tenant)
	beforeA := harness.SnapshotTenant(t, a.Tenant.TenantID)
	beforeB := harness.SnapshotTenant(t, b.Tenant.TenantID)
	path := verifyPath(a.Tenant.EnvironmentID)

	for _, c := range harness.AllCredentials(a) {
		r := harness.Get(t, l.s, c.Credential, path)
		switch {
		case allowed[c.Name]:
			harness.Equal(t, c.Name, harness.OKExact[harness.VerifyBody](t, r), harness.VerifyBody{OK: true, Checked: len(rows)})
		case c.Name == "ingest-key":
			harness.AssertCode(t, r, http.StatusUnauthorized, "UNAUTHORIZED")
		default:
			harness.AssertCode(t, r, http.StatusForbidden, "FORBIDDEN")
		}
	}
	harness.AssertEnvelope(t, harness.Raw(t, l.s, http.MethodGet, path, nil, nil), http.StatusUnauthorized)

	// the four verifications that ran each used one unit; the refused calls used none
	assertOnlyVerifyCounter(t, a.Tenant.TenantID, beforeA)
	harness.Equal(t, "verify counter of the organization", verifiesToday(t, a.Tenant.TenantID), new(4))
	harness.AssertUnchanged(t, b.Tenant.TenantID, beforeB)
	harness.Equal(t, "ledger rows", harness.Events(t, a.Tenant), rows)
}

// allowed names the credentials that may verify a chain: an owner or an admin.
var allowed = map[string]bool{"cookie:owner": true, "cookie:admin": true, "service-key:admin": true, "personal-token:owner": true}

func (l *ledgerSuite) otherOrganization(t *testing.T) {
	a, b := l.w.A, l.w.B
	l.ingest(t, b.Tenant, "e1e1e1e1e1e1e1e1")
	beforeA := harness.SnapshotTenant(t, a.Tenant.TenantID)
	beforeB := harness.SnapshotTenant(t, b.Tenant.TenantID)
	var credentials []harness.NamedCredential
	for _, c := range harness.AllCredentials(a) {
		if allowed[c.Name] {
			credentials = append(credentials, c)
		}
	}
	if len(credentials) != 4 {
		t.Fatalf("%d credentials may verify, want 4", len(credentials))
	}
	for _, c := range credentials {
		for _, environmentID := range []string{b.Tenant.EnvironmentID, "env-does-not-exist"} {
			r := harness.Get(t, l.s, c.Credential, verifyPath(environmentID))
			harness.AssertCode(t, r, http.StatusNotFound, "NOT_FOUND")
		}
	}
	harness.AssertUnchanged(t, a.Tenant.TenantID, beforeA)
	harness.AssertUnchanged(t, b.Tenant.TenantID, beforeB)
}

// The ledger viewer reads (listLedgerEvents, getLedgerEvent, findLedgerEvent, getLedgerTimeline).

// viewBase is the time of seq 1 of a dated chain; seq n is received n-1 hours later.
var viewBase = time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)

// viewChain is an environment whose 14 events (resource, scope and 12 spans) were received one hour apart.
type viewChain struct {
	l      *ledgerSuite
	tenant harness.Tenant
	cred   harness.Credential
	rows   []harness.EventRow
}

// datedChain ingests 12 spans and dates the events one hour apart from viewBase. The ledger is append-only and hashed
// over the receipt time: the update runs with the triggers off (a state the API cannot reach, the chain no longer
// verifies), only so that the reads have known times to page and bucket by.
func (l *ledgerSuite) datedChain(t *testing.T, label string) viewChain {
	t.Helper()
	tenant, cookie := harness.SeedOwnedTenant(t, label)
	ids := make([]string, 12)
	for i := range ids {
		ids[i] = fmt.Sprintf("%016x", 0xa0+i)
	}
	l.ingest(t, tenant, ids...)
	harness.ExecWithoutTriggers(t, `update evidence_event set received_at = $2::timestamptz + (seq - 1) * interval '1 hour' where environment_id = $1`,
		tenant.EnvironmentID, viewBase)
	rows := harness.Events(t, tenant)
	if len(rows) != 14 {
		t.Fatalf("%d ledger rows, want 14", len(rows))
	}
	return viewChain{l: l, tenant: tenant, cred: harness.Credential{Cookie: cookie}, rows: rows}
}

// hoursIn is the time of seq n of a dated chain, written in ISO 8601 as a client sends it.
func hoursIn(hours int) string {
	return harness.ISOText(viewBase.Add(time.Duration(hours) * time.Hour))
}

// list reads a page of the chain with the query pairs.
func (c viewChain) list(t *testing.T, pairs ...string) harness.LedgerPage {
	t.Helper()
	return harness.LedgerList(t, c.l.s, c.cred, c.tenant, pairs...)
}

// desc lists the rows with seq from lo to hi, newest first.
func (c viewChain) desc(lo, hi int) []harness.EventRow {
	var out []harness.EventRow
	for i := hi; i >= lo; i-- {
		out = append(out, c.rows[i-1])
	}
	return out
}

// get answers the read of a path under the ledger route of the chain's environment.
func (c viewChain) get(t *testing.T, route string, pairs ...string) harness.Resp {
	t.Helper()
	return harness.Get(t, c.l.s, c.cred, harness.LedgerPath(c.tenant, route, pairs...))
}

// event reads one event by seq (200, contract checked).
func (c viewChain) event(t *testing.T, seq int) harness.LedgerEvent {
	t.Helper()
	return harness.OK[harness.LedgerEvent](t, c.get(t, fmt.Sprintf("events/%d", seq)))
}

// assertInvalid checks that a read answers 400 VALIDATION, that a validation issue names one of the parameters in
// fields (a 400 names the parameter that is wrong), and that no row of the organization changed.
func (c viewChain) assertInvalid(t *testing.T, route string, fields []string, pairs ...string) {
	t.Helper()
	before := harness.SnapshotTenant(t, c.tenant.TenantID)
	assertNames(t, c.get(t, route, pairs...), fields)
	harness.AssertUnchanged(t, c.tenant.TenantID, before)
}

// assertNames asserts a 400 VALIDATION whose issues name at least one of fields.
func assertNames(t *testing.T, r harness.Resp, fields []string) {
	t.Helper()
	e := harness.AssertCode(t, r, http.StatusBadRequest, "VALIDATION")
	issues, _ := e.Data["issues"].([]any)
	for _, issue := range issues {
		path, _ := issue.(map[string]any)["path"].([]any)
		for _, part := range path {
			if name, ok := part.(string); ok && slices.Contains(fields, name) {
				return
			}
		}
	}
	t.Errorf("no validation issue on any of %v: %s", fields, r.Body)
}

// pagesFrom follows a cursor (older or newer) from page, with the extra query pairs, and returns every page after it.
func (c viewChain) pagesFrom(t *testing.T, page harness.LedgerPage, next func(harness.LedgerPage) *string, pairs ...string) []harness.LedgerPage {
	t.Helper()
	var pages []harness.LedgerPage
	for cursor := next(page); cursor != nil; cursor = next(page) {
		if len(pages) > 20 {
			t.Fatalf("more than 20 pages: the cursors do not end")
		}
		page = c.list(t, append([]string{"cursor", *cursor}, pairs...)...)
		pages = append(pages, page)
	}
	return pages
}

func olderOf(p harness.LedgerPage) *string { return p.OlderCursor }
func newerOf(p harness.LedgerPage) *string { return p.NewerCursor }

// seqLists is the seqs of each page.
func seqLists(pages []harness.LedgerPage) [][]int {
	return harness.Pluck(pages, func(p harness.LedgerPage) []int { return harness.LedgerSeqs(p.Events) })
}

func (l *ledgerSuite) listHead(t *testing.T) {
	c := l.datedChain(t, "view-head")
	before := harness.SnapshotTenant(t, c.tenant.TenantID)
	// Without parameters the page starts at the head and holds up to 50 events (the default limit): all 14.
	page := c.list(t)
	harness.AssertLedgerEvents(t, "events", page.Events, c.desc(1, 14))
	harness.Equal(t, "head", page.Head, harness.LedgerHead{Seq: 14, Hash: &c.rows[13].Hash})
	harness.Equal(t, "floor of a chain that was never cut", page.Floor, (*harness.LedgerFloor)(nil))
	harness.Equal(t, "retentionFrom of an environment that keeps everything", page.RetentionFrom, (*time.Time)(nil))
	harness.Equal(t, "cursors of a page that holds the whole chain", [2]*string{page.OlderCursor, page.NewerCursor}, [2]*string{})
	harness.Equal(t, "head of the second environment", c.list(t, "limit", "1").Head, page.Head)
	harness.AssertUnchanged(t, c.tenant.TenantID, before)

	// An empty chain: no event, no cursor, the head has seq 0 and no hash.
	empty, cookie := harness.SeedOwnedTenant(t, "view-empty")
	none := harness.LedgerList(t, l.s, harness.Credential{Cookie: cookie}, empty)
	harness.Equal(t, "events of an empty chain", len(none.Events), 0)
	harness.Equal(t, "head of an empty chain", none.Head, harness.LedgerHead{Seq: 0, Hash: nil})
	harness.Equal(t, "cursors of an empty page", [2]*string{none.OlderCursor, none.NewerCursor}, [2]*string{})
}

func (l *ledgerSuite) listPages(t *testing.T) {
	c := l.datedChain(t, "view-pages")
	// From the head to the oldest event with the older cursor, then back with the newer cursor.
	first := c.list(t, "limit", "5")
	harness.AssertLedgerEvents(t, "first page", first.Events, c.desc(10, 14))
	harness.Equal(t, "newer cursor of the first page", first.NewerCursor, (*string)(nil))
	down := c.pagesFrom(t, first, olderOf, "limit", "5")
	harness.Equal(t, "pages toward the floor", seqLists(down), [][]int{{9, 8, 7, 6, 5}, {4, 3, 2, 1}})
	harness.AssertLedgerEvents(t, "second page", down[0].Events, c.desc(5, 9))
	harness.AssertLedgerEvents(t, "last page", down[1].Events, c.desc(1, 4))
	harness.Equal(t, "older cursor of the last page", down[1].OlderCursor, (*string)(nil))
	for i, p := range down {
		if p.NewerCursor == nil {
			t.Errorf("page %d toward the floor has no newer cursor", i+1)
		}
		harness.Equal(t, "head of the page", p.Head, first.Head)
	}
	up := c.pagesFrom(t, down[1], newerOf, "limit", "5")
	harness.Equal(t, "pages toward the head", seqLists(up), [][]int{{9, 8, 7, 6, 5}, {14, 13, 12, 11, 10}})
	harness.AssertLedgerEvents(t, "page back", up[0].Events, c.desc(5, 9))
	harness.Equal(t, "newer cursor of the first page again", up[1].NewerCursor, (*string)(nil))
	if up[0].OlderCursor == nil {
		t.Error("the page walked back has no older cursor")
	}
	// the limit bounds the page: exactly 14 fits one page, 13 leaves one older event
	whole := c.list(t, "limit", "14")
	harness.Equal(t, "older cursor when the page holds the whole chain", whole.OlderCursor, (*string)(nil))
	rest := c.list(t, "limit", "13")
	if rest.OlderCursor == nil {
		t.Error("a page of 13 of 14 events has no older cursor")
	}
	harness.Equal(t, "the older page of 13", seqLists(c.pagesFrom(t, rest, olderOf, "limit", "13")), [][]int{{1}})
	harness.Equal(t, "limit 1 walks one event at a time", len(c.pagesFrom(t, c.list(t, "limit", "1"), olderOf, "limit", "1")), 13)
}

func (l *ledgerSuite) listAt(t *testing.T) {
	c := l.datedChain(t, "view-at")
	for _, tc := range []struct {
		name  string
		pairs []string
		want  []int
	}{
		{"at starts the page at that seq and goes older", []string{"at", "8", "limit", "3"}, []int{8, 7, 6}},
		{"at above the head is the page from the head", []string{"at", "99", "limit", "2"}, []int{14, 13}},
		{"at the head is the page from the head", []string{"at", "14", "limit", "2"}, []int{14, 13}},
		{"at 1 is the oldest event alone", []string{"at", "1"}, []int{1}},
		{"atTime starts at the first event received at or after it", []string{"atTime", hoursIn(5), "limit", "3"}, []int{6, 5, 4}},
		{"atTime between two events", []string{"atTime", harness.ISOText(viewBase.Add(5*time.Hour + 30*time.Minute)), "limit", "3"}, []int{7, 6, 5}},
		{"atTime before every event starts at the oldest", []string{"atTime", hoursIn(-5)}, []int{1}},
		{"atTime after every event starts at the head", []string{"atTime", hoursIn(100), "limit", "2"}, []int{14, 13}},
		{"at with a window only filters", []string{"at", "10", "from", hoursIn(2), "to", hoursIn(6)}, []int{6, 5, 4, 3}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			page := c.list(t, tc.pairs...)
			harness.Equal(t, "seqs", harness.LedgerSeqs(page.Events), tc.want)
			rows := make([]harness.EventRow, 0, len(tc.want))
			for _, seq := range tc.want {
				rows = append(rows, c.rows[seq-1])
			}
			harness.AssertLedgerEvents(t, "events", page.Events, rows)
			if tc.pairs[1] == "99" {
				harness.Equal(t, "newer cursor of a page from the head", page.NewerCursor, (*string)(nil))
			}
		})
	}
}

func (l *ledgerSuite) listWindow(t *testing.T) {
	c := l.datedChain(t, "view-window")
	// from is inclusive, to is exclusive: seq 3 is received at hour 2 and seq 7 at hour 6.
	window := []string{"from", hoursIn(2), "to", hoursIn(6)}
	whole := c.list(t, window...)
	harness.AssertLedgerEvents(t, "window", whole.Events, c.desc(3, 6))
	harness.Equal(t, "cursors of a page that holds the window", [2]*string{whole.OlderCursor, whole.NewerCursor}, [2]*string{})
	harness.Equal(t, "head ignores the window", whole.Head, harness.LedgerHead{Seq: 14, Hash: &c.rows[13].Hash})
	// the cursor is bound to the window: the same from and to continue it
	first := c.list(t, append([]string{"limit", "2"}, window...)...)
	harness.Equal(t, "first page of the window", harness.LedgerSeqs(first.Events), []int{6, 5})
	rest := c.pagesFrom(t, first, olderOf, append([]string{"limit", "2"}, window...)...)
	harness.Equal(t, "rest of the window", seqLists(rest), [][]int{{4, 3}})
	harness.Equal(t, "older cursor at the end of the window", rest[0].OlderCursor, (*string)(nil))
	back := c.pagesFrom(t, rest[0], newerOf, append([]string{"limit", "2"}, window...)...)
	harness.Equal(t, "back to the head of the window", seqLists(back), [][]int{{6, 5}})
	harness.Equal(t, "newer cursor at the start of the window", back[0].NewerCursor, (*string)(nil))
	harness.Equal(t, "only from", harness.LedgerSeqs(c.list(t, "from", hoursIn(12)).Events), []int{14, 13})
	harness.Equal(t, "only to", harness.LedgerSeqs(c.list(t, "to", hoursIn(2)).Events), []int{2, 1})
	empty := c.list(t, "from", hoursIn(200))
	harness.Equal(t, "an empty window has no event and no cursor", [3]any{len(empty.Events), empty.OlderCursor, empty.NewerCursor}, [3]any{0, (*string)(nil), (*string)(nil)})
	harness.Equal(t, "head of an empty window", empty.Head, whole.Head)
}

func (l *ledgerSuite) listInvalid(t *testing.T) {
	c := l.datedChain(t, "view-invalid")
	cursor := *c.list(t, "limit", "5").OlderCursor
	windowCursor := *c.list(t, "limit", "2", "from", hoursIn(2), "to", hoursIn(6)).OlderCursor
	other := harness.SeedEnvironment(t, c.tenant, "view-other")
	harness.IngestOK(t, l.s, other.Secret, harness.SpansRequest("svc", "c1c1c1c1c1c1c1c1", "c2c2c2c2c2c2c2c2", "c3c3c3c3c3c3c3c3"))
	for _, tc := range []struct {
		name  string
		pairs []string
		env   string
		names []string
	}{
		{"at and atTime together", []string{"at", "3", "atTime", hoursIn(1)}, "", []string{"at", "atTime"}},
		{"a cursor with at", []string{"cursor", cursor, "at", "3"}, "", []string{"cursor", "at"}},
		{"a cursor with atTime", []string{"cursor", cursor, "atTime", hoursIn(1)}, "", []string{"cursor", "atTime"}},
		{"from after to", []string{"from", hoursIn(6), "to", hoursIn(2)}, "", []string{"from", "to"}},
		{"from equal to to", []string{"from", hoursIn(2), "to", hoursIn(2)}, "", []string{"from", "to"}},
		{"limit 0", []string{"limit", "0"}, "", []string{"limit"}},
		{"limit not a number", []string{"limit", "many"}, "", []string{"limit"}},
		{"at 0", []string{"at", "0"}, "", []string{"at"}},
		{"at negative", []string{"at", "-4"}, "", []string{"at"}},
		{"at not a number", []string{"at", "head"}, "", []string{"at"}},
		{"atTime not a date", []string{"atTime", "yesterday"}, "", []string{"atTime"}},
		{"from not a date", []string{"from", "yesterday"}, "", []string{"from"}},
		{"to not a date", []string{"to", "2026-13-45"}, "", []string{"to"}},
		{"a malformed cursor", []string{"cursor", "not-a-cursor"}, "", []string{"cursor"}},
		{"a cursor of more than 200 characters", []string{"cursor", strings.Repeat("a", 201)}, "", []string{"cursor"}},
		{"a cursor with another window", []string{"cursor", windowCursor, "from", hoursIn(3), "to", hoursIn(6)}, "", []string{"cursor", "from", "to"}},
		{"a cursor of a window without the window", []string{"cursor", windowCursor}, "", []string{"cursor", "from", "to"}},
		{"a cursor with a window it was not made with", []string{"cursor", cursor, "from", hoursIn(2), "to", hoursIn(6)}, "", []string{"cursor", "from", "to"}},
		{"a cursor of another environment", []string{"cursor", cursor}, other.EnvironmentID, []string{"cursor"}},
	} {
		t.Run("answers 400 VALIDATION for "+tc.name, func(t *testing.T) {
			if tc.env != "" {
				before := harness.SnapshotTenant(t, c.tenant.TenantID)
				assertNames(t, harness.Get(t, l.s, c.cred, harness.LedgerPath(other, "events", tc.pairs...)), tc.names)
				harness.AssertUnchanged(t, c.tenant.TenantID, before)
				return
			}
			c.assertInvalid(t, "events", tc.names, tc.pairs...)
		})
	}
	t.Run("accepts limit 101 and limit 500, the largest page", func(t *testing.T) {
		for _, limit := range []string{"101", "500"} {
			page := c.list(t, "limit", limit)
			harness.AssertLedgerEvents(t, "events of limit "+limit, page.Events, c.desc(1, 14))
		}
	})
	t.Run("answers 400 VALIDATION for limit 501 and changes nothing", func(t *testing.T) {
		before := harness.SnapshotTenant(t, c.tenant.TenantID)
		harness.AssertCode(t, c.get(t, "events", "limit", "501"), http.StatusBadRequest, "VALIDATION")
		harness.AssertUnchanged(t, c.tenant.TenantID, before)
	})
}

// expectedEvent is the event a read must give for a ledger row: its summary, the hashes of its neighbours, resource and
// scope events (span events only), and its payload.
func (c viewChain) expectedEvent(row harness.EventRow) harness.LedgerEvent {
	want := harness.LedgerSummaryOf(row)
	if row.Seq < len(c.rows) {
		want.NextHash = &c.rows[row.Seq].Hash
	}
	if row.Kind == "span" {
		want.ResourceHash, want.ScopeHash = &c.rows[0].ContentHash, &c.rows[1].ContentHash
	}
	want.Payload = row.Payload
	return want
}

// assertEvent checks an event read against the row it must show: summary, links and payload.
func (c viewChain) assertEvent(t *testing.T, got harness.LedgerEvent, row harness.EventRow) {
	t.Helper()
	want := c.expectedEvent(row)
	harness.AssertLedgerEvents(t, "summary", []harness.LedgerEvent{got}, []harness.EventRow{row})
	harness.Equal(t, "links", [3]*string{got.NextHash, got.ResourceHash, got.ScopeHash}, [3]*string{want.NextHash, want.ResourceHash, want.ScopeHash})
	harness.Equal(t, "payload", harness.JSONValue(t, got.Payload), harness.JSONValue(t, row.Payload))
	harness.Equal(t, "trace and span refs of a "+row.Kind+" event", [2]bool{got.TraceRef != nil, got.SpanRef != nil}, [2]bool{row.Kind == "span", row.Kind == "span"})
}

func (l *ledgerSuite) getByHash(t *testing.T) {
	c := l.datedChain(t, "view-find")
	before := harness.SnapshotTenant(t, c.tenant.TenantID)
	// Every event by seq and by hash is the same event, with prev and next links, resource and scope hashes and the payload.
	for _, row := range c.rows {
		bySeq := c.event(t, row.Seq)
		c.assertEvent(t, bySeq, row)
		byHash := harness.OK[harness.LedgerEvent](t, c.get(t, "hashes/"+row.Hash))
		harness.Equal(t, "by hash is by seq", byHash, bySeq)
		upper := harness.OK[harness.LedgerEvent](t, c.get(t, "hashes/"+strings.ToUpper(row.Hash)))
		harness.Equal(t, "an uppercase hash is accepted", upper, bySeq)
	}
	// the links walk the chain in both directions
	middle := c.event(t, 7)
	harness.Equal(t, "next hash is the hash of seq 8", middle.NextHash, &c.rows[7].Hash)
	harness.Equal(t, "prev hash is the hash of seq 6", middle.PrevHash, &c.rows[5].Hash)
	harness.Equal(t, "prev hash of seq 8 is this hash", c.event(t, 8).PrevHash, &middle.Hash)
	harness.Equal(t, "the head has no next hash", c.event(t, 14).NextHash, (*string)(nil))
	harness.Equal(t, "the first event has no prev hash", c.event(t, 1).PrevHash, (*string)(nil))
	harness.AssertUnchanged(t, c.tenant.TenantID, before)
}

func (l *ledgerSuite) getFailures(t *testing.T) {
	c := l.datedChain(t, "view-get-errors")
	foreign, _ := harness.SeedOwnedTenant(t, "view-foreign")
	l.ingest(t, foreign, "f1f1f1f1f1f1f1f1")
	foreignHash := harness.Events(t, foreign)[2].Hash
	for _, tc := range []struct {
		name   string
		route  string
		status int
		code   string
		field  string
	}{
		{"a seq after the head", "events/15", http.StatusNotFound, "NOT_FOUND", ""},
		{"seq 0", "events/0", http.StatusBadRequest, "VALIDATION", "seq"},
		{"a seq that is not a number", "events/first", http.StatusBadRequest, "VALIDATION", "seq"},
		{"a hash of 63 characters", "hashes/" + c.rows[0].Hash[1:], http.StatusBadRequest, "VALIDATION", "hash"},
		{"a hash of 65 characters", "hashes/" + c.rows[0].Hash + "0", http.StatusBadRequest, "VALIDATION", "hash"},
		{"a hash with a character that is not hex", "hashes/" + strings.Repeat("g", 64), http.StatusBadRequest, "VALIDATION", "hash"},
		{"a hash of more than 200 characters", "hashes/" + strings.Repeat("a", 201), http.StatusBadRequest, "VALIDATION", "hash"},
		{"a well-formed hash that no event has", "hashes/" + strings.Repeat("0", 64), http.StatusNotFound, "NOT_FOUND", ""},
		{"the hash of an event of another environment", "hashes/" + foreignHash, http.StatusNotFound, "NOT_FOUND", ""},
	} {
		t.Run("answers "+tc.code+" for "+tc.name, func(t *testing.T) {
			before := harness.SnapshotTenant(t, c.tenant.TenantID)
			if tc.field != "" {
				assertNames(t, c.get(t, tc.route), []string{tc.field})
			} else {
				harness.AssertCode(t, c.get(t, tc.route), tc.status, tc.code)
			}
			harness.AssertUnchanged(t, c.tenant.TenantID, before)
		})
	}
}

func (l *ledgerSuite) tombstone(t *testing.T) {
	c := l.datedChain(t, "view-tombstone")
	// A tombstone as the erasure leaves it (identity fields cleared, redacted payload). Built by SQL with the triggers
	// off: the erasure through the API is asserted in the analyticsaccess block.
	harness.ExecWithoutTriggers(t, `update evidence_event set payload = '{"redacted": true}', redacted_at = now(), trace_id = null, span_id = null,
		event_time = null where environment_id = $1 and seq = 5`, c.tenant.EnvironmentID)
	hash := c.rows[4].Hash
	tomb := c.event(t, 5)
	harness.Equal(t, "tombstone", [8]any{tomb.Seq, tomb.Kind, tomb.Redacted, tomb.TraceID, tomb.SpanID, tomb.EventTime, tomb.TraceRef, tomb.SpanRef},
		[8]any{5, "span", true, (*string)(nil), (*string)(nil), (*time.Time)(nil), (*string)(nil), (*string)(nil)})
	harness.Equal(t, "links of a tombstone", [2]*string{tomb.ResourceHash, tomb.ScopeHash}, [2]*string{})
	harness.Equal(t, "payload of a tombstone", harness.JSONValue(t, tomb.Payload), any(map[string]any{"redacted": true}))
	harness.Equal(t, "chain fields of a tombstone", [4]any{tomb.Hash, tomb.ContentHash, tomb.PrevHash, tomb.NextHash},
		[4]any{hash, c.rows[4].ContentHash, c.rows[4].PrevHash, &c.rows[5].Hash})
	harness.Equal(t, "the tombstone by hash", harness.OK[harness.LedgerEvent](t, c.get(t, "hashes/"+hash)), tomb)
	page := c.list(t, "at", "6", "limit", "3")
	harness.Equal(t, "seqs around the tombstone", harness.LedgerSeqs(page.Events), []int{6, 5, 4})
	harness.Equal(t, "redacted flag of each event", harness.Pluck(page.Events, func(e harness.LedgerEvent) bool { return e.Redacted }), []bool{false, true, false})
	listed := page.Events[1]
	harness.Equal(t, "tombstone in the page", [3]any{listed.TraceID, listed.SpanID, listed.EventTime}, [3]any{(*string)(nil), (*string)(nil), (*time.Time)(nil)})
	harness.Equal(t, "the neighbour is untouched", c.event(t, 4).Redacted, false)
}

func (l *ledgerSuite) refs(t *testing.T) {
	tenant, cookie := harness.SeedOwnedTenant(t, "view-refs")
	cred := harness.Credential{Cookie: cookie}
	l.ingest(t, tenant, "d1d1d1d1d1d1d1d1", "d2d2d2d2d2d2d2d2")
	rows := harness.Events(t, tenant)
	now := time.Now()
	window := "from=" + harness.ISOText(now.Add(-time.Hour)) + "&to=" + harness.ISOText(now.Add(time.Hour))
	spans := harness.OK[harness.Page[struct {
		TraceID  string `json:"traceId"`
		SpanID   string `json:"spanId"`
		TraceRef string `json:"traceRef"`
		SpanRef  string `json:"spanRef"`
	}]](t, harness.Get(t, l.s, cred, tenant.API()+"/spans?"+window)).Items
	for _, row := range rows[2:] {
		span := harness.Find(t, spans, "span "+harness.Deref(t, row.SpanID, "span id"), func(s struct {
			TraceID  string `json:"traceId"`
			SpanID   string `json:"spanId"`
			TraceRef string `json:"traceRef"`
			SpanRef  string `json:"spanRef"`
		},
		) bool {
			return s.SpanID == *row.SpanID
		})
		event := harness.OK[harness.LedgerEvent](t, harness.Get(t, l.s, cred, harness.LedgerPath(tenant, fmt.Sprintf("events/%d", row.Seq))))
		harness.Equal(t, "refs of the span event as the Traces read gives them",
			[4]any{event.TraceID, event.SpanID, event.TraceRef, event.SpanRef},
			[4]any{row.TraceID, row.SpanID, &span.TraceRef, &span.SpanRef})
	}
}

// spanSeqRead is the part of a span of listSpans and getTrace that the ledgerSeq tests read.
type spanSeqRead struct {
	TraceID   string `json:"traceId"`
	SpanID    string `json:"spanId"`
	TraceRef  string `json:"traceRef"`
	LedgerSeq int    `json:"ledgerSeq"`
}

// spanLedgerSeq: the ledgerSeq of each span of listSpans and getTrace, and of the span link of getTurn, is >= 1 and
// opens in getLedgerEvent the event of that same trace and span.
func (l *ledgerSuite) spanLedgerSeq(t *testing.T) {
	tenant := harness.IngestFixture(t, l.s, "ctxobs", harness.IngestOptions{})
	cred := harness.OwnerCredential(t, tenant)
	opens := func(what string, seq int, traceID, spanID string) {
		t.Helper()
		if seq < 1 {
			t.Fatalf("%s: ledgerSeq %d, want >= 1", what, seq)
		}
		event := harness.OK[harness.LedgerEvent](t, harness.Get(t, l.s, cred, harness.LedgerPath(tenant, fmt.Sprintf("events/%d", seq))))
		harness.Equal(t, what+": the event of its ledgerSeq", [3]any{event.Kind, harness.Deref(t, event.TraceID, "trace id"), harness.Deref(t, event.SpanID, "span id")},
			[3]any{"span", traceID, spanID})
	}

	now := time.Now()
	window := "from=" + harness.ISOText(now.Add(-time.Hour)) + "&to=" + harness.ISOText(now.Add(time.Hour))
	spans := harness.Paged[spanSeqRead](t, l.s, cred, tenant.API()+"/spans?limit=100&"+window)
	if len(spans) == 0 {
		t.Fatal("listSpans returned no span")
	}
	seqOf := map[string]int{}
	traces := map[string]string{}
	for _, span := range spans {
		opens("listSpans span "+span.SpanID, span.LedgerSeq, span.TraceID, span.SpanID)
		seqOf[span.TraceID+"-"+span.SpanID] = span.LedgerSeq
		traces[span.TraceRef] = span.TraceID
	}

	for traceRef, traceID := range traces {
		detail := harness.OK[struct {
			Spans []spanSeqRead `json:"spans"`
		}](t, harness.Get(t, l.s, cred, tenant.API()+"/traces/"+traceRef))
		for _, span := range detail.Spans {
			opens("getTrace span "+span.SpanID, span.LedgerSeq, traceID, span.SpanID)
			harness.Equal(t, "getTrace and listSpans give the same ledgerSeq", span.LedgerSeq, seqOf[traceID+"-"+span.SpanID])
		}
	}

	// getTurn carries a span link; a turn is read by its trace and span ids, and a span that is no turn answers 404.
	turns := 0
	for _, span := range spans {
		r := harness.Get(t, l.s, cred, tenant.API()+"/turns/"+span.TraceID+"-"+span.SpanID)
		if r.Status == http.StatusNotFound {
			continue
		}
		turn := harness.OK[struct {
			Span struct {
				LedgerSeq *int `json:"ledgerSeq"`
			} `json:"span"`
		}](t, r)
		turns++
		if turn.Span.LedgerSeq == nil {
			t.Fatalf("getTurn %s-%s: span link without ledgerSeq", span.TraceID, span.SpanID)
		}
		opens("getTurn span link "+span.SpanID, *turn.Span.LedgerSeq, span.TraceID, span.SpanID)
		harness.Equal(t, "the span link and listSpans give the same ledgerSeq", *turn.Span.LedgerSeq, span.LedgerSeq)
	}
	if turns == 0 {
		t.Fatal("no span of the fixture is a turn: getTurn gave no span link")
	}
}

func (l *ledgerSuite) timeline(t *testing.T) {
	c := l.datedChain(t, "view-timeline")
	before := harness.SnapshotTenant(t, c.tenant.TenantID)
	read := func(pairs ...string) harness.LedgerTimeline {
		return harness.LedgerTimelineOf(t, l.s, c.cred, c.tenant, pairs...)
	}
	counts := func(tl harness.LedgerTimeline) []int {
		return harness.Pluck(tl.Buckets, func(b harness.LedgerBucket) int { return b.Events })
	}
	ones := []int{1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1}
	// 14 hourly buckets, one event each (every kind counts: seq 1 is a resource and seq 2 a scope).
	hourly := read("from", hoursIn(0), "to", hoursIn(14), "buckets", "14")
	harness.Equal(t, "events per bucket", counts(hourly), ones)
	harness.Equal(t, "window", [2]time.Time{hourly.From, hourly.To}, [2]time.Time{viewBase, viewBase.Add(14 * time.Hour)})
	for i, b := range hourly.Buckets {
		want := [2]time.Time{viewBase.Add(time.Duration(i) * time.Hour), viewBase.Add(time.Duration(i+1) * time.Hour)}
		harness.Equal(t, fmt.Sprintf("bounds of bucket %d", i), [2]time.Time{b.Start, b.End}, want)
	}
	harness.Equal(t, "head, floor and retention of the timeline", [3]any{hourly.Head, hourly.Floor, hourly.RetentionFrom},
		[3]any{harness.LedgerHead{Seq: 14, Hash: &c.rows[13].Hash}, (*harness.LedgerFloor)(nil), (*time.Time)(nil)})
	harness.Equal(t, "two buckets", counts(read("from", hoursIn(0), "to", hoursIn(14), "buckets", "2")), []int{7, 7})
	harness.Equal(t, "one bucket", counts(read("from", hoursIn(-1), "to", hoursIn(20), "buckets", "1")), []int{14})
	// from is inclusive and to exclusive: hours 2 to 6 are seq 3 to 6
	harness.Equal(t, "a window inside the chain", counts(read("from", hoursIn(2), "to", hoursIn(6), "buckets", "4")), []int{1, 1, 1, 1})
	harness.Equal(t, "a window with no event", counts(read("from", hoursIn(50), "to", hoursIn(52), "buckets", "2")), []int{0, 0})
	// the default is 100 buckets, the most is 500, and they sum to the events of the window
	def := read("from", hoursIn(0), "to", hoursIn(14))
	maximum := read("from", hoursIn(0), "to", hoursIn(14), "buckets", "500")
	harness.Equal(t, "default buckets", len(def.Buckets), 100)
	harness.Equal(t, "max buckets", len(maximum.Buckets), 500)
	for _, tl := range []harness.LedgerTimeline{def, maximum} {
		total := 0
		for _, n := range counts(tl) {
			total += n
		}
		harness.Equal(t, "events in the buckets", total, 14)
	}
	harness.AssertUnchanged(t, c.tenant.TenantID, before)
}

// timelineEdges checks the bucket bounds of windows at the limits of the date-time type.
func (l *ledgerSuite) timelineEdges(t *testing.T) {
	c := l.datedChain(t, "view-timeline-edges")
	micro := func(at time.Time) string { return harness.ISOText(at) }
	// year 1 to year 9999 in two buckets: no overflow, two buckets of the same width in whole milliseconds
	from, to := time.Date(1, 1, 1, 0, 0, 0, 0, time.UTC), time.Date(9999, 12, 31, 0, 0, 0, 0, time.UTC)
	long := harness.LedgerTimelineOf(t, l.s, c.cred, c.tenant, "from", micro(from), "to", micro(to), "buckets", "2")
	if len(long.Buckets) != 2 {
		t.Fatalf("%d buckets, want 2", len(long.Buckets))
	}
	b0, b1 := long.Buckets[0], long.Buckets[1]
	harness.Equal(t, "bounds", [3]int64{b0.Start.UnixMicro(), b1.Start.UnixMicro() - b0.End.UnixMicro(), b1.End.UnixMicro()}, [3]int64{from.UnixMicro(), 0, to.UnixMicro()})
	harness.Equal(t, "equal widths", b0.End.UnixMicro()-b0.Start.UnixMicro(), b1.End.UnixMicro()-b1.Start.UnixMicro())
	// the chain was received in 2026, in the first half of the window
	harness.Equal(t, "events of the two buckets", [2]int{b0.Events, b1.Events}, [2]int{14, 0})
	// a window of 3 ms with 5 buckets: widths are whole milliseconds (the precision of the date-times of the API), so one
	// bucket per millisecond; seq 1 is received on the first instant
	short := harness.LedgerTimelineOf(t, l.s, c.cred, c.tenant, "from", harness.ISOText(viewBase), "to", harness.ISOText(viewBase.Add(3*time.Millisecond)), "buckets", "5")
	harness.Equal(t, "buckets of a window shorter than buckets milliseconds", harness.Pluck(short.Buckets, func(b harness.LedgerBucket) [3]int64 {
		return [3]int64{b.Start.UnixMilli() - viewBase.UnixMilli(), b.End.UnixMilli() - viewBase.UnixMilli(), int64(b.Events)}
	}), [][3]int64{{0, 1, 1}, {1, 2, 0}, {2, 3, 0}})
}

// timelineDefaults checks that from and to are optional: a missing to is now, a missing from is to minus 24 hours.
func (l *ledgerSuite) timelineDefaults(t *testing.T) {
	c := l.datedChain(t, "view-timeline-defaults")
	before := harness.SnapshotTenant(t, c.tenant.TenantID)
	read := func(pairs ...string) harness.LedgerTimeline {
		return harness.LedgerTimelineOf(t, l.s, c.cred, c.tenant, pairs...)
	}
	near := func(name string, got, want time.Time) {
		t.Helper()
		if d := got.Sub(want); d < -time.Minute || d > time.Minute {
			t.Errorf("%s: %s, want about %s", name, got, want)
		}
	}
	now := time.Now()
	neither := read()
	near("to without bounds", neither.To, now)
	near("from without bounds", neither.From, now.Add(-24*time.Hour))
	harness.Equal(t, "window of 24 hours", neither.To.Sub(neither.From), 24*time.Hour)
	harness.Equal(t, "default buckets", len(neither.Buckets), 100)
	harness.Equal(t, "head of the timeline without bounds", neither.Head, harness.LedgerHead{Seq: 14, Hash: &c.rows[13].Hash})

	onlyFrom := read("from", hoursIn(0))
	harness.Equal(t, "from kept", onlyFrom.From, viewBase)
	near("to without to", onlyFrom.To, now)

	onlyTo := read("to", hoursIn(5))
	harness.Equal(t, "to kept", onlyTo.To, viewBase.Add(5*time.Hour))
	harness.Equal(t, "from 24 hours before to", onlyTo.From, viewBase.Add(-19*time.Hour))
	total := 0
	for _, b := range onlyTo.Buckets {
		total += b.Events
	}
	// the window ends before hour 5: seq 1 to 5 are inside it
	harness.Equal(t, "events of the window before to", total, 5)
	harness.AssertUnchanged(t, c.tenant.TenantID, before)
}

func (l *ledgerSuite) timelineInvalid(t *testing.T) {
	c := l.datedChain(t, "view-timeline-errors")
	for _, tc := range []struct {
		name  string
		pairs []string
		names []string
	}{
		{"from after to", []string{"from", hoursIn(5), "to", hoursIn(1)}, []string{"from", "to"}},
		{"from equal to to", []string{"from", hoursIn(5), "to", hoursIn(5)}, []string{"from", "to"}},
		{"from not a date", []string{"from", "yesterday", "to", hoursIn(5)}, []string{"from"}},
		{"to not a date", []string{"from", hoursIn(0), "to", "tomorrow"}, []string{"to"}},
		{"0 buckets", []string{"from", hoursIn(0), "to", hoursIn(5), "buckets", "0"}, []string{"buckets"}},
		{"501 buckets", []string{"from", hoursIn(0), "to", hoursIn(5), "buckets", "501"}, []string{"buckets"}},
		{"buckets that are not a number", []string{"from", hoursIn(0), "to", hoursIn(5), "buckets", "many"}, []string{"buckets"}},
	} {
		t.Run("answers 400 VALIDATION for "+tc.name, func(t *testing.T) { c.assertInvalid(t, "timeline", tc.names, tc.pairs...) })
	}
}

// verifiesToday is the verify.per_day count of the tenant for today (UTC); nil while no verification was counted.
func verifiesToday(t *testing.T, tenantID string) *int {
	t.Helper()
	rows := harness.Rows[int](t, `select used::int from limit_counter
		where tenant_id = $1 and name = 'verify.per_day' and period = (now() at time zone 'utc')::date`, tenantID)
	if len(rows) == 0 {
		return nil
	}
	return &rows[0]
}

// assertOnlyVerifyCounter fails unless the usage counter is the only table of the tenant that changed since before.
func assertOnlyVerifyCounter(t *testing.T, tenantID string, before harness.TenantSnapshot) {
	t.Helper()
	harness.Equal(t, "tables changed by verify", harness.ChangedTables(before, harness.SnapshotTenant(t, tenantID)), []string{"limit_counter"})
}

// lockLedger holds an ACCESS EXCLUSIVE lock on evidence_event, as the superuser, until the test ends or unlock runs:
// a read of the ledger waits on it, so the chain check runs into the request statement timeout whatever the length of
// the chain. Nothing else the request reads (session, organization, usage counter) touches that table. Trade-off: a
// plain read of the ledger blocks on nothing narrower (row locks do not stop reads, and a long chain would cost
// thousands of rows of ingest), so the lock is on the whole table. It only reaches this package's tests, which run one
// after another: every package works on its own copy of the database. Keep the window short: take it right before the
// call under test and release it right after.
func lockLedger(t *testing.T) (unlock func()) {
	t.Helper()
	ctx := context.Background()
	conn, err := pgx.Connect(ctx, harness.AdminURL)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	if _, err := conn.Exec(ctx, `begin`); err != nil {
		t.Fatalf("begin: %v", err)
	}
	if _, err := conn.Exec(ctx, `lock table evidence_event in access exclusive mode`); err != nil {
		t.Fatalf("lock: %v", err)
	}
	var once bool
	unlock = func() {
		if !once {
			once = true
			_ = conn.Close(ctx)
		}
	}
	t.Cleanup(unlock)
	return unlock
}

// TestLedgerVerifyDefaultLimit checks the default of verify.per_day (20) with the variable unset.
func TestLedgerVerifyDefaultLimit(t *testing.T) {
	l := &ledgerSuite{s: harness.StartServer(t, harness.WithoutEnv("CTXFLOW_LIMITS_VERIFY_PER_DAY"))}
	t.Run("lets 20 verifications through per UTC day and answers 429 RATE_LIMITED on the 21st", l.defaultLimit)
}

func (l *ledgerSuite) defaultLimit(t *testing.T) {
	tenant, cookie := harness.SeedOwnedTenant(t, "verify-default")
	for i := 1; i <= 20; i++ {
		harness.Equal(t, fmt.Sprintf("verify %d", i), harness.OKExact[harness.VerifyBody](t, l.verify(t, cookie, tenant)), harness.VerifyBody{OK: true})
	}
	harness.Equal(t, "counter", verifiesToday(t, tenant.TenantID), new(20))
	before := harness.SnapshotTenant(t, tenant.TenantID)
	over := l.verify(t, cookie, tenant)
	harness.AssertCode(t, over, http.StatusTooManyRequests, "RATE_LIMITED")
	harness.Equal(t, "Retry-After of the 429", over.Header.Get("Retry-After"), "")
	harness.AssertUnchanged(t, tenant.TenantID, before)
}

// TestLedgerVerifyLimit checks the daily verification limit when CTXFLOW_LIMITS_VERIFY_PER_DAY is set.
func TestLedgerVerifyLimit(t *testing.T) {
	l := &ledgerSuite{s: harness.StartServer(t,
		harness.WithEnv("CTXFLOW_LIMITS_VERIFY_PER_DAY", "3"), harness.WithEnv("CTXFLOW_DB_STATEMENT_TIMEOUT", "2s"))}
	t.Run("counts each verification, answers 429 RATE_LIMITED without reading the chain when used up, and leaves other organizations alone", l.limit)
}

func (l *ledgerSuite) limit(t *testing.T) {
	a, cookieA := harness.SeedOwnedTenant(t, "verify-limit-a")
	b, cookieB := harness.SeedOwnedTenant(t, "verify-limit-b")
	l.ingest(t, a, "f1f1f1f1f1f1f1f1")
	l.ingest(t, b, "f2f2f2f2f2f2f2f2")
	harness.Equal(t, "counter before", verifiesToday(t, a.TenantID), (*int)(nil))
	for i := 1; i <= 3; i++ {
		harness.Equal(t, fmt.Sprintf("verify %d", i), harness.OKExact[harness.VerifyBody](t, l.verify(t, cookieA, a)), harness.VerifyBody{OK: true, Checked: 3})
		harness.Equal(t, fmt.Sprintf("counter after %d", i), verifiesToday(t, a.TenantID), &i)
	}

	// Over the limit nothing is read: with the ledger locked, a read would end in 503 at the statement timeout.
	beforeA, beforeB := harness.SnapshotTenant(t, a.TenantID), harness.SnapshotTenant(t, b.TenantID)
	unlock := lockLedger(t)
	start := time.Now()
	over := l.verify(t, cookieA, a)
	harness.AssertCode(t, over, http.StatusTooManyRequests, "RATE_LIMITED")
	harness.Equal(t, "Retry-After of the 429", over.Header.Get("Retry-After"), "")
	if elapsed := time.Since(start); elapsed > time.Second {
		t.Errorf("the refused call took %v: it waited on the ledger", elapsed)
	}
	unlock()
	harness.AssertUnchanged(t, a.TenantID, beforeA)
	harness.AssertUnchanged(t, b.TenantID, beforeB)
	harness.Equal(t, "counter after the refusal", verifiesToday(t, a.TenantID), new(3))

	// Another organization has its own count.
	harness.Equal(t, "other organization", harness.OKExact[harness.VerifyBody](t, l.verify(t, cookieB, b)), harness.VerifyBody{OK: true, Checked: 3})
	harness.Equal(t, "counter of the other organization", verifiesToday(t, b.TenantID), new(1))
	harness.Equal(t, "counter of the first organization", verifiesToday(t, a.TenantID), new(3))
}

// TestLedgerVerifyTimeout checks that a check that outlasts the request statement timeout answers a declared error.
func TestLedgerVerifyTimeout(t *testing.T) {
	l := &ledgerSuite{s: harness.StartServer(t, harness.WithEnv("CTXFLOW_DB_STATEMENT_TIMEOUT", "1s"))}
	t.Run("answers 503 UNAVAILABLE, not a 500, when the check does not finish within the statement timeout, and changes no ledger row", l.timeout)
}

func (l *ledgerSuite) timeout(t *testing.T) {
	tenant, cookie := harness.SeedOwnedTenant(t, "verify-timeout")
	l.ingest(t, tenant, "a9a9a9a9a9a9a9a9")
	rows := harness.Events(t, tenant)
	unlock := lockLedger(t)
	start := time.Now()
	r := l.verify(t, cookie, tenant)
	e := harness.AssertCode(t, r, http.StatusServiceUnavailable, "UNAVAILABLE")
	if !e.Defined {
		t.Errorf("UNAVAILABLE is not declared by verifyEvidenceChain: %s", r.Body)
	}
	if msg := strings.ToLower(e.Message); !strings.Contains(msg, "too long") || !strings.Contains(msg, "one request") {
		t.Errorf("the message does not say the chain is too long to verify in one request: %q", e.Message)
	}
	if elapsed := time.Since(start); elapsed < 900*time.Millisecond {
		t.Errorf("answered after %v: it did not wait for the statement timeout", elapsed)
	}
	unlock()
	harness.Equal(t, "ledger rows", harness.Events(t, tenant), rows)
	// the chain is intact: without the lock the same call verifies it
	harness.Equal(t, "counter after the timeout (the 503 used one unit)", verifiesToday(t, tenant.TenantID), new(1))
	harness.Equal(t, "verify after the lock", harness.OKExact[harness.VerifyBody](t, l.verify(t, cookie, tenant)), harness.VerifyBody{OK: true, Checked: 3})
	harness.Equal(t, "counter after the second verify", verifiesToday(t, tenant.TenantID), new(2))
}
