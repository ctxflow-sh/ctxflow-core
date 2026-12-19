//go:build integration

package analytics

import (
	"strconv"
	"testing"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

// figureHead is what every figure of a data view says besides its value.
type figureHead struct {
	Status     string  `json:"status"`
	Reason     *string `json:"reason"`
	UnlockedBy *string `json:"unlockedBy"`
	DocsPath   *string `json:"docsPath"`
}

// figureOf is a figure of a data view: a status, a value that is null when the figure is not available, and why.
type figureOf[T any] struct {
	figureHead
	Value *T `json:"value"`
}

// anyFigure is a figureOf of any value type.
type anyFigure interface {
	head() figureHead
	hasValue() bool
}

func (f figureOf[T]) head() figureHead { return f.figureHead }
func (f figureOf[T]) hasValue() bool   { return f.Value != nil }

// ratioFigure is a figure that counts a part of a whole.
type ratioFigure struct {
	Numerator   int     `json:"numerator"`
	Denominator int     `json:"denominator"`
	Ratio       float64 `json:"ratio"`
}

// assertUnavailable fails unless the figure is unavailable, with no value, and unlockedBy (when not empty) says what
// unlocks it.
func assertUnavailable(t *testing.T, what string, f anyFigure, unlockedBy string) {
	t.Helper()
	if status := f.head().Status; status != "unavailable" {
		t.Errorf("%s: status %q, want unavailable", what, status)
	}
	if f.hasValue() {
		t.Errorf("%s: has a value", what)
	}
	if unlockedBy != "" {
		harness.AssertSubstring(t, what+" unlockedBy", f.head().UnlockedBy, unlockedBy)
	}
}

// dataAccount is an environment and the session that reads it.
type dataAccount struct {
	tenant harness.Tenant
	cred   harness.Credential
}

// dataPath is a route of the data views of the environment.
func (a dataAccount) dataPath(route, query string) string {
	return "/api/v1/environments/" + a.tenant.EnvironmentID + "/data/" + route + "?" + query
}

// readData reads a data view of the account, requires 200 and the contract, and returns the body decoded into a T and
// as a generic JSON value (for what the test compares exactly).
func readData[T any](t *testing.T, s *harness.Server, a dataAccount, route, query string) (T, any) {
	t.Helper()
	r := harness.Get(t, s, a.cred, a.dataPath(route, query))
	return harness.OK[T](t, r), harness.JSONValue(t, r.Body)
}

// ratioText is the JSON text of a ratio figure of n over d.
func ratioText(n, d int) string {
	return `{"numerator":` + strconv.Itoa(n) + `,"denominator":` + strconv.Itoa(d) + `,"ratio":` +
		strconv.FormatFloat(float64(n)/float64(d), 'g', -1, 64) + `}`
}
