//go:build integration

package analyticsaccess

import (
	"maps"
	"net/http"
	"slices"
	"testing"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

// listsWithOptionalRange are the reads with an optional time range: the trace explorer.
var listsWithOptionalRange = []string{"listSpans", "listTraces"}

// pagedReads are the reads paged with a cursor.
var pagedReads = []string{
	"listConversations", "listConversationTurns", "listActionCalls", "getRecordsRead", "listRecordVersions", "getSourceFreshness",
	// with no index data this read answers 200 unavailable without checking the cursor (question for the owner)
	"getNeverRetrieved", "listOmissions", "listTraces", "listSpans", "listPipelineRuns", "listCatalogDocuments", "listCatalogChunks",
	"getSelectionSteps",
}

// longWindowReads are the reads that refuse a window of more than 30 days.
var longWindowReads = []string{
	"listAppCallGroups", "listAppCalls", "listToolStats", "listToolTargets", "listRecordVersions",
	"getSelectionSteps",
}

// expectError calls the case as the owner with other arguments and checks the error and that nothing changed. It
// returns the data of the error.
func (a *accessSuite) expectError(t *testing.T, c harness.ReadCase, args map[string]string, status int, code string) map[string]any {
	t.Helper()
	before := harness.SnapshotTenant(t, a.w.A.Tenant.TenantID)
	c.Args = args
	e := harness.AssertCode(t, a.call(t, a.owner, c), status, code)
	harness.AssertUnchanged(t, a.w.A.Tenant.TenantID, before)
	return e.Data
}

func (a *accessSuite) inputErrors(t *testing.T) {
	t.Run("answers 200 over the default window without `to` or without `from`, and 400 VALIDATION with `from` after `to` or a malformed `from`", func(t *testing.T) {
		ranged := operations(func(c harness.ReadCase) bool {
			_, hasFrom := c.Args["from"]
			return hasFrom && !slices.Contains(listsWithOptionalRange, c.OperationID)
		})
		eachOperation(t, ranged, a.rangeErrors)
	})
	for _, rule := range []struct {
		name string
		args []string
	}{
		{"limit 0", []string{"limit", "0"}},
		{"limit 101", []string{"limit", "101"}},
		{"a malformed cursor", []string{"cursor", "not-a-cursor"}},
	} {
		t.Run("answers 400 VALIDATION for "+rule.name, func(t *testing.T) {
			eachOperation(t, operations(func(c harness.ReadCase) bool { return slices.Contains(pagedReads, c.OperationID) }),
				func(t *testing.T, op string) {
					c := caseOf(t, op, a.ids)
					a.expectError(t, c, withArgs(c, rule.args...), http.StatusBadRequest, "VALIDATION")
				})
		})
	}
	t.Run("answers 400 VALIDATION for a window longer than 30 days", func(t *testing.T) {
		eachOperation(t, longWindowReads, func(t *testing.T, op string) {
			c := caseOf(t, op, a.ids)
			a.expectError(t, c, withArgs(c, "from", harness.Day(-106)+"T00:00:00Z", "to", harness.Day(-74)+"T00:00:00Z"), http.StatusBadRequest, "VALIDATION")
		})
	})
	t.Run("listTraces answers 200 with a sortScope for a sort no index serves over a long window", a.traceSortScope)
	t.Run("listSpans answers 400 SORT_WINDOW_TOO_LONG for a sort no index serves over more than one day, and 200 over one day", a.spanSortWindow)
	for _, c := range []struct{ op, field string }{
		{"listToolTargets", "toolName"},
		{"getRecordDetail", "id"},
		{"getRecordDetail", "source"},
		{"getProvenance", "start"},
		{"listCatalogChunks", "source"},
	} {
		t.Run(c.op+" answers 400 VALIDATION without the required "+c.field, func(t *testing.T) {
			read := caseOf(t, c.op, a.ids)
			args := maps.Clone(read.Args)
			delete(args, c.field)
			a.expectError(t, read, args, http.StatusBadRequest, "VALIDATION")
		})
	}
	t.Run("answers 404 for a conversation, a turn, a trace, a run and a record that the environment does not hold", a.unknownRefs)
	t.Run("answers 404 for an agent the environment never saw", func(t *testing.T) {
		c := caseOf(t, "getEnvironmentMetrics", a.ids)
		a.expectError(t, c, withArgs(c, "agent", "no-such-agent"), http.StatusNotFound, "NOT_FOUND")
	})
}

func (a *accessSuite) rangeErrors(t *testing.T, op string) {
	c := caseOf(t, op, a.ids)
	from, to := c.Args["from"], c.Args["to"]
	without := func(name string) map[string]string {
		args := maps.Clone(c.Args)
		delete(args, name)
		return args
	}
	// A missing bound is defaulted (to is now, from is to minus 24 hours), not refused.
	// The 30-day cap stays: the fixture `from` is long before now, so a read with the cap refuses a missing `to`.
	if slices.Contains(longWindowReads, op) {
		a.expectError(t, c, without("to"), http.StatusBadRequest, "VALIDATION")
	} else {
		onlyFrom := c
		onlyFrom.Args = without("to")
		a.call(t, a.owner, onlyFrom).RequireStatus(t, http.StatusOK)
	}
	onlyTo := c
	onlyTo.Args = without("from")
	a.call(t, a.owner, onlyTo).RequireStatus(t, http.StatusOK)
	for _, args := range []map[string]string{withArgs(c, "from", to, "to", from), withArgs(c, "from", "yesterday")} {
		a.expectError(t, c, args, http.StatusBadRequest, "VALIDATION")
	}
}

func (a *accessSuite) traceSortScope(t *testing.T) {
	c := caseOf(t, "listTraces", a.ids)
	c.Args = withRange(c, harness.RangeAll, "sort", "duration_desc")
	body := harness.Decode[struct {
		SortScope *struct {
			Limited   bool `json:"limited"`
			Among     int  `json:"among"`
			Truncated bool `json:"truncated"`
		} `json:"sortScope"`
	}](t, a.call(t, a.owner, c).RequireStatus(t, http.StatusOK))
	scope := harness.Deref(t, body.SortScope, "sortScope")
	harness.Equal(t, "sortScope [limited, among, truncated]", [3]any{scope.Limited, scope.Among, scope.Truncated}, [3]any{false, 10000, false})
}

func (a *accessSuite) spanSortWindow(t *testing.T) {
	c := caseOf(t, "listSpans", a.ids)
	data := a.expectError(t, c, withRange(c, harness.RangeAll, "sort", "duration_desc"), http.StatusBadRequest, "SORT_WINDOW_TOO_LONG")
	harness.Equal(t, "error data", data, map[string]any{"code": "sort_window_too_long"})
	for _, ok := range []map[string]string{
		withRange(c, harness.RangeD1, "sort", "duration_desc"), withRange(c, harness.RangeAll, "sort", "oldest"),
	} {
		c.Args = ok
		a.call(t, a.owner, c).RequireStatus(t, http.StatusOK)
	}
}

func (a *accessSuite) unknownRefs(t *testing.T) {
	for _, patch := range []struct{ op, name, value string }{
		{"listConversationTurns", "conversationRef", "unknown-conversation"},
		{"getTurn", "turnRef", "unknown-turn"},
		{"getTurnText", "turnRef", "unknown-turn"},
		{"getTurnNeighbours", "turnRef", "unknown-turn"},
		{"getTrace", "traceRef", "AAAAAAAAAAAAAAAAAAAAAA"},
		{"getPipelineRun", "runRef", "unknown-run"},
		{"getPipelineRunGraph", "runRef", "unknown-run"},
		{"getRecordDetail", "id", "no-such-record"},
	} {
		c := caseOf(t, patch.op, a.ids)
		a.expectError(t, c, withArgs(c, patch.name, patch.value), http.StatusNotFound, "NOT_FOUND")
	}
}
