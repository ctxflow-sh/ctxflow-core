//go:build integration

// Package alerts tests the alert rules over the API, with real ingestion and the evaluation run on demand.
package alerts

import (
	"net/http"
	"os"
	"testing"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

func TestMain(m *testing.M) { os.Exit(harness.Run(m)) }

const (
	evaluateKind = "alerts.evaluate"
	noticeKind   = "alert.fired"
	limitEnv     = "CTXFLOW_LIMITS_ALERT_RULES_MAX"

	// The threshold of the latency rules and the two sides of it, in ms.
	threshold = 1000
	slow      = 5000
	fast      = 100
)

// rule is the alert rule of the contract.
type rule struct {
	ID              string            `json:"id"`
	EnvironmentID   string            `json:"environmentId"`
	Name            string            `json:"name"`
	Metric          string            `json:"metric"`
	Stat            string            `json:"stat"`
	Filter          map[string]string `json:"filter"`
	Comparator      string            `json:"comparator"`
	Threshold       float64           `json:"threshold"`
	WindowSeconds   int               `json:"windowSeconds"`
	MinSamples      int               `json:"minSamples"`
	Severity        string            `json:"severity"`
	RepeatEvery     string            `json:"repeatEvery"`
	Enabled         bool              `json:"enabled"`
	Silenced        bool              `json:"silenced"`
	SilencedUntil   *time.Time        `json:"silencedUntil"`
	State           string            `json:"state"`
	LastValue       *float64          `json:"lastValue"`
	LastEvaluatedAt *time.Time        `json:"lastEvaluatedAt"`
	OpenSince       *time.Time        `json:"openSince"`
	CreatedAt       time.Time         `json:"createdAt"`
	UpdatedAt       time.Time         `json:"updatedAt"`
}

// episode is an alert episode of the contract.
type episode struct {
	ID            string     `json:"id"`
	RuleID        string     `json:"ruleId"`
	RuleName      string     `json:"ruleName"`
	RuleDeleted   bool       `json:"ruleDeleted"`
	EnvironmentID string     `json:"environmentId"`
	StartedAt     time.Time  `json:"startedAt"`
	EndedAt       *time.Time `json:"endedAt"`
	EndReason     *string    `json:"endReason"`
	FirstValue    float64    `json:"firstValue"`
	LastValue     float64    `json:"lastValue"`
	WorstValue    float64    `json:"worstValue"`
	Silenced      bool       `json:"silenced"`
}

// notice is what these tests read of a notification.
type notice struct {
	Ref           string  `json:"ref"`
	Kind          string  `json:"kind"`
	Severity      string  `json:"severity"`
	Scope         string  `json:"scope"`
	ProjectID     *string `json:"projectId"`
	EnvironmentID *string `json:"environmentId"`
	Occurrences   int     `json:"occurrences"`
	ResolvedAt    *string `json:"resolvedAt"`
	Read          bool    `json:"read"`
}

// ruleRow is what the database holds of a rule.
type ruleRow struct {
	Name        string     `db:"name"`
	Threshold   float64    `db:"threshold"`
	Window      int        `db:"window_seconds"`
	MinSamples  int        `db:"min_samples"`
	Enabled     bool       `db:"enabled"`
	LastOutcome *string    `db:"last_outcome"`
	LastValue   *float64   `db:"last_value"`
	Evaluated   *time.Time `db:"last_evaluated_at"`
}

// episodeRow is what the database holds of an episode.
type episodeRow struct {
	Open      bool    `db:"open"`
	EndReason *string `db:"end_reason"`
	Silenced  bool    `db:"silenced"`
}

// fixture is one server with the background jobs off, so that only the test evaluates, and one organization.
type fixture struct {
	s      *harness.Server
	tenant harness.Tenant
	owner  harness.Credential
	viewer harness.Credential
	// traces numbers the turns, so that no two share a trace.
	traces int
}

func newServer(t *testing.T, opts ...harness.ServerOption) *harness.Server {
	t.Helper()
	return harness.StartServer(t, append([]harness.ServerOption{harness.WithEnv("CTXFLOW_JOBS", "off")}, opts...)...)
}

func newFixture(t *testing.T, label string) *fixture {
	t.Helper()
	tenant := harness.SeedTenant(t, label)
	as := func(role harness.Role) harness.Credential {
		return harness.Credential{Cookie: harness.SeedMember(t, tenant, harness.MemberOpts{Role: role}).Cookie}
	}
	return &fixture{s: newServer(t), tenant: tenant, owner: as(harness.RoleOwner), viewer: as(harness.RoleViewer)}
}

func projectPath(projectID string) string  { return "/api/v1/projects/" + projectID }
func rulesPath(projectID string) string    { return projectPath(projectID) + "/alert-rules" }
func previewPath(projectID string) string  { return rulesPath(projectID) + "/preview" }
func metricsPath(projectID string) string  { return projectPath(projectID) + "/alert-metrics" }
func episodesPath(projectID string) string { return projectPath(projectID) + "/alert-episodes" }
func rulePath(projectID, id string) string { return rulesPath(projectID) + "/" + id }

// latencyRule is the body of a rule "p95 of the turn latency over 5 minutes is above threshold".
func latencyRule(environmentID, name string) map[string]any {
	return map[string]any{
		"environmentId": environmentID, "name": name, "metric": "turns.latency", "stat": "p95", "comparator": ">",
		"threshold": threshold, "windowSeconds": 300, "minSamples": 3, "severity": "critical",
	}
}

func createRule(t *testing.T, s *harness.Server, cred harness.Credential, projectID string, body map[string]any) rule {
	t.Helper()
	return harness.OK[rule](t, harness.API(t, s, cred, http.MethodPost, rulesPath(projectID), body))
}

func (f *fixture) create(t *testing.T, body map[string]any) rule {
	t.Helper()
	return createRule(t, f.s, f.owner, f.tenant.ProjectID, body)
}

func (f *fixture) get(t *testing.T, id string) rule {
	t.Helper()
	return harness.OK[rule](t, harness.Get(t, f.s, f.owner, rulePath(f.tenant.ProjectID, id)))
}

func (f *fixture) patch(t *testing.T, id string, body map[string]any) rule {
	t.Helper()
	return harness.OK[rule](t, harness.API(t, f.s, f.owner, http.MethodPatch, rulePath(f.tenant.ProjectID, id), body))
}

func (f *fixture) episodes(t *testing.T, query string) []episode {
	t.Helper()
	page := harness.OK[harness.Page[episode]](t, harness.Get(t, f.s, f.owner, episodesPath(f.tenant.ProjectID)+query))
	return page.Items
}

// notices are the alert notifications cred sees.
func notices(t *testing.T, s *harness.Server, cred harness.Credential) []notice {
	t.Helper()
	page := harness.OK[harness.Page[notice]](t, harness.Get(t, s, cred, "/api/v1/notifications?limit=100"))
	return harness.Select(page.Items, func(n notice) bool { return n.Kind == noticeKind })
}

// notice is the single alert notification a viewer of the organization sees.
func (f *fixture) notice(t *testing.T) notice {
	t.Helper()
	return harness.Only(t, notices(t, f.s, f.viewer), "alert notifications")
}

// turns ingests n turns that last ms each and dates their reception 90 seconds ago: the window of a rule ends at the
// start of the current minute, and there is no clock route, so the receipt is moved by SQL.
func (f *fixture) turns(t *testing.T, n, ms int) {
	t.Helper()
	at := time.Now().Add(-2 * time.Minute).UTC().Format(time.RFC3339)
	spans := make([]harness.OTLPSpan, n)
	for i := range spans {
		f.traces++
		spans[i] = harness.AgentSpan("bot", harness.SpanOptions{Trace: f.traces, Span: f.traces, At: at, To: ms})
	}
	harness.IngestSpans(t, f.s, f.tenant, spans...)
	harness.Exec(t, `update span set received_at = now() - interval '90 seconds'
		where environment_id = $1 and received_at > now() - interval '60 seconds'`, f.tenant.EnvironmentID)
}

// leaveWindow moves every span received so far out of a 5 minute window (by SQL: there is no clock route).
func (f *fixture) leaveWindow(t *testing.T) {
	t.Helper()
	harness.Exec(t, `update span set received_at = now() - interval '20 minutes' where environment_id = $1`,
		f.tenant.EnvironmentID)
}

// makeDue makes the rules due again without waiting for their cadence (by SQL: there is no clock route).
func makeDue(t *testing.T, ids ...string) {
	t.Helper()
	harness.Exec(t, `update alert_rule set next_eval_at = now() where id = any($1)`, ids)
}

func run(t *testing.T, s *harness.Server) {
	t.Helper()
	got := harness.RunInstanceKind(t, s, evaluateKind)
	harness.Equal(t, "kind, status, error", [3]string{got.Kind, got.Status, got.Error}, [3]string{evaluateKind, "succeeded", ""})
}

// evaluate makes the rule due, runs the evaluation and returns the rule as it reads after it.
func (f *fixture) evaluate(t *testing.T, id string) rule {
	t.Helper()
	makeDue(t, id)
	run(t, f.s)
	return f.get(t, id)
}

func rowOf(t *testing.T, id string) ruleRow {
	t.Helper()
	return harness.One[ruleRow](t, `select name, threshold, window_seconds, min_samples, enabled, last_outcome, last_value,
		last_evaluated_at from alert_rule where id = $1`, id)
}

// episodeRows are the episodes of a rule, the oldest first.
func episodeRows(t *testing.T, ruleID string) []episodeRow {
	t.Helper()
	return harness.Rows[episodeRow](t, `select ended_at is null as open, end_reason, silenced from alert_episode
		where rule_id = $1 order by started_at, ended_at nulls last`, ruleID)
}
