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
	TraceRef: "AAAAAAAAAAAAAAAAAAAAAA", RunRef: "r", VerificationID: "v", QueueID: "q",
	ConnectionID: "cn", EvaluatorID: "ev", EvalRunID: "er", AlertRuleID: "ar", ChannelID: "ch",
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
	// notification centre: session only, owned by the notifications block
	"listNotifications", "getNotificationSummary",
	// audit log: session only, owner and admin, owned by the audit block
	"listAuditEvents",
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
	if c.NoViewer && strings.HasSuffix(name, ":viewer") {
		return false
	}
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
	a := &accessSuite{s: harness.StartServer(t, harness.PrivateModels())}
	a.w = harness.SeedWorld(t, a.s)
	a.ids = harness.SeedReadWorld(t, a.s, a.w)
	b := a.w.B.Tenant
	a.other = harness.ReadIDs{
		ProjectID: b.ProjectID, Env: b.EnvironmentID, RecordEnv: b.EnvironmentID, ActionEnv: b.EnvironmentID,
		ConversationRef: "unknown-conversation", TurnRef: "unknown-turn", TraceRef: "AAAAAAAAAAAAAAAAAAAAAA", RunRef: "unknown-run", VerificationID: "unknown-verification", QueueID: "unknown-queue",
		ConnectionID: "unknown-connection", EvaluatorID: "unknown-evaluator", EvalRunID: "unknown-run", PromptID: "unknown-prompt",
		AlertRuleID: "unknown-rule", ChannelID: "unknown-channel",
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
		t.Run("changes no row of either organization (but the verify and model list usage counters) when every read is called by every credential", a.readsChangeNothing)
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
	beforeA := harness.SnapshotTenant(t, a.w.A.Tenant.TenantID)
	beforeB := harness.SnapshotTenant(t, a.w.B.Tenant.TenantID)
	otherCounters := a.otherCounters(t)
	verifiesBefore, listsBefore := a.usedToday(t, verifyLimit), a.usedToday(t, modelListLimit)
	ran, listed := 0, 0
	for _, op := range operations(allOperations) {
		c := caseOf(t, op, a.ids)
		for _, nc := range harness.APICredentials(a.w.A) {
			r := a.call(t, nc.Credential, c)
			if op == verifyOperation && (r.Status == http.StatusOK || r.Status == http.StatusServiceUnavailable) {
				ran++
			}
			if op == modelListOperation && r.Status == http.StatusOK {
				listed++
			}
		}
	}
	// A verification that runs uses one unit of verify.per_day: that counter is the only row that may change, and only
	// when a verify ran (other tests of the suite may verify too, so the count is a lower bound).
	// A read of the models of a connection asks the provider, and uses one unit of model_lists.per_day.
	allowed := []string{}
	if ran+listed > 0 {
		allowed = []string{"limit_counter"}
	}
	if got := a.usedToday(t, verifyLimit); got < verifiesBefore+ran {
		t.Errorf("verify.per_day went from %d to %d after %d verifications", verifiesBefore, got, ran)
	}
	// other cases of the suite list the models too, so each count is a lower bound
	if got := a.usedToday(t, modelListLimit); got < listsBefore+listed {
		t.Errorf("model_lists.per_day went from %d to %d after %d model lists", listsBefore, got, listed)
	}
	harness.Equal(t, "tables of organization A changed by the reads", harness.ChangedTables(beforeA, harness.SnapshotTenant(t, a.w.A.Tenant.TenantID)), allowed)
	harness.Equal(t, "other counters of organization A", a.otherCounters(t), otherCounters)
	harness.AssertUnchanged(t, a.w.B.Tenant.TenantID, beforeB)
}

// verifyOperation is the read that runs a chain verification, and modelListOperation the one that asks a provider for
// its models: each one uses a unit of a daily limit.
const (
	verifyOperation    = "verifyEvidenceChain"
	verifyLimit        = "verify.per_day"
	modelListOperation = "listLlmConnectionModels"
	modelListLimit     = "model_lists.per_day"
)

// usedToday is the count of a daily limit of organization A for today (UTC).
func (a *accessSuite) usedToday(t *testing.T, limit string) int {
	t.Helper()
	return harness.Rows[int](t, `select coalesce(sum(used), 0)::int from limit_counter
		where tenant_id = $1 and name = $2 and period = (now() at time zone 'utc')::date`, a.w.A.Tenant.TenantID, limit)[0]
}

// otherCounters are the limit counters of organization A that no read uses, as name, period and used.
func (a *accessSuite) otherCounters(t *testing.T) []string {
	t.Helper()
	return harness.Rows[string](t, `select name || '/' || period::text || '/' || used::text from limit_counter
		where tenant_id = $1 and name <> all($2) order by 1`, a.w.A.Tenant.TenantID, []string{verifyLimit, modelListLimit})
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
