//go:build integration

package mcp

import (
	"bytes"
	"encoding/json"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

type toolSuite struct {
	s       *harness.Server
	w       *harness.World
	ids     harness.ReadIDs
	foreign harness.ReadIDs
}

func TestMCPTools(t *testing.T) {
	s := harness.StartServer(t, harness.PrivateModels())
	w := harness.SeedWorld(t, s)
	b := w.B.Tenant
	ts := &toolSuite{
		s: s, w: w, ids: harness.SeedReadWorld(t, s, w),
		// The ids of organization B with placeholder refs: the cases of A's key on them must find nothing.
		foreign: harness.ReadIDs{
			ProjectID: b.ProjectID, Env: b.EnvironmentID, RecordEnv: b.EnvironmentID, ActionEnv: b.EnvironmentID,
			ConversationRef: "c", TurnRef: "t", TraceRef: "AAAAAAAAAAAAAAAAAAAAAA", RunRef: "r", VerificationID: "v", QueueID: "q",
			EvaluatorID: "ev", EvalRunID: "er", PromptID: "p",
			AlertRuleID: "ar", ChannelID: "ch",
		},
	}
	t.Run("has a case for each tool the contract exposes", ts.coversExposed)
	t.Run("returns what its REST route returns (real data) and changes nothing", func(t *testing.T) {
		for _, c := range ts.cases(func(harness.ReadCase) bool { return true }) {
			t.Run(c.OperationID, func(t *testing.T) { ts.sameAsREST(t, c.OperationID) })
		}
	})
	t.Run("with another organization's ids is a NOT_FOUND tool error that leaks nothing", func(t *testing.T) {
		for _, c := range ts.cases(func(c harness.ReadCase) bool { return c.Scoped }) {
			t.Run(c.OperationID, func(t *testing.T) { ts.foreignIDs(t, c.OperationID) })
		}
	})
	t.Run("refuses searchEndUser to a viewer key with FORBIDDEN, as the REST route does", ts.viewerRefused)
	t.Run("starts a ledger verification as the REST route does: owners and admins only, another organization's environment is NOT_FOUND", ts.startsVerification)
}

// startTools are the exposed tools that start work: no read case covers them, each has its own case.
var startTools = []string{"startLedgerVerification"}

// cases are the read cases that are MCP tools and that keep accepts, with the ids of the read world.
func (ts *toolSuite) cases(keep func(harness.ReadCase) bool) []harness.ReadCase {
	var out []harness.ReadCase
	for _, c := range harness.ReadCases(ts.ids) {
		if c.MCP && keep(c) {
			out = append(out, c)
		}
	}
	return out
}

// caseOf is the read case of the operation, built over ids.
func caseOf(t *testing.T, operationID string, ids harness.ReadIDs) harness.ReadCase {
	t.Helper()
	return harness.Find(t, harness.ReadCases(ids), "case "+operationID, func(c harness.ReadCase) bool { return c.OperationID == operationID })
}

func (ts *toolSuite) coversExposed(t *testing.T) {
	var names []string
	for _, c := range harness.ReadCases(harness.ReadIDs{}) {
		if c.MCP {
			names = append(names, c.OperationID)
		}
	}
	names = append(names, startTools...)
	slices.Sort(names)
	harness.Equal(t, "tools of the cases", names, exposedTools(t))
}

// emptyAnswer matches the answers that hold no rows: two empty answers would be equal, so the cases must not give one.
var emptyAnswer = regexp.MustCompile(`^(\[\]|\{\}|null|\{"items":\[\]|\{"erasures":\[\])`)

// noData are the tools whose scenario answer holds no rows: omissions (none in the scenarios).
var noData = []string{"listOmissions"}

func (ts *toolSuite) sameAsREST(t *testing.T, operationID string) {
	tenantID := ts.w.A.Tenant.TenantID
	c := caseOf(t, operationID, ts.ids)
	before := harness.SnapshotTenant(t, tenantID)
	path, body := c.Request()
	key := ts.w.A.ServiceKeys[harness.RoleAdmin]
	rest := harness.API(t, ts.s, harness.Bearer(key.Secret), c.Method, path, body).RequireStatus(t, http.StatusOK)
	var compact bytes.Buffer
	if err := json.Compact(&compact, rest.Body); err != nil {
		t.Fatalf("the REST answer is not JSON: %v\n%s", err, rest.Body)
	}
	if !slices.Contains(noData, operationID) && emptyAnswer.Match(compact.Bytes()) {
		t.Errorf("the REST answer holds no data: %s", compact.Bytes())
	}
	result := harness.CallTool(t, ts.s, key.Secret, operationID, c.Args)
	var fromREST any
	harness.DecodeJSON(t, compact.String(), &fromREST)
	harness.Equal(t, "tool answer", harness.ToolJSON[any](t, result), fromREST)
	harness.AssertUnchanged(t, tenantID, before)
}

func (ts *toolSuite) foreignIDs(t *testing.T, operationID string) {
	c := caseOf(t, operationID, ts.foreign)
	beforeB := harness.SnapshotTenant(t, ts.w.B.Tenant.TenantID)
	result := harness.CallTool(t, ts.s, ts.w.A.ServiceKeys[harness.RoleAdmin].Secret, operationID, c.Args)
	if !result.IsError {
		t.Fatalf("not a tool error: %+v", result)
	}
	harness.Equal(t, "error code", result.ErrorCode(t), "NOT_FOUND")
	for _, secret := range []string{ts.foreign.ProjectID, ts.foreign.Env, ts.w.B.Tenant.TenantID} {
		if strings.Contains(result.Text(t), secret) {
			t.Errorf("the tool error leaks %s: %s", secret, result.Text(t))
		}
	}
	harness.AssertUnchanged(t, ts.w.B.Tenant.TenantID, beforeB)
}

func (ts *toolSuite) viewerRefused(t *testing.T) {
	c := caseOf(t, "searchEndUser", ts.ids)
	viewer := ts.w.A.ServiceKeys[harness.RoleViewer]
	path, body := c.Request()
	harness.AssertCode(t, harness.API(t, ts.s, harness.Bearer(viewer.Secret), http.MethodPost, path, body), http.StatusForbidden, "FORBIDDEN")
	result := harness.CallTool(t, ts.s, viewer.Secret, c.OperationID, c.Args)
	if !result.IsError {
		t.Fatalf("not a tool error: %+v", result)
	}
	harness.Equal(t, "error code", result.ErrorCode(t), "FORBIDDEN")
}

func (ts *toolSuite) startsVerification(t *testing.T) {
	const tool = "startLedgerVerification"
	a, b := ts.w.A, ts.w.B.Tenant
	admin, viewer := a.ServiceKeys[harness.RoleAdmin], a.ServiceKeys[harness.RoleViewer]
	args := map[string]string{"environmentId": ts.ids.Env}
	used := func() []int {
		return harness.Rows[int](t, `select used::int from limit_counter
			where tenant_id = $1 and name = 'verify.per_day' and period = (now() at time zone 'utc')::date`, a.Tenant.TenantID)
	}
	before := used()
	if len(before) != 1 {
		t.Fatalf("verify.per_day counters before the case: %v, want the one of the seeded verification", before)
	}

	// a viewer is refused by the tool as by the route, and nothing starts
	refused := harness.CallTool(t, ts.s, viewer.Secret, tool, args)
	if !refused.IsError {
		t.Fatalf("not a tool error: %+v", refused)
	}
	harness.Equal(t, "viewer error code", refused.ErrorCode(t), "FORBIDDEN")
	harness.Equal(t, "counter after the refusal", used(), before)

	// another organization's environment: NOT_FOUND that leaks nothing
	foreign := harness.CallTool(t, ts.s, admin.Secret, tool, map[string]string{"environmentId": b.EnvironmentID})
	if !foreign.IsError {
		t.Fatalf("not a tool error: %+v", foreign)
	}
	harness.Equal(t, "foreign error code", foreign.ErrorCode(t), "NOT_FOUND")
	if strings.Contains(foreign.Text(t), b.TenantID) {
		t.Errorf("the tool error leaks %s: %s", b.TenantID, foreign.Text(t))
	}

	// an admin key starts one: the same body as the REST route, one unit, and the other tool reads it back
	started := harness.ToolJSON[harness.Verification](t, harness.CallTool(t, ts.s, admin.Secret, tool, args))
	if started.ID == "" || started.ID == ts.ids.VerificationID {
		t.Errorf("the tool answered %+v: not a new verification", started)
	}
	final, _ := harness.WaitVerification(t, ts.s, harness.Bearer(admin.Secret), ts.ids.Env, started.ID)
	harness.Equal(t, "status", final.Status, "succeeded")
	if final.Result == nil || !final.Result.OK {
		t.Errorf("result of the verification: %+v", final.Result)
	}
	read := harness.ToolJSON[harness.Verification](t, harness.CallTool(t, ts.s, admin.Secret, "getLedgerVerification",
		map[string]string{"environmentId": ts.ids.Env, "verificationId": started.ID}))
	harness.Equal(t, "read back by the tool", read, final)
	harness.Equal(t, "one more unit", used(), []int{before[0] + 1})
}
