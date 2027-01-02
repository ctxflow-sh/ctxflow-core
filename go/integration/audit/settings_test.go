//go:build integration

package audit

import (
	"net/http"
	"testing"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

const (
	// publicHook is a public address that needs no name resolution; nothing is sent to it.
	publicHook = "https://1.1.1.1/hooks/"
	judgeText  = "Question: {{question}}\nAnswer: {{answer}}\nDoes the answer answer the question?"
)

// inProject is the want of an action on an object of the project of organization A.
func (f *projectSuite) inProject(action, id string, diffs ...diff) want {
	return want{action: action, actor: f.owner, project: f.w.A.Tenant.ProjectID, targets: []string{id}, diffs: diffs}
}

func (f *projectSuite) projectPath() string {
	return harness.ProjectsPath + "/" + f.w.A.Tenant.ProjectID
}

func TestProjectSettingActions(t *testing.T) {
	f := newProjectSuite(t)
	t.Run("AC-1: alert_rule.created, updated, deleted", f.alertRules)
	t.Run("AC-1: alert_channel.created, updated, secret_rotated, deleted", f.alertChannels)
	t.Run("AC-1: llm_connection.created, updated, deleted", f.llmConnections)
	t.Run("AC-1: model_price.created, replaced, deleted", f.modelPrices)
	t.Run("AC-1: score_field and evaluator actions", f.scoreFieldsAndEvaluators)
	t.Run("AC-1: prompt.published", f.prompts)
	t.Run("AC-1: erasure.requested and erasure.cancelled", f.erasure)
}

func (f *projectSuite) alertRules(t *testing.T) {
	env := f.w.A.Tenant.EnvironmentID
	base := f.projectPath() + "/alert-rules"
	w := func(action, id string, diffs ...diff) want {
		out := f.inProject(action, id, diffs...)
		out.env = env
		return out
	}
	r, e := f.record(t, http.MethodPost, base, map[string]any{
		"environmentId": env, "name": "slow", "metric": "turns.latency", "stat": "p95", "comparator": ">",
		"threshold": 1000, "windowSeconds": 300, "severity": "warning",
	})
	id := harness.IDOf(t, r)
	check(t, f.tenant, e, w("alert_rule.created", id))
	threshold := func() float64 {
		return harness.OK[struct{ Threshold float64 }](t, harness.Get(t, f.s, f.cred, base+"/"+id)).Threshold
	}
	harness.Equal(t, "created read back", threshold(), 1000.0)

	_, e = f.record(t, http.MethodPatch, base+"/"+id, map[string]any{"threshold": 2000})
	check(t, f.tenant, e, w("alert_rule.updated", id, diff{1000.0, 2000.0}))
	harness.Equal(t, "updated read back", threshold(), 2000.0)

	_, e = f.record(t, http.MethodDelete, base+"/"+id, nil)
	check(t, f.tenant, e, w("alert_rule.deleted", id))
	assertAbsent(t, f.call, base, id)
}

func (f *projectSuite) alertChannels(t *testing.T) {
	base := f.projectPath() + "/alert-channels"
	r, e := f.record(t, http.MethodPost, base, map[string]any{"name": "ops", "type": "webhook", "url": publicHook + "one"})
	id := harness.IDOf(t, r)
	check(t, f.tenant, e, f.inProject("alert_channel.created", id))
	harness.Equal(t, "created read back", namedIn(t, f.call, base, id), "ops")

	_, e = f.record(t, http.MethodPatch, base+"/"+id, map[string]any{"name": "ops two"})
	check(t, f.tenant, e, f.inProject("alert_channel.updated", id, diff{"ops", "ops two"}))
	harness.Equal(t, "updated read back", namedIn(t, f.call, base, id), "ops two")

	_, e = f.record(t, http.MethodPost, base+"/"+id+"/rotate-secret", nil)
	check(t, f.tenant, e, f.inProject("alert_channel.secret_rotated", id))

	_, e = f.record(t, http.MethodDelete, base+"/"+id, nil)
	check(t, f.tenant, e, f.inProject("alert_channel.deleted", id))
	assertAbsent(t, f.call, base, id)
}

func (f *projectSuite) llmConnections(t *testing.T) {
	base := f.projectPath() + "/llm-connections"
	r, e := f.record(t, http.MethodPost, base, map[string]any{"name": "judge", "provider": "openai", "apiKey": providerKey("audit-first")})
	id := harness.IDOf(t, r)
	check(t, f.tenant, e, f.inProject("llm_connection.created", id))
	harness.Equal(t, "created read back", namedIn(t, f.call, base, id), "judge")

	_, e = f.record(t, http.MethodPatch, base+"/"+id, map[string]any{"name": "judge two"})
	check(t, f.tenant, e, f.inProject("llm_connection.updated", id, diff{"judge", "judge two"}))
	harness.Equal(t, "updated read back", namedIn(t, f.call, base, id), "judge two")

	_, e = f.record(t, http.MethodDelete, base+"/"+id, nil)
	check(t, f.tenant, e, f.inProject("llm_connection.deleted", id))
	assertAbsent(t, f.call, base, id)
}

func (f *projectSuite) modelPrices(t *testing.T) {
	base := f.projectPath() + "/model-prices"
	body := map[string]any{"model": "audit-model", "inputUsd": "1", "outputUsd": "2"}
	r, e := f.record(t, http.MethodPost, base, body)
	id := harness.IDOf(t, r)
	check(t, f.tenant, e, f.inProject("model_price.created", id))
	listed(t, f.call, base, id, func(n named) string { return n.ID })

	body["inputUsd"] = "3"
	r, e = f.record(t, http.MethodPut, base+"/"+id, body)
	replaced := harness.IDOf(t, r)
	w := f.inProject("model_price.replaced", id)
	w.targets = []string{id, replaced}
	check(t, f.tenant, e, w)
	listed(t, f.call, base, replaced, func(n named) string { return n.ID })

	_, e = f.record(t, http.MethodDelete, base+"/"+replaced, nil)
	check(t, f.tenant, e, f.inProject("model_price.deleted", replaced))
	assertAbsent(t, f.call, base, replaced)
}

// field is what a read back compares of a score field.
type field struct {
	ID          string  `json:"id"`
	Description string  `json:"description"`
	ArchivedAt  *string `json:"archivedAt"`
}

func (f *projectSuite) scoreFieldsAndEvaluators(t *testing.T) {
	fields := f.projectPath() + "/score-configs"
	r, e := f.record(t, http.MethodPost, fields, map[string]any{"name": "audited", "valueType": "like"})
	fieldID := harness.IDOf(t, r)
	check(t, f.tenant, e, f.inProject("score_field.created", fieldID))
	listed(t, f.call, fields, fieldID, func(s field) string { return s.ID })

	r, e = f.record(t, http.MethodPatch, fields+"/"+fieldID, map[string]any{"description": "described"})
	check(t, f.tenant, e, f.inProject("score_field.updated", fieldID))
	harness.Equal(t, "updated", harness.Decode[field](t, r).Description, "described")

	f.evaluators(t, fieldID)

	r, e = f.record(t, http.MethodPost, fields+"/"+fieldID+"/archive", nil)
	check(t, f.tenant, e, f.inProject("score_field.archived", fieldID))
	if harness.Decode[field](t, r).ArchivedAt == nil {
		t.Error("the archived field has no archivedAt")
	}
	r, e = f.record(t, http.MethodPost, fields+"/"+fieldID+"/restore", nil)
	check(t, f.tenant, e, f.inProject("score_field.restored", fieldID))
	harness.Equal(t, "archivedAt after the restore", harness.Decode[field](t, r).ArchivedAt, (*string)(nil))
}

// evaluator is what a read back compares of an evaluator.
type evaluator struct {
	ID           string  `json:"id"`
	Instructions string  `json:"instructions"`
	DefaultModel *string `json:"defaultModel"`
}

func (f *projectSuite) evaluators(t *testing.T, fieldID string) {
	base := f.projectPath() + "/evaluators"
	r, e := f.record(t, http.MethodPost, base, map[string]any{"name": "Answered", "fieldId": fieldID, "instructions": judgeText})
	id := harness.IDOf(t, r)
	check(t, f.tenant, e, f.inProject("evaluator.created", id))
	read := func() evaluator { return listed(t, f.call, base, id, func(v evaluator) string { return v.ID }) }
	harness.Equal(t, "created read back", read().Instructions, judgeText)

	_, e = f.record(t, http.MethodPatch, base+"/"+id, map[string]any{"instructions": judgeText + " Be strict."})
	check(t, f.tenant, e, f.inProject("evaluator.updated", id))
	harness.Equal(t, "updated read back", read().Instructions, judgeText+" Be strict.")

	// the connection writes its own audit row
	r, _ = f.record(t, http.MethodPost, f.projectPath()+"/llm-connections",
		map[string]any{"name": "evaluator model", "provider": "openai", "apiKey": providerKey("audit-evaluator")})
	_, e = f.record(t, http.MethodPut, base+"/"+id+"/default-model",
		map[string]any{"connectionId": harness.IDOf(t, r), "model": "test-model"})
	check(t, f.tenant, e, f.inProject("evaluator.default_model_set", id))
	harness.Equal(t, "default model read back", harness.Deref(t, read().DefaultModel, "defaultModel"), "test-model")
}

func (f *projectSuite) prompts(t *testing.T) {
	a := f.w.A.Tenant
	// creating a prompt is not in the list of recorded actions: only the publication is asserted
	id := harness.OK[named](t, harness.API(t, f.s, f.cred, http.MethodPost, f.projectPath()+"/prompts",
		map[string]any{"name": "greeting", "text": "Hello {{name}}"})).ID
	rollouts := f.projectPath() + "/environments/" + a.EnvironmentID + "/prompts/" + id + "/rollouts"
	r, e := f.record(t, http.MethodPost, rollouts, map[string]any{"variants": []any{map[string]any{"version": 1, "weight": 100}}})
	rollout := harness.IDOf(t, r)
	w := f.inProject("prompt.published", id)
	w.env, w.targets = a.EnvironmentID, []string{id, rollout}
	check(t, f.tenant, e, w)
	page := harness.OK[harness.Page[named]](t, harness.Get(t, f.s, f.cred, rollouts))
	harness.AssertHas(t, "rollouts", harness.Pluck(page.Items, func(n named) string { return n.ID }), rollout)
}

func (f *projectSuite) erasure(t *testing.T) {
	a := f.w.A.Tenant
	const user = "audit-end-user"
	harness.IngestSpans(t, f.s, a, harness.AgentSpan("bot", harness.SpanOptions{
		Trace: 1, Span: 1, Attributes: []harness.KeyValue{harness.Attribute("user.id", user)},
	}))
	base := f.projectPath() + "/end-users"
	pending := func() []string {
		list := harness.OK[struct {
			Erasures []struct{ UserID string } `json:"erasures"`
		}](t, harness.Get(t, f.s, f.cred, base+"/erasures"))
		return harness.Pluck(list.Erasures, func(p struct{ UserID string }) string { return p.UserID })
	}
	// the specification does not say what identifies an erasure target, so any non-empty id is accepted
	w := want{actor: f.owner, project: a.ProjectID}
	for _, c := range []struct {
		action, path string
		pending      []string
	}{
		{"erasure.requested", "/erase", []string{user}},
		{"erasure.cancelled", "/erase/cancel", []string{}},
	} {
		_, e := f.record(t, http.MethodPost, base+c.path, map[string]any{"userId": user})
		w.action = c.action
		check(t, f.tenant, e, w)
		harness.Equal(t, "pending erasures after "+c.action, pending(), c.pending)
	}
}
