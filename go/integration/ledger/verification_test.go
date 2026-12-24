//go:build integration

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

// The background verification of a chain (startLedgerVerification, getLedgerVerification, listLedgerVerifications).

// phaseCodes are the phases of a verification by position (phaseIndex - 1): the contract of LedgerVerificationBody.
var phaseCodes = []string{"floor", "chain", "head"}

// statusRank orders the states of a verification: it only moves forward.
var statusRank = map[string]int{"queued": 0, "running": 1, "succeeded": 2, "failed": 2}

func TestLedgerVerification(t *testing.T) {
	s := harness.StartServer(t)
	l := &ledgerSuite{s: s, w: harness.SeedWorld(t, s)}
	t.Run("runs a verification to the end: 202, phases and progress while it runs, an ok result up to the head, nothing else changed", l.verifyRuns)
	t.Run("verifies a chain of more than one step of the check, up to the head", l.verifyLong)
	t.Run("keeps one active verification per environment: a second start returns it (200) and spends no unit", l.verifyOneActive)
	t.Run("ends a verification of a tampered chain as succeeded with ok false, naming the first event that breaks", l.verifyTampered)
	t.Run("lets every role of the organization read the verifications, only owners and admins start one", l.verifyRoles)
	t.Run("does not let another organization read or start a verification", l.verifyIsolation)
	t.Run("continues a verification after the server was killed in the middle of it", l.verifyResume)
	t.Run("goes on from the new floor when the retention removes events while it runs, and says so", l.verifyFloorRises)
	t.Run("answers simultaneous starts with one run (one 202, the rest 200) and one unit", l.verifySimultaneous)
}

// TestLedgerVerificationLimit checks verify.per_day on the verifications that start in the background.
func TestLedgerVerificationLimit(t *testing.T) {
	l := &ledgerSuite{s: harness.StartServer(t, harness.WithEnv("CTXFLOW_LIMITS_VERIFY_PER_DAY", "3"))}
	t.Run("spends a unit per verification that starts, answers 429 over the limit without reading the chain, and leaves other organizations alone", l.verifyLimit)
	t.Run("answers the second of two simultaneous starts with 200, not 429, when one unit is left", l.verifyLastUnit)
}

// verifiable seeds a tenant whose chain holds a resource, a scope and the spans, and returns it with its owner.
func (l *ledgerSuite) verifiable(t *testing.T, label string, spans ...string) (harness.Tenant, harness.Credential) {
	t.Helper()
	tenant, cookie := harness.SeedOwnedTenant(t, label)
	l.ingest(t, tenant, spans...)
	return tenant, harness.Credential{Cookie: cookie}
}

// executions counts the verification rows of an environment, as the superuser.
func executions(t *testing.T, environmentID string) int {
	t.Helper()
	return harness.One[int](t, `select count(*)::int from job_execution where kind = 'ledger.verify' and environment_id = $1`, environmentID)
}

// start starts a verification and requires the status.
func (l *ledgerSuite) start(t *testing.T, cred harness.Credential, tenant harness.Tenant, status int) harness.Verification {
	t.Helper()
	return harness.DecodeVerification(t, harness.StartVerification(t, l.s, cred, tenant.EnvironmentID), status)
}

// assertProgress checks the states a verification went through: forward only, the phase named by its position, the
// progress inside the phase never above its total.
func assertProgress(t *testing.T, seen []harness.Verification) {
	t.Helper()
	for i, v := range seen {
		if i > 0 {
			if statusRank[v.Status] < statusRank[seen[i-1].Status] || v.PhaseIndex < seen[i-1].PhaseIndex {
				t.Errorf("state %d went backwards: %+v after %+v", i, v, seen[i-1])
			}
		}
		if v.Total != nil && v.Done > *v.Total {
			t.Errorf("state %d: done %d is above total %d", i, v.Done, *v.Total)
		}
		if v.PhaseIndex == 0 {
			harness.Equal(t, fmt.Sprintf("phase of state %d before the first step", i), v.Phase, (*string)(nil))
			continue
		}
		harness.Equal(t, fmt.Sprintf("phase count of state %d", i), v.PhaseCount, len(phaseCodes))
		harness.Equal(t, fmt.Sprintf("phase of state %d", i), v.Phase, &phaseCodes[v.PhaseIndex-1])
	}
}

func (l *ledgerSuite) verifyRuns(t *testing.T) {
	tenant, owner := l.verifiable(t, "verify-runs", "b1b1b1b1b1b1b1b1", "b2b2b2b2b2b2b2b2", "b3b3b3b3b3b3b3b3")
	rows := harness.Events(t, tenant)
	before := harness.SnapshotTenant(t, tenant.TenantID)
	beforeB := harness.SnapshotTenant(t, l.w.B.Tenant.TenantID)

	started := l.start(t, owner, tenant, http.StatusAccepted)
	if started.ID == "" || time.Since(started.RequestedAt) > time.Minute || started.Error != nil {
		t.Errorf("the accepted verification: %+v", started)
	}
	if started.Ended() != (started.Result != nil) {
		t.Errorf("a verification that has not ended has no result, one that ended has: %+v", started)
	}
	final, seen := harness.WaitVerification(t, l.s, owner, tenant.EnvironmentID, started.ID)
	assertProgress(t, append([]harness.Verification{started}, seen...))

	harness.Equal(t, "status", final.Status, "succeeded")
	harness.Equal(t, "result", final.Result, &harness.VerificationResult{OK: true, Checked: len(rows), UpTo: len(rows)})
	harness.Equal(t, "failure of the run", final.Error, (*string)(nil))
	harness.Equal(t, "phase at the end", final.PhaseIndex, len(phaseCodes))
	harness.Equal(t, "phase code at the end", final.Phase, &phaseCodes[len(phaseCodes)-1])
	if final.Paused || final.StartedAt == nil || final.FinishedAt == nil || final.FinishedAt.Before(*final.StartedAt) {
		t.Errorf("times or pause of the ended verification: %+v", final)
	}

	// read back: the same state by the list, with the use of the limit
	list := harness.ListVerifications(t, l.s, owner, tenant.EnvironmentID)
	harness.Equal(t, "listed", list.Verifications, []harness.Verification{final})
	harness.Equal(t, "used today", list.Limit.UsedToday, 1)
	// side effects: one execution, one unit, the chain untouched, nothing else of either organization
	harness.Equal(t, "executions", executions(t, tenant.EnvironmentID), 1)
	harness.Equal(t, "counter", verifiesToday(t, tenant.TenantID), new(1))
	harness.Equal(t, "tables changed", harness.ChangedTables(before, harness.SnapshotTenant(t, tenant.TenantID)), []string{"job_execution", "limit_counter"})
	harness.Equal(t, "ledger rows", harness.Events(t, tenant), rows)
	harness.AssertUnchanged(t, l.w.B.Tenant.TenantID, beforeB)
}

func (l *ledgerSuite) verifyLong(t *testing.T) {
	tenant, _ := harness.SeedOwnedTenant(t, "verify-long")
	owner := harness.Credential{Cookie: harness.SeedSession(t, tenant)}
	const spans, perRequest = 60000, 3000
	for from := 0; from < spans; from += perRequest {
		ids := make([]string, perRequest)
		for i := range ids {
			ids[i] = fmt.Sprintf("%016x", from+i+1)
		}
		l.ingest(t, tenant, ids...)
	}
	head := harness.HeadOf(t, tenant)
	harness.Equal(t, "head seq", head.Seq, spans+2)

	started := l.start(t, owner, tenant, http.StatusAccepted)
	final, seen := harness.WaitVerification(t, l.s, owner, tenant.EnvironmentID, started.ID)
	assertProgress(t, append([]harness.Verification{started}, seen...))
	harness.Equal(t, "result", final.Result, &harness.VerificationResult{OK: true, Checked: head.Seq, UpTo: head.Seq})
	harness.Equal(t, "status", final.Status, "succeeded")
	// inside the phase that checks the chain the progress only grows, and its total does not change
	var done, total int
	for _, v := range seen {
		if v.Phase == nil || *v.Phase != "chain" || v.Total == nil {
			continue
		}
		if v.Done < done || (total != 0 && *v.Total != total) {
			t.Errorf("progress of the chain phase went from %d of %d to %+v", done, total, v)
		}
		done, total = v.Done, *v.Total
	}
}

// waitLedgerReaders waits until a connection of the database is blocked on a lock: the step of a verification that
// reads the locked ledger.
func waitLedgerReaders(t *testing.T) {
	t.Helper()
	harness.Eventually(t, 30*time.Second, func() (bool, bool) {
		return true, harness.One[int](t, `select count(*)::int from pg_stat_activity
			where wait_event_type = 'Lock' and datname = current_database()`) > 0
	})
}

func (l *ledgerSuite) verifyOneActive(t *testing.T) {
	tenant, owner := l.verifiable(t, "verify-active", "c1c1c1c1c1c1c1c1", "c2c2c2c2c2c2c2c2")
	admin := harness.Credential{Cookie: harness.SeedMember(t, tenant, harness.MemberOpts{Role: harness.RoleAdmin}).Cookie}

	// with the ledger locked the first verification cannot end: it stays active
	unlock := lockLedger(t)
	first := l.start(t, owner, tenant, http.StatusAccepted)
	waitLedgerReaders(t)
	harness.Equal(t, "counter after the first start", verifiesToday(t, tenant.TenantID), new(1))
	for _, cred := range []harness.Credential{owner, admin, owner} {
		again := l.start(t, cred, tenant, http.StatusOK)
		harness.Equal(t, "the second start answers the active verification", again.ID, first.ID)
		if again.Ended() {
			t.Errorf("the active verification has ended: %+v", again)
		}
	}
	harness.Equal(t, "counter after the repeated starts", verifiesToday(t, tenant.TenantID), new(1))
	harness.Equal(t, "executions while active", executions(t, tenant.EnvironmentID), 1)
	list := harness.ListVerifications(t, l.s, owner, tenant.EnvironmentID)
	harness.Equal(t, "listed ids while active", harness.Pluck(list.Verifications, func(v harness.Verification) string { return v.ID }), []string{first.ID})
	harness.Equal(t, "used today while active", list.Limit.UsedToday, 1)
	unlock()

	final, _ := harness.WaitVerification(t, l.s, owner, tenant.EnvironmentID, first.ID)
	harness.Equal(t, "the active one ends ok", final.Result, &harness.VerificationResult{OK: true, Checked: 4, UpTo: 4})
	harness.Equal(t, "counter after it ended", verifiesToday(t, tenant.TenantID), new(1))

	// once it ended a start makes a new one, and spends a unit
	second := l.start(t, owner, tenant, http.StatusAccepted)
	if second.ID == first.ID {
		t.Errorf("the start after the end returned the old verification %s", second.ID)
	}
	harness.WaitVerification(t, l.s, owner, tenant.EnvironmentID, second.ID)
	harness.Equal(t, "counter after the second run", verifiesToday(t, tenant.TenantID), new(2))
	list = harness.ListVerifications(t, l.s, owner, tenant.EnvironmentID)
	harness.Equal(t, "listed ids, newest first", harness.Pluck(list.Verifications, func(v harness.Verification) string { return v.ID }), []string{second.ID, first.ID})
	harness.Equal(t, "limit 1", harness.Pluck(harness.ListVerifications(t, l.s, owner, tenant.EnvironmentID, "limit", "1").Verifications,
		func(v harness.Verification) string { return v.ID }), []string{second.ID})
	harness.Equal(t, "executions", executions(t, tenant.EnvironmentID), 2)
}

func (l *ledgerSuite) verifyTampered(t *testing.T) {
	cases := []struct {
		name, reason string
		seq          int
		tamper       func(t *testing.T, tenant harness.Tenant)
	}{
		{"an edited payload", "hash mismatch", 4, func(t *testing.T, tenant harness.Tenant) {
			tamperRow(t, tenant, `payload = jsonb_set(payload, '{span,name}', '"edited"')`)
		}},
		{"a wrong prev_hash", "prev_hash mismatch", 4, func(t *testing.T, tenant harness.Tenant) {
			tamperRow(t, tenant, `prev_hash = $3`, strings.Repeat("0", 64))
		}},
		{"a deleted row", "gap in seq", 4, func(t *testing.T, tenant harness.Tenant) {
			harness.ExecWithoutTriggers(t, `delete from evidence_event where environment_id = $1 and seq = 4`, tenant.EnvironmentID)
		}},
		{"a span whose resource is not in the chain", "span references a missing resource or scope", 5, l.forgeResource},
		{"a head with another hash", "chain head mismatch", 5, func(t *testing.T, tenant harness.Tenant) {
			harness.ExecWithoutTriggers(t, `update evidence_chain_head set hash = $2 where environment_id = $1`, tenant.EnvironmentID, strings.Repeat("a", 64))
		}},
	}
	for _, c := range cases {
		t.Run("names the event of "+c.name, func(t *testing.T) {
			tenant, owner := l.verifiable(t, "verify-tamper", "d1d1d1d1d1d1d1d1", "d2d2d2d2d2d2d2d2", "d3d3d3d3d3d3d3d3")
			c.tamper(t, tenant)
			before := harness.SnapshotTenant(t, tenant.TenantID)
			started := l.start(t, owner, tenant, http.StatusAccepted)
			final, _ := harness.WaitVerification(t, l.s, owner, tenant.EnvironmentID, started.ID)

			// the check ended: the job succeeded, and its result says the chain does not hold
			harness.Equal(t, "status", final.Status, "succeeded")
			harness.Equal(t, "failure of the run itself", final.Error, (*string)(nil))
			if final.Result == nil {
				t.Fatalf("no result: %+v", final)
			}
			harness.Equal(t, "ok", final.Result.OK, false)
			harness.Equal(t, "first failure", final.Result.Error, &harness.VerifyError{Seq: c.seq, Reason: c.reason})
			harness.Equal(t, "up to the head the chain had when it started", final.Result.UpTo, 5)
			// read back, and the database holds the same result; only the run, its unit and the notification of the failure were written
			harness.Equal(t, "listed", harness.ListVerifications(t, l.s, owner, tenant.EnvironmentID).Verifications, []harness.Verification{final})
			harness.Equal(t, "tables changed", harness.ChangedTables(before, harness.SnapshotTenant(t, tenant.TenantID)), []string{"job_execution", "limit_counter", "notification"})
		})
	}
}

func (l *ledgerSuite) verifyRoles(t *testing.T) {
	a := l.w.A
	l.ingest(t, a.Tenant, "e1e1e1e1e1e1e1e1", "e2e2e2e2e2e2e2e2")
	before := harness.SnapshotTenant(t, a.Tenant.TenantID)
	start := func(c harness.NamedCredential) harness.Resp {
		return harness.StartVerification(t, l.s, c.Credential, a.Tenant.EnvironmentID)
	}
	// the refusals leave nothing behind
	for _, c := range harness.AllCredentials(a) {
		switch {
		case allowed[c.Name]:
		case c.Name == "ingest-key":
			harness.AssertCode(t, start(c), http.StatusUnauthorized, "UNAUTHORIZED")
		default:
			harness.AssertCode(t, start(c), http.StatusForbidden, "FORBIDDEN")
		}
	}
	harness.AssertCode(t, harness.StartVerification(t, l.s, harness.Anonymous, a.Tenant.EnvironmentID), http.StatusUnauthorized, "UNAUTHORIZED")
	harness.AssertUnchanged(t, a.Tenant.TenantID, before)
	harness.Equal(t, "executions after the refusals", executions(t, a.Tenant.EnvironmentID), 0)

	// owners and admins start; the ledger is locked so the first one stays active and the others get it back
	unlock := lockLedger(t)
	var id string
	for _, c := range harness.AllCredentials(a) {
		if !allowed[c.Name] {
			continue
		}
		status := http.StatusOK
		if id == "" {
			status = http.StatusAccepted
		}
		v := harness.DecodeVerification(t, start(c), status)
		if id == "" {
			id = v.ID
		}
		harness.Equal(t, c.Name+" gets the one verification", v.ID, id)
	}
	harness.Equal(t, "counter: one unit for the four starts", verifiesToday(t, a.Tenant.TenantID), new(1))
	unlock()
	final, _ := harness.WaitVerification(t, l.s, harness.Credential{Cookie: a.Cookies[harness.RoleOwner]}, a.Tenant.EnvironmentID, id)

	// every credential of the organization reads the list and the verification, the ingest key and no credential do not
	for _, c := range harness.AllCredentials(a) {
		list := harness.Get(t, l.s, c.Credential, harness.VerificationsPath(a.Tenant.EnvironmentID))
		one := harness.Get(t, l.s, c.Credential, harness.VerificationsPath(a.Tenant.EnvironmentID, id))
		if c.Name == "ingest-key" {
			harness.AssertCode(t, list, http.StatusUnauthorized, "UNAUTHORIZED")
			harness.AssertCode(t, one, http.StatusUnauthorized, "UNAUTHORIZED")
			continue
		}
		harness.Equal(t, c.Name+" reads the verification", harness.DecodeVerification(t, one, http.StatusOK), final)
		list.RequireStatus(t, http.StatusOK).ValidateContract(t)
	}
	harness.AssertCode(t, harness.Get(t, l.s, harness.Anonymous, harness.VerificationsPath(a.Tenant.EnvironmentID)), http.StatusUnauthorized, "UNAUTHORIZED")
	harness.Equal(t, "executions", executions(t, a.Tenant.EnvironmentID), 1)
}

func (l *ledgerSuite) verifyIsolation(t *testing.T) {
	tenant, owner := l.verifiable(t, "verify-isolation", "f1f1f1f1f1f1f1f1")
	other, otherOwner := l.verifiable(t, "verify-isolation-other", "f2f2f2f2f2f2f2f2")
	started := l.start(t, owner, tenant, http.StatusAccepted)
	final, _ := harness.WaitVerification(t, l.s, owner, tenant.EnvironmentID, started.ID)
	before := harness.SnapshotWorld(t, &harness.World{A: harness.WorldOrg{Tenant: tenant}, B: harness.WorldOrg{Tenant: other}})

	// the other organization's owner on this environment: nothing is visible and nothing starts
	paths := []string{
		harness.VerificationsPath(tenant.EnvironmentID),
		harness.VerificationsPath(tenant.EnvironmentID, started.ID),
		harness.VerificationsPath(other.EnvironmentID, started.ID), // the id under the caller's own environment
	}
	for _, path := range paths {
		harness.AssertCode(t, harness.Get(t, l.s, otherOwner, path), http.StatusNotFound, "NOT_FOUND")
	}
	harness.AssertCode(t, harness.StartVerification(t, l.s, otherOwner, tenant.EnvironmentID), http.StatusNotFound, "NOT_FOUND")
	harness.AssertCode(t, harness.StartVerification(t, l.s, owner, other.EnvironmentID), http.StatusNotFound, "NOT_FOUND")
	harness.AssertCode(t, harness.Get(t, l.s, owner, harness.VerificationsPath(tenant.EnvironmentID, "does-not-exist")), http.StatusNotFound, "NOT_FOUND")
	harness.AssertCode(t, harness.Get(t, l.s, owner, harness.VerificationsPath("env-does-not-exist")), http.StatusNotFound, "NOT_FOUND")
	harness.Equal(t, "the verification is unchanged", harness.GetVerification(t, l.s, owner, tenant.EnvironmentID, started.ID), final)
	harness.Equal(t, "the other organization has none", harness.ListVerifications(t, l.s, otherOwner, other.EnvironmentID).Verifications, []harness.Verification{})
	after := harness.SnapshotWorld(t, &harness.World{A: harness.WorldOrg{Tenant: tenant}, B: harness.WorldOrg{Tenant: other}})
	harness.Equal(t, "snapshots", after, before)

	// row-level security: as the app role a transaction of the other tenant sees no row of this one
	count := func(tenantID string) (n int) {
		err := harness.AppTx(t, tenantID, "", func(ctx context.Context, tx pgx.Tx) error {
			return tx.QueryRow(ctx, `select count(*) from job_execution where environment_id = $1`, tenant.EnvironmentID).Scan(&n)
		})
		if err != nil {
			t.Fatalf("count as tenant %s: %v", tenantID, err)
		}
		return n
	}
	harness.Equal(t, "rows seen by the owner tenant", count(tenant.TenantID), 1)
	harness.Equal(t, "rows seen by the other tenant", count(other.TenantID), 0)
}

func (l *ledgerSuite) verifyResume(t *testing.T) {
	first := harness.StartServer(t)
	tenant, cookie := harness.SeedOwnedTenant(t, "verify-resume")
	owner := harness.Credential{Cookie: cookie}
	harness.IngestOK(t, first, tenant.Secret, harness.SpansRequest("svc", "a1a1a1a1a1a1a1a1", "a2a2a2a2a2a2a2a2"))
	rows := harness.Events(t, tenant)

	// the ledger is locked: the step of the verification is blocked when the server dies
	unlock := lockLedger(t)
	started := harness.DecodeVerification(t, harness.StartVerification(t, first, owner, tenant.EnvironmentID), http.StatusAccepted)
	waitLedgerReaders(t)
	first.Kill()
	unlock()
	harness.Equal(t, "unit spent", verifiesToday(t, tenant.TenantID), new(1))

	// another server on the same database finishes it: same verification, no new start, no second unit
	second := harness.StartServer(t)
	final, _ := harness.WaitVerification(t, second, owner, tenant.EnvironmentID, started.ID)
	harness.Equal(t, "status", final.Status, "succeeded")
	harness.Equal(t, "result", final.Result, &harness.VerificationResult{OK: true, Checked: len(rows), UpTo: len(rows)})
	harness.Equal(t, "executions", executions(t, tenant.EnvironmentID), 1)
	harness.Equal(t, "counter", verifiesToday(t, tenant.TenantID), new(1))
	harness.Equal(t, "ledger rows", harness.Events(t, tenant), rows)
	harness.Equal(t, "listed", harness.ListVerifications(t, second, owner, tenant.EnvironmentID).Verifications, []harness.Verification{final})
}

func (l *ledgerSuite) verifyLimit(t *testing.T) {
	a, ownerA := l.verifiable(t, "verify-limit-a", "a1a1a1a1a1a1a1a1")
	b, ownerB := l.verifiable(t, "verify-limit-b", "b1b1b1b1b1b1b1b1")
	for i := 1; i <= 2; i++ {
		started := l.start(t, ownerA, a, http.StatusAccepted)
		harness.WaitVerification(t, l.s, ownerA, a.EnvironmentID, started.ID)
		harness.Equal(t, fmt.Sprintf("counter after %d", i), verifiesToday(t, a.TenantID), &i)
	}
	// the third unit is for a verification that stays active; starting again at the limit returns it and spends nothing
	unlock := lockLedger(t)
	third := l.start(t, ownerA, a, http.StatusAccepted)
	waitLedgerReaders(t)
	harness.Equal(t, "again at the limit", l.start(t, ownerA, a, http.StatusOK).ID, third.ID)
	harness.Equal(t, "counter at the limit", verifiesToday(t, a.TenantID), new(3))
	unlock()
	harness.WaitVerification(t, l.s, ownerA, a.EnvironmentID, third.ID)

	// over the limit: 429 with no Retry-After, no execution, and the chain is not read (it is locked and the call is quick)
	beforeA, beforeB := harness.SnapshotTenant(t, a.TenantID), harness.SnapshotTenant(t, b.TenantID)
	unlock = lockLedger(t)
	began := time.Now()
	over := harness.StartVerification(t, l.s, ownerA, a.EnvironmentID)
	harness.AssertCode(t, over, http.StatusTooManyRequests, "RATE_LIMITED")
	harness.Equal(t, "Retry-After of the 429", over.Header.Get("Retry-After"), "")
	if elapsed := time.Since(began); elapsed > time.Second {
		t.Errorf("the refused call took %v: it waited on the ledger", elapsed)
	}
	unlock()
	harness.AssertUnchanged(t, a.TenantID, beforeA)
	harness.AssertUnchanged(t, b.TenantID, beforeB)
	harness.Equal(t, "executions of the organization", executions(t, a.EnvironmentID), 3)
	harness.Equal(t, "counter after the refusal", verifiesToday(t, a.TenantID), new(3))

	// the list shows the use of the limit
	today := time.Now().UTC().Truncate(24 * time.Hour)
	limit := harness.ListVerifications(t, l.s, ownerA, a.EnvironmentID).Limit
	harness.Equal(t, "limit", limit, harness.VerificationLimit{PerDay: new(3), UsedToday: 3, ResetsAt: today.Add(24 * time.Hour)})

	// another organization has its own count and still starts
	started := l.start(t, ownerB, b, http.StatusAccepted)
	final, _ := harness.WaitVerification(t, l.s, ownerB, b.EnvironmentID, started.ID)
	harness.Equal(t, "other organization", final.Result, &harness.VerificationResult{OK: true, Checked: 3, UpTo: 3})
	harness.Equal(t, "counter of the other organization", verifiesToday(t, b.TenantID), new(1))
	harness.Equal(t, "counter of the first organization", verifiesToday(t, a.TenantID), new(3))
	harness.Equal(t, "limit of the other organization", harness.ListVerifications(t, l.s, ownerB, b.EnvironmentID).Limit.UsedToday, 1)
}

// simultaneous starts n verifications at once with the ledger locked (so the first one stays active) and checks the
// answers: one 202 and n-1 times 200, all of the same run, and one unit.
func (l *ledgerSuite) simultaneous(t *testing.T, tenant harness.Tenant, owner harness.Credential, n, unitsBefore int) {
	t.Helper()
	unlock := lockLedger(t)
	answers := harness.StartVerificationsConcurrently(t, l.s, owner, tenant.EnvironmentID, n)
	var statuses []int
	var ids []string
	for _, r := range answers {
		statuses = append(statuses, r.Status)
		if r.Status == http.StatusOK || r.Status == http.StatusAccepted {
			ids = append(ids, harness.DecodeVerification(t, r, r.Status).ID)
		}
	}
	slices.Sort(statuses)
	want := []int{http.StatusOK, http.StatusAccepted}
	if n > 2 {
		want = append(slices.Repeat([]int{http.StatusOK}, n-1), http.StatusAccepted)
	}
	harness.Equal(t, "statuses", statuses, want)
	harness.Equal(t, "ids", slices.Compact(slices.Sorted(slices.Values(ids))), ids[:1])
	harness.Equal(t, "units spent", verifiesToday(t, tenant.TenantID), new(unitsBefore+1))
	harness.Equal(t, "runs", executions(t, tenant.EnvironmentID), unitsBefore+1)
	unlock()
	harness.WaitVerification(t, l.s, owner, tenant.EnvironmentID, ids[0])
}

func (l *ledgerSuite) verifySimultaneous(t *testing.T) {
	for _, n := range []int{2, 2, 6} {
		tenant, owner := l.verifiable(t, "verify-simultaneous", "a1a1a1a1a1a1a1a1")
		l.simultaneous(t, tenant, owner, n, 0)
	}
}

func (l *ledgerSuite) verifyLastUnit(t *testing.T) {
	tenant, owner := l.verifiable(t, "verify-last-unit", "a1a1a1a1a1a1a1a1")
	for range 2 {
		started := l.start(t, owner, tenant, http.StatusAccepted)
		harness.WaitVerification(t, l.s, owner, tenant.EnvironmentID, started.ID)
	}
	harness.Equal(t, "units before", verifiesToday(t, tenant.TenantID), new(2))
	l.simultaneous(t, tenant, owner, 2, 2)
	harness.Equal(t, "units at the end", verifiesToday(t, tenant.TenantID), new(3))
}

// verifyFloorRises moves the ledger of a tenant ten days back, adds a batch of today, starts a verification and
// holds it after its first step; then the retention cut removes the old batch and the run goes on from the new floor.
func (l *ledgerSuite) verifyFloorRises(t *testing.T) {
	tenant := harness.IngestFixture(t, l.s, "ctxobs", harness.IngestOptions{})
	owner := harness.Credential{Cookie: harness.SeedSession(t, tenant)}
	const tenDaysAgo = `date_trunc('day', now()) - interval '10 days' + interval '12 hours'`
	// the ledger is append-only: the update runs with the triggers off, only to date the first batch
	harness.ExecWithoutTriggers(t, `update evidence_event set received_at = `+tenDaysAgo+` where environment_id = $1`, tenant.EnvironmentID)
	oldHead := harness.HeadOf(t, tenant)
	harness.IngestFixtureInto(t, l.s, tenant, "ctxobs", harness.IngestOptions{Transform: harness.RenewIDs("dead", "")})
	head := harness.HeadOf(t, tenant)
	if head.Seq <= oldHead.Seq {
		t.Fatalf("the second batch wrote no event: head %d after %d", head.Seq, oldHead.Seq)
	}
	settings := "/api/v1/projects/" + tenant.ProjectID + "/environments/" + tenant.EnvironmentID + "/settings"
	harness.API(t, l.s, owner, http.MethodPatch, settings, map[string]any{"ledgerRetentionDays": 3}).RequireStatus(t, http.StatusOK)

	// the run reads the floor and the head (none cut yet), then its next step waits on the locked ledger
	unlock := lockLedger(t)
	started := l.start(t, owner, tenant, http.StatusAccepted)
	waitLedgerReaders(t)
	harness.Eventually(t, 30*time.Second, func() (bool, bool) {
		return true, harness.GetVerification(t, l.s, owner, tenant.EnvironmentID, started.ID).PhaseIndex >= 1
	})
	// that step is dropped, as a restart would, and the retention cuts the old batch while the run is waiting
	harness.Exec(t, `select pg_terminate_backend(pid) from pg_stat_activity
		where wait_event_type = 'Lock' and datname = current_database() and pid <> pg_backend_pid()`)
	unlock()
	harness.RunTaskUntil(t, l.s, harness.TaskLedgerSweep, func() bool {
		return harness.One[int](t, `select count(*)::int from evidence_event where environment_id = $1 and seq <= $2`, tenant.EnvironmentID, oldHead.Seq) == 0
	}, 0)

	final, seen := harness.WaitVerification(t, l.s, owner, tenant.EnvironmentID, started.ID)
	assertProgress(t, append([]harness.Verification{started}, seen...))
	harness.Equal(t, "status", final.Status, "succeeded")
	harness.Equal(t, "result", final.Result, &harness.VerificationResult{
		OK: true, Checked: head.Seq - oldHead.Seq, UpTo: head.Seq, Floor: &oldHead.Seq, FloorRaised: true,
	})
}
