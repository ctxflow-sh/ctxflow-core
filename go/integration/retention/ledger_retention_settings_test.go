//go:build integration

package retention

import (
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

type ledgerSettingsSuite struct {
	s *harness.Server
	w *harness.World
	// second is a second environment of the project of organization A.
	second harness.Tenant
	// tag makes the end users of the scope case unique to this run.
	tag string
}

func TestLedgerRetentionSettings(t *testing.T) {
	s := harness.StartServer(t)
	w := harness.SeedWorld(t, s)
	l := &ledgerSettingsSuite{s: s, w: w, second: harness.SeedEnvironment(t, w.A.Tenant, "second"), tag: uuid.NewString()[:8]}
	t.Run("lifecycle: set, read back, clear; the ledger is not touched", l.lifecycle)
	t.Run("scope: only an environment with a retention is cut; another environment and another organization keep their rows", l.scope)
	t.Run("roles on PATCH environment settings", l.roles)
	t.Run("an environment of another organization is 404 and neither organization changes", l.otherOrganization)
	t.Run("invalid input gets 400 VALIDATION and writes nothing", l.invalidInput)
	t.Run("refuses a value above retention.max_days, and forever, with 409 LIMIT_EXCEEDED", l.maxDays)
}

// ledgerSweepResult is the result of a run of the ledger sweep (only the count a test reads).
type ledgerSweepResult struct {
	Failed int `json:"failed"`
}

func (l *ledgerSettingsSuite) owner() harness.Credential {
	return harness.Credential{Cookie: l.w.A.Cookies[harness.RoleOwner]}
}

// settings calls a settings route as cred.
func (l *ledgerSettingsSuite) settings(t *testing.T, cred harness.Credential, method, path string, days any) harness.Resp {
	t.Helper()
	var body any
	if method == http.MethodPatch {
		body = map[string]any{"ledgerRetentionDays": days}
	}
	return harness.API(t, l.s, cred, method, path, body)
}

// ledgerRetentionDays is the ledger retention of an environment in the database (nil when it has none).
func ledgerRetentionDays(t *testing.T, environmentID string) *int {
	t.Helper()
	return harness.One[*int](t, `select ledger_retention_days from environment where id = $1`, environmentID)
}

// ledgerSeqs lists the seq of the ledger rows of an environment.
func ledgerSeqs(t *testing.T, environmentID string) []int {
	t.Helper()
	return harness.Rows[int](t, `select seq::int from evidence_event where environment_id = $1 order by seq`, environmentID)
}

// assertDefined asserts an error envelope that the spec declares, with the status and the code.
func assertDefined(t *testing.T, r harness.Resp, status int, code string) harness.Envelope {
	t.Helper()
	e := harness.AssertCode(t, r, status, code)
	if !e.Defined {
		t.Errorf("the error %s of %d is not declared in the spec", code, status)
	}
	return e
}

func (l *ledgerSettingsSuite) lifecycle(t *testing.T) {
	tenant, owner := l.w.A.Tenant, l.owner()
	path := ledgerSettingsPath(tenant.ProjectID, tenant.EnvironmentID)
	harness.IngestOK(t, l.s, tenant.Secret, ledgerRetentionSpan(ledgerRetentionHex("a1"), "00000000000000a1", ""))
	ledger := ledgerSeqs(t, tenant.EnvironmentID)
	if len(ledger) == 0 {
		t.Fatal("the ingest wrote no ledger row")
	}
	read := func(want *int) {
		t.Helper()
		got := harness.OK[ledgerRetentionSettings](t, l.settings(t, owner, http.MethodGet, path, nil))
		harness.Equal(t, "settings", got, ledgerRetentionSettings{LedgerRetentionDays: want})
	}
	read(nil)

	set := harness.OK[ledgerRetentionSettings](t, l.settings(t, owner, http.MethodPatch, path, 7))
	harness.Equal(t, "settings after PATCH", set, ledgerRetentionSettings{LedgerRetentionDays: harness.Ptr(7)})
	harness.Equal(t, "retention in the database", ledgerRetentionDays(t, tenant.EnvironmentID), harness.Ptr(7))
	read(harness.Ptr(7))
	harness.Equal(t, "ledger rows", ledgerSeqs(t, tenant.EnvironmentID), ledger)
	// Only that environment changes.
	harness.Equal(t, "retention of the other environment", ledgerRetentionDays(t, l.second.EnvironmentID), (*int)(nil))

	cleared := harness.OK[ledgerRetentionSettings](t, l.settings(t, owner, http.MethodPatch, path, nil))
	harness.Equal(t, "settings after clearing", cleared, ledgerRetentionSettings{})
	harness.Equal(t, "retention in the database after clearing", ledgerRetentionDays(t, tenant.EnvironmentID), (*int)(nil))
	read(nil)
	harness.Equal(t, "ledger rows after clearing", ledgerSeqs(t, tenant.EnvironmentID), ledger)
}

// ledgerUserRefs lists the end users the lookup of an environment holds.
func ledgerUserRefs(t *testing.T, environmentID string) []string {
	t.Helper()
	return harness.Rows[string](t, `select user_ref from end_user_trace where environment_id = $1 order by user_ref`, environmentID)
}

// seedOldAndNew ingests an old span (its rows moved ten days back) and a newer one into each tenant.
func (l *ledgerSettingsSuite) seedOldAndNew(t *testing.T, tenants []harness.Tenant) {
	t.Helper()
	for i, tenant := range tenants {
		harness.IngestOK(t, l.s, tenant.Secret, ledgerRetentionSpan(
			ledgerRetentionHex(fmt.Sprintf("b%d", i)), fmt.Sprintf("00000000000000b%d", i), fmt.Sprintf("old-user-%d-%s", i, l.tag)))
		ledgerRetentionMoveBack(t, tenant.EnvironmentID)
		// A newer span, so the cut falls between the old rows and this one.
		harness.IngestOK(t, l.s, tenant.Secret, ledgerRetentionSpan(
			ledgerRetentionHex(fmt.Sprintf("c%d", i)), fmt.Sprintf("00000000000000c%d", i), fmt.Sprintf("new-user-%d-%s", i, l.tag)))
	}
}

func (l *ledgerSettingsSuite) scope(t *testing.T) {
	with, without, other := l.w.A.Tenant, l.second, l.w.B.Tenant
	l.seedOldAndNew(t, []harness.Tenant{with, without, other})
	beforeWithout, beforeOther, beforeWith := ledgerSeqs(t, without.EnvironmentID), ledgerSeqs(t, other.EnvironmentID), ledgerSeqs(t, with.EnvironmentID)
	hashBefore := map[int]string{}
	for _, row := range harness.Rows[ledgerRetentionChainRow](t, `select seq::int as seq, hash from evidence_event where environment_id = $1`, with.EnvironmentID) {
		hashBefore[row.Seq] = row.Hash
	}
	lookupBefore := ledgerUserRefs(t, with.EnvironmentID)
	harness.Equal(t, "end users of the environment before the cut", len(lookupBefore), 2)
	lookupWithout, lookupOther := ledgerUserRefs(t, without.EnvironmentID), ledgerUserRefs(t, other.EnvironmentID)
	textOther := harness.Rows[string](t, `select id::text from span_text where environment_id = $1`, other.EnvironmentID)
	harness.OK[ledgerRetentionSettings](t, l.settings(t, l.owner(), http.MethodPatch, ledgerSettingsPath(with.ProjectID, with.EnvironmentID), 3))

	// The test route runs the task twice and answers with the last run, so the trimmed count of the run that did the
	// work is not observable: it is asserted from the database (rows gone, floor).
	for run := 0; run < 10 && len(ledgerSeqs(t, with.EnvironmentID)) >= len(beforeWith); run++ {
		harness.Equal(t, "failed environments", harness.RunTask[ledgerSweepResult](t, l.s, harness.TaskLedgerSweep).Failed, 0)
	}

	after := ledgerSeqs(t, with.EnvironmentID)
	// Rows newer than the cut stay (the span of today and its resource and scope), the old ones go.
	if len(after) == 0 {
		t.Fatal("the sweep deleted every row")
	}
	var deleted []int
	for _, seq := range beforeWith {
		if !slices.Contains(after, seq) {
			deleted = append(deleted, seq)
		}
	}
	harness.Equal(t, "rows kept plus rows deleted", len(after)+len(deleted), len(beforeWith))
	if len(deleted) == 0 {
		t.Fatal("the sweep deleted no row")
	}
	harness.Equal(t, "rows received before the cut", len(harness.Rows[int](t, `select 1 from evidence_event where environment_id = $1
		and received_at < date_trunc('day', now() - interval '3 days')`, with.EnvironmentID)), 0)
	floor := harness.One[ledgerRetentionChainRow](t, `select seq::int as seq, hash from evidence_chain_floor where environment_id = $1`, with.EnvironmentID)
	// The floor is the last deleted event: its hash is the one that event had.
	harness.Equal(t, "hash of the floor", floor.Hash, hashBefore[floor.Seq])
	harness.Equal(t, "seq of the floor", floor.Seq, slices.Max(deleted))
	// The end-user lookup of the deleted trace goes; the one of the trace after the cut stays.
	var wantLookup []string
	for _, u := range lookupBefore {
		if strings.HasPrefix(u, "new-user-") {
			wantLookup = append(wantLookup, u)
		}
	}
	harness.Equal(t, "end users after the cut", ledgerUserRefs(t, with.EnvironmentID), wantLookup)
	harness.Equal(t, "end users of the other environment", ledgerUserRefs(t, without.EnvironmentID), lookupWithout)
	harness.Equal(t, "end users of the other organization", ledgerUserRefs(t, other.EnvironmentID), lookupOther)
	// The environment with no retention and the other organization are untouched.
	harness.Equal(t, "rows of the environment without retention", ledgerSeqs(t, without.EnvironmentID), beforeWithout)
	harness.Equal(t, "rows of the other organization", ledgerSeqs(t, other.EnvironmentID), beforeOther)
	harness.Equal(t, "floors of the others", len(harness.Rows[int](t, `select 1 from evidence_chain_floor where environment_id = any($1)`,
		[]string{without.EnvironmentID, other.EnvironmentID})), 0)
	harness.Equal(t, "text of the other organization", harness.Rows[string](t, `select id::text from span_text where environment_id = $1`, other.EnvironmentID), textOther)
	// The chain of the cut environment still verifies from its floor.
	verify := harness.Get(t, l.s, l.owner(), "/api/v1/environments/"+with.EnvironmentID+"/chain/verify")
	got := harness.OK[ledgerVerifyFloor](t, verify)
	if !got.OK || got.Floor != floor.Seq {
		t.Errorf("verify: %+v, want ok from floor %d", got, floor.Seq)
	}
}

func (l *ledgerSettingsSuite) roles(t *testing.T) {
	tenant := l.w.A.Tenant
	path := ledgerSettingsPath(tenant.ProjectID, tenant.EnvironmentID)
	codes := map[int]string{http.StatusUnauthorized: "UNAUTHORIZED", http.StatusForbidden: "FORBIDDEN"}
	for _, c := range harness.AllCredentials(l.w.A) {
		status := http.StatusForbidden
		switch c.Name {
		case "cookie:owner", "cookie:admin", "service-key:admin", "personal-token:owner":
			status = http.StatusOK
		case "ingest-key":
			status = http.StatusUnauthorized
		}
		t.Run(fmt.Sprintf("%s on PATCH environment settings gets %d", c.Name, status), func(t *testing.T) {
			before := harness.SnapshotTenant(t, tenant.TenantID)
			r := l.settings(t, c.Credential, http.MethodPatch, path, 14)
			if status != http.StatusOK {
				assertDefined(t, r, status, codes[status])
				harness.AssertUnchanged(t, tenant.TenantID, before)
				return
			}
			harness.Equal(t, "settings", harness.OK[ledgerRetentionSettings](t, r), ledgerRetentionSettings{LedgerRetentionDays: harness.Ptr(14)})
			harness.Equal(t, "retention in the database", ledgerRetentionDays(t, tenant.EnvironmentID), harness.Ptr(14))
		})
	}
}

func (l *ledgerSettingsSuite) otherOrganization(t *testing.T) {
	a, b := l.w.A.Tenant, l.w.B.Tenant
	paths := []struct{ name, path string }{
		{"environment and project of the other organization", ledgerSettingsPath(b.ProjectID, b.EnvironmentID)},
		// B's environment under A's project: the environment is not in that project.
		{"environment of the other organization under the own project", ledgerSettingsPath(a.ProjectID, b.EnvironmentID)},
	}
	for _, method := range []string{http.MethodGet, http.MethodPatch} {
		t.Run(method+" on an environment of another organization is 404 and neither organization changes", func(t *testing.T) {
			before, otherBefore := harness.SnapshotTenant(t, a.TenantID), harness.SnapshotTenant(t, b.TenantID)
			for _, p := range paths {
				assertDefined(t, l.settings(t, l.owner(), method, p.path, 9), http.StatusNotFound, "NOT_FOUND")
			}
			harness.AssertUnchanged(t, a.TenantID, before)
			harness.AssertUnchanged(t, b.TenantID, otherBefore)
		})
	}
}

func (l *ledgerSettingsSuite) invalidInput(t *testing.T) {
	tenant := l.w.A.Tenant
	cases := []struct {
		name string
		body map[string]any
	}{
		{"field missing", map[string]any{}},
		{"not an integer", map[string]any{"ledgerRetentionDays": 1.5}},
		{"a string", map[string]any{"ledgerRetentionDays": "7"}},
		{"0", map[string]any{"ledgerRetentionDays": 0}},
		{"3651", map[string]any{"ledgerRetentionDays": 3651}},
	}
	for _, c := range cases {
		t.Run(c.name+" gets 400 VALIDATION and writes nothing", func(t *testing.T) {
			before := harness.SnapshotTenant(t, tenant.TenantID)
			r := harness.API(t, l.s, l.owner(), http.MethodPatch, ledgerSettingsPath(tenant.ProjectID, tenant.EnvironmentID), c.body)
			assertDefined(t, r, http.StatusBadRequest, "VALIDATION")
			harness.AssertUnchanged(t, tenant.TenantID, before)
		})
	}
}

func (l *ledgerSettingsSuite) maxDays(t *testing.T) {
	capped := harness.StartServer(t, harness.WithEnv("CTXFLOW_LIMITS_RETENTION_MAX_DAYS", "100"))
	cl := &ledgerSettingsSuite{s: capped, w: harness.SeedWorld(t, capped)}
	tenant, owner := cl.w.A.Tenant, cl.owner()
	path := ledgerSettingsPath(tenant.ProjectID, tenant.EnvironmentID)
	before := harness.SnapshotTenant(t, tenant.TenantID)
	for _, value := range []any{101, nil} {
		e := assertDefined(t, cl.settings(t, owner, http.MethodPatch, path, value), http.StatusConflict, "LIMIT_EXCEEDED")
		harness.Equal(t, fmt.Sprintf("data for %v", value), e.Data, map[string]any{"code": "limit_reached", "limit": "retention.max_days", "max": float64(100)})
	}
	harness.AssertUnchanged(t, tenant.TenantID, before)
	at := harness.OK[ledgerRetentionSettings](t, cl.settings(t, owner, http.MethodPatch, path, 100))
	harness.Equal(t, "settings at the maximum", at, ledgerRetentionSettings{LedgerRetentionDays: harness.Ptr(100)})
	read := harness.OK[ledgerRetentionSettings](t, cl.settings(t, owner, http.MethodGet, path, nil))
	harness.Equal(t, "settings read back", read, at)
}
