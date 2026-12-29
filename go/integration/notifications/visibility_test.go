//go:build integration

package notifications

import (
	"net/http"
	"testing"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

// timeless drops the times of a condition, which may be the time of the read, so that two reads of it compare. Both
// must be RFC 3339 all the same.
func timeless(t *testing.T, n notification) notification {
	t.Helper()
	harness.ParseTime(t, n.CreatedAt)
	harness.ParseTime(t, n.LastAt)
	n.CreatedAt, n.LastAt = "", ""
	return n
}

// condition is the single notification of a box of p, a condition, without its times.
func (f *suite) condition(t *testing.T, p person, box string) notification {
	t.Helper()
	return timeless(t, f.only(t, p, box))
}

// assertEmpty checks that p has no notification in either box and a zero summary.
func (f *suite) assertEmpty(t *testing.T, p person) {
	t.Helper()
	harness.Equal(t, "inbox", len(f.list(t, p, "?box=inbox")), 0)
	harness.Equal(t, "archived box", len(f.list(t, p, "?box=archived")), 0)
	harness.Equal(t, "summary", f.summary(t, p), summary{})
}

// assertUnseen checks that p cannot reach the notification ref: neither box lists it, and PATCH and DELETE answer 404
// and write nothing about p.
func (f *suite) assertUnseen(t *testing.T, p person, ref string) {
	t.Helper()
	for _, box := range []string{"inbox", "archived"} {
		for _, n := range f.list(t, p, "?box="+box) {
			if n.Ref == ref {
				t.Errorf("%s lists the notification %s", box, n.Kind)
			}
		}
	}
	state := stateOf(t, p)
	for _, c := range []struct {
		method string
		body   any
	}{{http.MethodPatch, map[string]any{"read": true}}, {http.MethodDelete, nil}} {
		r := harness.API(t, f.s, p.cred, c.method, itemRoute(ref), c.body)
		harness.AssertCode(t, r, http.StatusNotFound, "NOT_FOUND")
	}
	harness.Equal(t, "rows after the refusals", stateOf(t, p), state)
}

// remove deletes the notification ref as actor and checks the answer and the side effects (see persists).
func (f *suite) remove(t *testing.T, actor, bystander person, ref string) {
	t.Helper()
	f.persists(t, actor, bystander, func() {
		r := harness.API(t, f.s, actor.cred, http.MethodDelete, itemRoute(ref), nil).RequireStatus(t, http.StatusNoContent)
		harness.Equal(t, "body", string(r.Body), "")
	})
}

// patchTimeless is changes for a condition: it patches the notification of want and compares without the times.
func (f *suite) patchTimeless(t *testing.T, actor, bystander person, body map[string]any, want notification) {
	t.Helper()
	f.persists(t, actor, bystander, func() {
		harness.Equal(t, "answer", timeless(t, f.patch(t, actor, want.Ref, body)), want)
	})
}

// assertCondition checks the fields of a condition that names no organization, project or environment.
func assertCondition(t *testing.T, got notification, kind, severity, scope string, blocking bool) {
	t.Helper()
	harness.Equal(t, "kind, type, severity, blocking, scope",
		[5]any{got.Kind, got.Type, got.Severity, got.Blocking, got.Scope}, [5]any{kind, "condition", severity, blocking, scope})
	harness.Equal(t, "organizationId, projectId, environmentId",
		[3]*string{got.OrganizationID, got.ProjectID, got.EnvironmentID}, [3]*string{})
	harness.Equal(t, "occurrences", got.Occurrences, 1)
	harness.Equal(t, "expiresAt of a condition", got.ExpiresAt, nil)
	harness.Equal(t, "read, archived", [2]bool{got.Read, got.Archived}, [2]bool{})
	if got.Ref == "" || len(got.Ref) > 512 {
		t.Errorf("ref %q is not 1 to 512 characters", got.Ref)
	}
}
