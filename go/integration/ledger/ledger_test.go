//go:build integration

// Package ledger tests the evidence ledger: the chain rows POST /v1/traces writes, and chain verify (a valid chain,
// each kind of tampering, who may call it, another organization).
package ledger

import (
	"context"
	"fmt"
	"net/http"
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

// TestLedgerVerifyDefaultLimit checks the default of verify.per_day (20) with the variable unset (AC-9).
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

// TestLedgerVerifyLimit checks the daily verification limit when CTXFLOW_LIMITS_VERIFY_PER_DAY is set (AC-9).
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

// TestLedgerVerifyTimeout checks that a check that outlasts the request statement timeout answers a declared error (AC-9).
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
