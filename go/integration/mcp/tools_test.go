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
	s := harness.StartServer(t)
	w := harness.SeedWorld(t, s)
	b := w.B.Tenant
	ts := &toolSuite{
		s: s, w: w, ids: harness.SeedReadWorld(t, s, w),
		// The ids of organization B with placeholder refs: the cases of A's key on them must find nothing.
		foreign: harness.ReadIDs{
			ProjectID: b.ProjectID, Env: b.EnvironmentID, RecordEnv: b.EnvironmentID, ActionEnv: b.EnvironmentID,
			ConversationRef: "c", TurnRef: "t", TraceRef: "AAAAAAAAAAAAAAAAAAAAAA", RunRef: "r",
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
}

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
