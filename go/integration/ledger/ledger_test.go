//go:build integration

// Package ledger tests the evidence ledger: the chain rows POST /v1/traces writes, and chain verify (a valid chain,
// each kind of tampering, who may call it, another organization).
package ledger

import (
	"fmt"
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

// verifyBody is the answer of GET /api/v1/environments/{id}/chain/verify (LedgerVerifyBody).
type verifyBody struct {
	OK      bool         `json:"ok"`
	Checked int          `json:"checked"`
	Error   *verifyError `json:"error"`
}

type verifyError struct {
	Seq    int    `json:"seq"`
	Reason string `json:"reason"`
}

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

// head is a row of evidence_chain_head.
type head struct {
	Seq  int    `db:"seq"`
	Hash string `db:"hash"`
}

func headOf(t *testing.T, tenant harness.Tenant) head {
	t.Helper()
	return harness.One[head](t, `select seq::int as seq, hash from evidence_chain_head where environment_id = $1`, tenant.EnvironmentID)
}

func (l *ledgerSuite) gapless(t *testing.T) {
	tenant, cookie := harness.SeedOwnedTenant(t, "rows")
	empty := harness.OK[verifyBody](t, l.verify(t, cookie, tenant))
	harness.Equal(t, "verify of an empty chain", empty, verifyBody{OK: true})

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
	harness.Equal(t, "chain head", headOf(t, tenant), head{Seq: 603, Hash: after[602].Hash})
	harness.Equal(t, "usage counter", harness.Rows[int](t,
		`select spans::int from usage_counter where environment_id = $1`, tenant.EnvironmentID), []int{601})

	verified := harness.OK[verifyBody](t, l.verify(t, cookie, tenant))
	harness.Equal(t, "verify", verified, verifyBody{OK: true, Checked: 603})
	// verify is read-only: no row changed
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
	statuses := make([]int, requests)
	var wg sync.WaitGroup
	for i := range statuses {
		wg.Add(1)
		go func() {
			defer wg.Done()
			statuses[i] = harness.PostTraces(t, l.s, tenant.Secret, harness.SpansRequest("svc", strings.Repeat(fmt.Sprintf("c%d", i), 8))).Status
		}()
	}
	wg.Wait()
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
	harness.Equal(t, "head seq", headOf(t, tenant).Seq, len(rows))
	harness.Equal(t, "verify", harness.OK[verifyBody](t, l.verify(t, cookie, tenant)), verifyBody{OK: true, Checked: len(rows)})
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
	harness.Equal(t, "verify before the tamper", harness.OK[verifyBody](t, l.verify(t, cookie, tenant)), verifyBody{OK: true, Checked: 5})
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

			got := harness.OK[verifyBody](t, l.verify(t, cookie, tenant))
			harness.Equal(t, "verify", got, verifyBody{Error: &verifyError{Seq: c.seq, Reason: c.reason}})
			// read-only: nothing changed, and another organization is not affected
			harness.AssertUnchanged(t, tenant.TenantID, before)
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
			harness.Equal(t, c.Name, harness.OK[verifyBody](t, r), verifyBody{OK: true, Checked: len(rows)})
		case c.Name == "ingest-key":
			harness.AssertCode(t, r, http.StatusUnauthorized, "UNAUTHORIZED")
		default:
			harness.AssertCode(t, r, http.StatusForbidden, "FORBIDDEN")
		}
	}
	harness.AssertEnvelope(t, harness.Raw(t, l.s, http.MethodGet, path, nil, nil), http.StatusUnauthorized)

	harness.AssertUnchanged(t, a.Tenant.TenantID, beforeA)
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
