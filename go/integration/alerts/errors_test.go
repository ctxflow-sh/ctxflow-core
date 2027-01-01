//go:build integration

package alerts

import (
	"maps"
	"net/http"
	"strings"
	"testing"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

type errorSuite struct {
	s *harness.Server
	w *harness.World
	// id is a rule of organization A.
	id string
}

// call is one request of an error table.
type call struct {
	Name, Method, Path string
	Body               any
}

func TestErrors(t *testing.T) {
	s := newServer(t)
	e := &errorSuite{s: s, w: harness.SeedWorld(t, s)}
	a := e.w.A.Tenant
	e.id = createRule(t, s, e.w.A.As(harness.RoleOwner), a.ProjectID, latencyRule(a.EnvironmentID, "Slow turns")).ID
	t.Run("roles", e.roles)
	t.Run("a member silences and unsilences", e.memberSilences)
	t.Run("API keys", e.keys)
	t.Run("another organization -> 404", e.otherOrganization)
	t.Run("invalid input -> 400", e.invalid)
	t.Run("a duplicate name -> 409", e.duplicate)
}

// reads are the operations that need the read permission.
func (e *errorSuite) reads() []call {
	p := e.w.A.Tenant.ProjectID
	draft := latencyRule(e.w.A.Tenant.EnvironmentID, "draft")
	delete(draft, "name")
	delete(draft, "severity")
	return []call{
		{"metrics", http.MethodGet, metricsPath(p), nil},
		{"list", http.MethodGet, rulesPath(p), nil},
		{"get", http.MethodGet, rulePath(p, e.id), nil},
		{"preview", http.MethodPost, previewPath(p), draft},
		{"episodes", http.MethodGet, episodesPath(p), nil},
	}
}

// writes are the operations that configure rules.
func (e *errorSuite) writes() []call {
	p := e.w.A.Tenant.ProjectID
	return []call{
		{"create", http.MethodPost, rulesPath(p), latencyRule(e.w.A.Tenant.EnvironmentID, "another")},
		{"edit", http.MethodPatch, rulePath(p, e.id), map[string]any{"threshold": 5}},
		{"disable", http.MethodPatch, rulePath(p, e.id), map[string]any{"enabled": false}},
		{"silence and edit", http.MethodPatch, rulePath(p, e.id), map[string]any{"silence": "1h", "name": "mine"}},
		{"delete", http.MethodDelete, rulePath(p, e.id), nil},
	}
}

func (e *errorSuite) refused(t *testing.T, cred harness.Credential, calls []call, status int, code string) {
	t.Helper()
	harness.AssertRefused(t, e.s, e.w, cred, status, code, calls)
}

func (e *errorSuite) allowed(t *testing.T, cred harness.Credential) {
	t.Helper()
	for _, c := range e.reads() {
		t.Run(c.Name, func(t *testing.T) {
			harness.API(t, e.s, cred, c.Method, c.Path, c.Body).RequireStatus(t, http.StatusOK)
		})
	}
}

// roles: API section, "viewer reads; member reads and silences/unsilences; admin and owner do everything".
func (e *errorSuite) roles(t *testing.T) {
	silence := call{"silence", http.MethodPatch, rulePath(e.w.A.Tenant.ProjectID, e.id), map[string]any{"silence": "1h"}}
	t.Run("viewer reads", func(t *testing.T) { e.allowed(t, e.w.A.As(harness.RoleViewer)) })
	t.Run("viewer writes nothing", func(t *testing.T) {
		e.refused(t, e.w.A.As(harness.RoleViewer), append(e.writes(), silence), http.StatusForbidden, "FORBIDDEN")
	})
	t.Run("member reads", func(t *testing.T) { e.allowed(t, e.w.A.As(harness.RoleMember)) })
	t.Run("member does not configure", func(t *testing.T) {
		e.refused(t, e.w.A.As(harness.RoleMember), e.writes(), http.StatusForbidden, "FORBIDDEN")
	})
	t.Run("admin configures", func(t *testing.T) {
		admin, p := e.w.A.As(harness.RoleAdmin), e.w.A.Tenant.ProjectID
		made := createRule(t, e.s, admin, p, latencyRule(e.w.A.Tenant.EnvironmentID, "of the admin"))
		harness.API(t, e.s, admin, http.MethodPatch, rulePath(p, made.ID), map[string]any{"threshold": 5}).
			RequireStatus(t, http.StatusOK)
		harness.API(t, e.s, admin, http.MethodDelete, rulePath(p, made.ID), nil).RequireStatus(t, http.StatusNoContent)
	})
}

func (e *errorSuite) memberSilences(t *testing.T) {
	member, path := e.w.A.As(harness.RoleMember), rulePath(e.w.A.Tenant.ProjectID, e.id)
	for _, c := range []struct {
		silence string
		want    bool
	}{{"8h", true}, {"off", false}} {
		got := harness.OK[rule](t, harness.API(t, e.s, member, http.MethodPatch, path, map[string]any{"silence": c.silence}))
		harness.Equal(t, "silenced after "+c.silence, got.Silenced, c.want)
		stored := harness.One[bool](t, `select silenced_until is not null from alert_rule where id = $1`, e.id)
		harness.Equal(t, "silenced_until set after "+c.silence, stored, c.want)
		harness.Equal(t, "read back", harness.OK[rule](t, harness.Get(t, e.s, member, path)), got)
	}
}

// keys: API section, "API keys: same treatment as llmConnection". The model connections are the oracle: a call on a
// missing id answers 404 to a credential that may do it and 403 to one that may not.
func (e *errorSuite) keys(t *testing.T) {
	project := projectPath(e.w.A.Tenant.ProjectID)
	for _, c := range harness.APICredentials(e.w.A) {
		if c.Credential.Bearer == "" {
			continue
		}
		t.Run(c.Name, func(t *testing.T) {
			status := func(method, path string) int {
				return harness.API(t, e.s, c.Credential, method, project+path, nil).Status
			}
			harness.Equal(t, "read", status(http.MethodGet, "/alert-rules"), status(http.MethodGet, "/llm-connections"))
			harness.Equal(t, "configure", status(http.MethodDelete, "/alert-rules/missing"),
				status(http.MethodDelete, "/llm-connections/missing"))
		})
	}
	t.Run("an admin service key writes a rule", e.keyWrites)
	t.Run("ingest key", func(t *testing.T) {
		e.refused(t, harness.Bearer(e.w.A.IngestKey), append(e.reads(), e.writes()...), http.StatusUnauthorized, "UNAUTHORIZED")
	})
}

// keyWrites: the write of a key that may configure is stored.
func (e *errorSuite) keyWrites(t *testing.T) {
	a := e.w.A.Tenant
	key := harness.Bearer(e.w.A.ServiceKeys[harness.RoleAdmin].Secret)
	made := createRule(t, e.s, key, a.ProjectID, latencyRule(a.EnvironmentID, "of a key"))
	row := rowOf(t, made.ID)
	harness.Equal(t, "row name, threshold, enabled", [3]any{row.Name, row.Threshold, row.Enabled},
		[3]any{"of a key", float64(threshold), true})
	harness.Equal(t, "read back", harness.OK[rule](t, harness.Get(t, e.s, key, rulePath(a.ProjectID, made.ID))), made)
}

// otherOrganization: API section, "another org -> 404".
func (e *errorSuite) otherOrganization(t *testing.T) {
	owner := e.w.B.As(harness.RoleOwner)
	t.Run("on the project of A", func(t *testing.T) {
		e.refused(t, owner, append(e.reads(), e.writes()...), http.StatusNotFound, "NOT_FOUND")
	})
	t.Run("with ids of A in the own project", func(t *testing.T) {
		p := e.w.B.Tenant.ProjectID
		e.refused(t, owner, []call{
			{"get", http.MethodGet, rulePath(p, e.id), nil},
			{"edit", http.MethodPatch, rulePath(p, e.id), map[string]any{"threshold": 5}},
			{"delete", http.MethodDelete, rulePath(p, e.id), nil},
			{"create on an environment of A", http.MethodPost, rulesPath(p), latencyRule(e.w.A.Tenant.EnvironmentID, "theirs")},
		}, http.StatusNotFound, "NOT_FOUND")
	})
}

// invalidFields are the field values a create and a preview must refuse, one per validation rule. A threshold that is
// not finite cannot be sent, as JSON carries no NaN or Inf: only the JSON type of the threshold is checked.
var invalidFields = []struct {
	name  string
	patch map[string]any
}{
	{"unknown metric", map[string]any{"metric": "turns.unknown"}},
	{"stat the metric does not have", map[string]any{"stat": "ratio"}},
	{"window not in the list", map[string]any{"windowSeconds": 600}},
	{"comparator", map[string]any{"comparator": "="}},
	{"filter not empty", map[string]any{"filter": map[string]any{"agent": "bot"}}},
	{"threshold of the wrong JSON type", map[string]any{"threshold": "NaN"}},
	{"minSamples below 1", map[string]any{"minSamples": 0}},
	{"minSamples above the maximum", map[string]any{"minSamples": 1000001}},
}

// ruleFields are the refused values of the fields a preview does not take.
var ruleFields = []struct {
	name  string
	patch map[string]any
}{
	{"severity", map[string]any{"severity": "info"}},
	{"repeat not in the list", map[string]any{"repeatEvery": "2h"}},
	{"name empty", map[string]any{"name": ""}},
	{"name blank", map[string]any{"name": "   "}},
	{"name too long", map[string]any{"name": strings.Repeat("n", 121)}},
}

func (e *errorSuite) invalid(t *testing.T) {
	p, env := e.w.A.Tenant.ProjectID, e.w.A.Tenant.EnvironmentID
	with := func(patch map[string]any) map[string]any {
		body := latencyRule(env, "valid name")
		maps.Copy(body, patch)
		return body
	}
	var calls []call
	for _, f := range invalidFields {
		calls = append(calls,
			call{"create: " + f.name, http.MethodPost, rulesPath(p), with(f.patch)},
			call{"edit: " + f.name, http.MethodPatch, rulePath(p, e.id), f.patch},
			call{"preview: " + f.name, http.MethodPost, previewPath(p), with(f.patch)})
	}
	for _, f := range ruleFields {
		calls = append(calls,
			call{"create: " + f.name, http.MethodPost, rulesPath(p), with(f.patch)},
			call{"edit: " + f.name, http.MethodPatch, rulePath(p, e.id), f.patch})
	}
	calls = append(calls,
		call{"edit: silence not in the list", http.MethodPatch, rulePath(p, e.id), map[string]any{"silence": "2h"}},
		call{"episodes: limit 0", http.MethodGet, episodesPath(p) + "?limit=0", nil},
		call{"episodes: limit too big", http.MethodGet, episodesPath(p) + "?limit=101", nil},
		call{"episodes: malformed cursor", http.MethodGet, episodesPath(p) + "?cursor=not-a-cursor", nil})
	e.refused(t, e.w.A.As(harness.RoleOwner), calls, http.StatusBadRequest, "VALIDATION")
}

// duplicate: contract details, "unique per environment case-insensitive (409)".
func (e *errorSuite) duplicate(t *testing.T) {
	owner, a := e.w.A.As(harness.RoleOwner), e.w.A.Tenant
	other := createRule(t, e.s, owner, a.ProjectID, latencyRule(a.EnvironmentID, "Other"))
	e.refused(t, owner, []call{
		{"create", http.MethodPost, rulesPath(a.ProjectID), latencyRule(a.EnvironmentID, "SLOW TURNS")},
		{"rename", http.MethodPatch, rulePath(a.ProjectID, other.ID), map[string]any{"name": "slow turns"}},
	}, http.StatusConflict, "CONFLICT")
	second := harness.SeedEnvironment(t, a, "second")
	createRule(t, e.s, owner, a.ProjectID, latencyRule(second.EnvironmentID, "Slow turns"))
}
