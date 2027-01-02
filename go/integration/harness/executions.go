package harness

import (
	"net/http"
	"net/url"
	"testing"
)

// Execution is the final state of one run of a background kind, as the test-build route answers it.
type Execution struct {
	ID    string `json:"id"`
	Kind  string `json:"kind"`
	Scope struct {
		TenantID      string `json:"tenantId"`
		ProjectID     string `json:"projectId"`
		EnvironmentID string `json:"environmentId"`
	} `json:"scope"`
	Status     string  `json:"status"`
	Error      string  `json:"error"`
	FinishedAt *string `json:"finishedAt"`
}

// RunInstanceKind runs an execution of kind for the instance, with no input, to its end, through the test-build route
// POST /api/_test/runs/<kind>.
func RunInstanceKind(t testing.TB, s *Server, kind string) Execution {
	t.Helper()
	r := Raw(t, s, http.MethodPost, "/api/_test/runs/"+url.PathEscape(kind),
		map[string]string{"Origin": s.BaseURL, "Content-Type": "application/json"}, []byte(`{}`)).
		RequireStatus(t, http.StatusOK)
	return Decode[struct {
		Execution Execution `json:"execution"`
	}](t, r).Execution
}

// RunKindOK is RunInstanceKind for a run that must succeed.
func RunKindOK(t testing.TB, s *Server, kind string) {
	t.Helper()
	got := RunInstanceKind(t, s, kind)
	Equal(t, "kind, status, error", [3]string{got.Kind, got.Status, got.Error}, [3]string{kind, "succeeded", ""})
}
