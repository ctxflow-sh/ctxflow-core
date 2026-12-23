package harness

import (
	"net/http"
	"slices"
	"testing"
	"time"
)

// EvalRun is an evaluator run as the API returns it, with what the cases read.
type EvalRun struct {
	ID      string `json:"id"`
	Status  string `json:"status"`
	Scored  int    `json:"scored"`
	Skipped int    `json:"skipped"`
	Failed  int    `json:"failed"`
	Pending int    `json:"pending"`
}

// EvalItem is a turn of an evaluator run.
type EvalItem struct {
	TraceID string  `json:"traceId"`
	Status  string  `json:"status"`
	Reason  *string `json:"reason"`
}

// Judge is what a run of an environment is launched with: an evaluator of the project and a connection to a fake model.
type Judge struct {
	s      *Server
	cred   Credential
	tenant Tenant
	// EvaluatorID and ConnectionID are those of every run of the judge.
	EvaluatorID, ConnectionID string
}

// NewJudge connects the project of tenant to the model and creates an evaluator with a like field.
func NewJudge(t testing.TB, s *Server, cred Credential, tenant Tenant, model *FakeModel) *Judge {
	t.Helper()
	project := ProjectsPath + "/" + tenant.ProjectID
	// a project inserted by SQL has no built-in evaluator, so the judge brings its own field and evaluator
	type created struct {
		ID string `json:"id"`
	}
	field := OK[created](t, API(t, s, cred, http.MethodPost, project+"/score-configs",
		map[string]any{"name": "answered", "valueType": "like"}))
	evaluator := API(t, s, cred, http.MethodPost, project+"/evaluators",
		map[string]any{"name": "Answered", "fieldId": field.ID, "instructions": "Question: {{question}}\nAnswer: {{answer}}\nDoes the answer answer the question?"})
	if evaluator.Status/100 != 2 {
		t.Fatalf("create evaluator -> %d: %s", evaluator.Status, evaluator.Body)
	}
	evaluator.ValidateContract(t)
	var j Judge
	j.EvaluatorID = Decode[created](t, evaluator).ID
	connection := OK[created](t, API(t, s, cred, http.MethodPost, project+"/llm-connections",
		map[string]any{"name": "fake model", "provider": "openai_compatible", "baseUrl": model.url, "apiKey": "fake-key"}))
	j.s, j.cred, j.tenant, j.ConnectionID = s, cred, tenant, connection.ID
	return &j
}

// Route is the path of the runs of the environment.
func (j *Judge) Route() string {
	return ProjectsPath + "/" + j.tenant.ProjectID + "/environments/" + j.tenant.EnvironmentID + "/evaluator-runs"
}

// Launch waits until the filter matches at least turns turns and starts a run over them.
func (j *Judge) Launch(t testing.TB, filter map[string]any, turns int) EvalRun {
	t.Helper()
	// the turns show once the span rows have caught up, and they catch up on read
	Eventually(t, 60*time.Second, func() (int, bool) {
		got := OK[struct {
			Matching int `json:"matching"`
		}](t, API(t, j.s, j.cred, http.MethodPost, j.Route()+"/estimate",
			map[string]any{"evaluatorId": j.EvaluatorID, "filter": filter}))
		return got.Matching, got.Matching >= turns
	})
	r := API(t, j.s, j.cred, http.MethodPost, j.Route(),
		map[string]any{"evaluatorId": j.EvaluatorID, "connectionId": j.ConnectionID, "model": "fake-model", "filter": filter})
	r.RequireStatus(t, http.StatusCreated)
	r.ValidateContract(t)
	return Decode[EvalRun](t, r)
}

// Run reads a run.
func (j *Judge) Run(t testing.TB, id string) EvalRun {
	t.Helper()
	return OK[EvalRun](t, Get(t, j.s, j.cred, j.Route()+"/"+id))
}

// Items are the turns of a run.
func (j *Judge) Items(t testing.TB, id string) []EvalItem {
	t.Helper()
	return Paged[EvalItem](t, j.s, j.cred, j.Route()+"/"+id+"/items?limit=100")
}

// Wait reads the run until it has ended, in up to timeout.
func (j *Judge) Wait(t testing.TB, id string, timeout time.Duration) EvalRun {
	t.Helper()
	return Eventually(t, timeout, func() (EvalRun, bool) {
		run := j.Run(t, id)
		return run, slices.Contains([]string{"completed", "cancelled", "failed"}, run.Status)
	})
}

// Reconnect makes the judge talk to another server of the same database, after a restart.
func (j *Judge) Reconnect(s *Server) { j.s = s }
