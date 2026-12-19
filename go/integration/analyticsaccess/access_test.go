//go:build integration

package analyticsaccess

import (
	"maps"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

// accessSuite runs every read procedure of the API over the read scenarios of organization A of a world, as every
// credential of it, and over the ids of organization B.
type accessSuite struct {
	s     *harness.Server
	w     *harness.World
	ids   harness.ReadIDs
	other harness.ReadIDs
	owner harness.Credential
}

// placeholderIDs are ids for the tables of cases that are built before the world exists and only use names and flags.
var placeholderIDs = harness.ReadIDs{
	ProjectID: "p", Env: "e", RecordEnv: "e", ActionEnv: "e", ConversationRef: "c", TurnRef: "t",
	TraceRef: "AAAAAAAAAAAAAAAAAAAAAA", RunRef: "r",
}

// notRead are the GET operations of the API that the read cases leave to the blocks that own them.
var notRead = []string{
	// instance and public reads
	"getHealth", "getIngestHealth", "getLegalLinks", "getAuthProviders", "getRebuildStatus", "getDemoAgentStatus",
	"getEntitlements", "getLicenseStatus", "getPasswordStatus",
	// invitations, deletion and purge
	"getInvitationPreview", "getAccountDeleteImpact", "listDeletedOrganizations", "listDeletedProjects",
	"getOrganizationDeleteImpact", "getPendingOrganizationImpact", "getProjectPendingImpact", "getProjectDeleteImpact",
	"listDeletedEnvironments", "getEnvironmentDeleteImpact", "getEnvironmentPendingImpact",
	// credentials and OAuth
	"listApiKeys", "listServiceKeys", "listPersonalTokens", "getOAuthConsentClient", "listOAuthConsents",
	// a pipeline item path needs an item of a run
	"getPipelineRunItemPath",
	// organization and session routes
	"getSession", "getActiveMember", "getActiveMemberRole", "getFullOrganization", "getInvitation", "getOrganizationOfSession",
	"listInvitations", "listMembers", "listOrganizations", "listUserInvitations",
}

// adminCredentials are the credentials of an organization that may call the reads only an owner or an admin may.
var adminCredentials = []string{"cookie:owner", "cookie:admin", "service-key:admin", "personal-token:owner"}

// mayCall reports whether the credential may call the case.
func mayCall(name string, c harness.ReadCase) bool {
	return !c.AdminOnly || slices.Contains(adminCredentials, name)
}

// operations lists the operation ids of the read cases that keep accepts.
func operations(keep func(harness.ReadCase) bool) []string {
	var ops []string
	for _, c := range harness.ReadCases(placeholderIDs) {
		if keep(c) {
			ops = append(ops, c.OperationID)
		}
	}
	return ops
}

func allOperations(harness.ReadCase) bool { return true }

// eachOperation runs fn as one subtest per operation.
func eachOperation(t *testing.T, ops []string, fn func(t *testing.T, op string)) {
	t.Helper()
	for _, op := range ops {
		t.Run(op, func(t *testing.T) { fn(t, op) })
	}
}

// caseOf is the case of the operation over the ids.
func caseOf(t *testing.T, op string, ids harness.ReadIDs) harness.ReadCase {
	t.Helper()
	for _, c := range harness.ReadCases(ids) {
		if c.OperationID == op {
			return c
		}
	}
	t.Fatalf("no read case for %s", op)
	return harness.ReadCase{}
}

// call sends the request of the case as the credential.
func (a *accessSuite) call(t *testing.T, cred harness.Credential, c harness.ReadCase) harness.Resp {
	t.Helper()
	path, body := c.Request()
	return harness.API(t, a.s, cred, c.Method, path, body)
}

func newAccessSuite(t *testing.T) *accessSuite {
	t.Helper()
	a := &accessSuite{s: harness.StartServer(t)}
	a.w = harness.SeedWorld(t, a.s)
	a.ids = harness.SeedReadWorld(t, a.s, a.w)
	b := a.w.B.Tenant
	a.other = harness.ReadIDs{
		ProjectID: b.ProjectID, Env: b.EnvironmentID, RecordEnv: b.EnvironmentID, ActionEnv: b.EnvironmentID,
		ConversationRef: "unknown-conversation", TurnRef: "unknown-turn", TraceRef: "AAAAAAAAAAAAAAAAAAAAAA", RunRef: "unknown-run",
	}
	a.owner = a.w.A.As(harness.RoleOwner)
	return a
}

func TestReadAccess(t *testing.T) {
	t.Parallel()
	a := newAccessSuite(t)
	t.Run("read procedures: who may call them (every role reads; owner and admin for the user-id lists)", func(t *testing.T) {
		// Every case of the group only reads; the group ends before the cases that write.
		t.Run("has a case for every read procedure of the contract, and only for them", a.coversContract)
		t.Run("answers 200 to the credentials that may read it and 403 FORBIDDEN to the rest", func(t *testing.T) {
			t.Parallel()
			eachOperation(t, operations(allOperations), a.answersToRoles)
		})
		t.Run("answers 401 to no credential and to an ingest key", func(t *testing.T) {
			t.Parallel()
			eachOperation(t, operations(allOperations), a.answers401)
		})
		t.Run("changes no row of either organization when every read is called by every credential", a.readsChangeNothing)
	})
	t.Run("read procedures: another organization's ids", func(t *testing.T) {
		scoped := operations(func(c harness.ReadCase) bool { return c.Scoped })
		t.Run("answers 404 NOT_FOUND and leaks nothing of B", func(t *testing.T) {
			t.Parallel()
			eachOperation(t, scoped, a.foreignIDs)
		})
		t.Run("answers 404 for an environment or project id that does not exist (owner)", func(t *testing.T) {
			t.Parallel()
			eachOperation(t, scoped, a.unknownIDs)
		})
	})
	t.Run("read procedures: the declared errors of the input", a.inputErrors)
	t.Run("read procedures: a key at its rate limit", a.rateLimit)
	t.Run("read procedures: the window is the time a span was received", a.receiptWindow)
	t.Run("read procedures: a pending end-user erasure hides the whole trace of the user", a.pendingErasure)
}

func (a *accessSuite) coversContract(t *testing.T) {
	t.Parallel()
	procedures := harness.SpecOperations(t)
	var missing, reads []string
	for _, op := range notRead {
		if !slices.ContainsFunc(procedures, func(p harness.SpecOperation) bool { return p.OperationID == op }) {
			missing = append(missing, op)
		}
	}
	harness.Equal(t, "excluded operations that the contract does not have", missing, []string(nil))
	for _, p := range procedures {
		if p.Method == http.MethodGet && !slices.Contains(notRead, p.OperationID) {
			reads = append(reads, p.OperationID)
		}
	}
	reads = append(reads, "searchEndUser")
	slices.Sort(reads)
	harness.Equal(t, "operations of the cases", slices.Sorted(slices.Values(operations(allOperations))), slices.Compact(reads))
	// The MCP flag and the method of each case are the ones of the contract.
	for _, c := range harness.ReadCases(placeholderIDs) {
		declared := harness.Find(t, procedures, "operation "+c.OperationID, func(p harness.SpecOperation) bool { return p.OperationID == c.OperationID })
		harness.Equal(t, c.OperationID+" MCP flag", c.MCP, declared.MCPExpose)
		harness.Equal(t, c.OperationID+" method", c.Method, declared.Method)
	}
}

func (a *accessSuite) answersToRoles(t *testing.T, op string) {
	t.Parallel()
	c := caseOf(t, op, a.ids)
	for _, nc := range harness.APICredentials(a.w.A) {
		r := a.call(t, nc.Credential, c)
		if mayCall(nc.Name, c) {
			if r.Status != http.StatusOK {
				t.Errorf("%s: status %d, want 200: %s", nc.Name, r.Status, r.Body)
			}
			continue
		}
		harness.AssertCode(t, r, http.StatusForbidden, "FORBIDDEN")
	}
}

func (a *accessSuite) answers401(t *testing.T, op string) {
	t.Parallel()
	c := caseOf(t, op, a.ids)
	// a POST carries the Origin the CSRF middleware expects, so the refusal is the authentication's
	if r := a.call(t, harness.Anonymous, c); r.Status != http.StatusUnauthorized {
		t.Errorf("no credential: status %d, want 401: %s", r.Status, r.Body)
	}
	if r := a.call(t, harness.CredentialNamed(t, a.w.A, "ingest-key"), c); r.Status != http.StatusUnauthorized {
		t.Errorf("ingest key: status %d, want 401: %s", r.Status, r.Body)
	}
}

func (a *accessSuite) readsChangeNothing(t *testing.T) {
	t.Parallel()
	before := harness.SnapshotWorld(t, a.w)
	for _, op := range operations(allOperations) {
		c := caseOf(t, op, a.ids)
		for _, nc := range harness.APICredentials(a.w.A) {
			a.call(t, nc.Credential, c)
		}
	}
	before.AssertUnchanged(t, a.w)
}

func (a *accessSuite) foreignIDs(t *testing.T, op string) {
	t.Parallel()
	c := caseOf(t, op, a.other)
	before := harness.SnapshotWorld(t, a.w)
	for _, nc := range harness.APICredentials(a.w.A) {
		r := a.call(t, nc.Credential, c)
		if !mayCall(nc.Name, c) {
			harness.AssertCode(t, r, http.StatusForbidden, "FORBIDDEN")
			continue
		}
		harness.AssertCode(t, r, http.StatusNotFound, "NOT_FOUND")
		for _, secret := range []string{a.other.ProjectID, a.other.Env, a.w.B.Tenant.TenantID} {
			if strings.Contains(string(r.Body), secret) {
				t.Errorf("%s: the answer leaks %s: %s", nc.Name, secret, r.Body)
			}
		}
	}
	before.AssertUnchanged(t, a.w)
}

func (a *accessSuite) unknownIDs(t *testing.T, op string) {
	t.Parallel()
	const missing = "env-does-not-exist"
	unknown := a.ids
	unknown.ProjectID, unknown.Env, unknown.RecordEnv, unknown.ActionEnv = "00000000-0000-4000-8000-000000000000", missing, missing, missing
	harness.AssertCode(t, a.call(t, a.owner, caseOf(t, op, unknown)), http.StatusNotFound, "NOT_FOUND")
}

// withArgs returns the arguments of c with the pairs name, value set.
func withArgs(c harness.ReadCase, pairs ...string) map[string]string {
	args := maps.Clone(c.Args)
	for i := 0; i+1 < len(pairs); i += 2 {
		args[pairs[i]] = pairs[i+1]
	}
	return args
}

// withRange returns the arguments of c over the window r, with the pairs name, value set.
func withRange(c harness.ReadCase, r harness.DayRange, pairs ...string) map[string]string {
	return withArgs(c, append([]string{"from", r.From, "to", r.To}, pairs...)...)
}
