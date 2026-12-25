//go:build integration

package prompts

import (
	"cmp"
	"net/http"
	"slices"
	"testing"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

// variant is one version of a publication with its share of the traffic.
type variant struct {
	Version int `json:"version" db:"version"`
	Weight  int `json:"weight" db:"weight"`
}

// live is what an environment serves of a prompt.
type live struct {
	EnvironmentID string    `json:"environmentId"`
	PublishedAt   string    `json:"publishedAt"`
	Variants      []variant `json:"variants"`
}

type prompt struct {
	ID            string  `json:"id"`
	Name          string  `json:"name"`
	Description   string  `json:"description"`
	ArchivedAt    *string `json:"archivedAt"`
	CreatedAt     string  `json:"createdAt"`
	LatestVersion int     `json:"latestVersion"`
	Live          []live  `json:"live"`
}

type version struct {
	ID        string   `json:"id"`
	Version   int      `json:"version"`
	Text      string   `json:"text"`
	Note      string   `json:"note"`
	CreatedBy string   `json:"createdBy"`
	CreatedAt string   `json:"createdAt"`
	Variables []string `json:"variables"`
}

type rollout struct {
	ID        string    `json:"id"`
	CreatedBy string    `json:"createdBy"`
	CreatedAt string    `json:"createdAt"`
	Variants  []variant `json:"variants"`
}

type promptRow struct {
	ID          string     `db:"id"`
	TenantID    string     `db:"tenant_id"`
	ProjectID   string     `db:"project_id"`
	Name        string     `db:"name"`
	Description *string    `db:"description"`
	ArchivedAt  *time.Time `db:"archived_at"`
	CreatedAt   time.Time  `db:"created_at"`
}

type versionRow struct {
	ID        string    `db:"id"`
	TenantID  string    `db:"tenant_id"`
	ProjectID string    `db:"project_id"`
	Version   int       `db:"version"`
	Text      string    `db:"text"`
	Note      *string   `db:"note"`
	CreatedBy *string   `db:"created_by"`
	CreatedAt time.Time `db:"created_at"`
}

type rolloutRow struct {
	ID            string    `db:"id"`
	TenantID      string    `db:"tenant_id"`
	ProjectID     string    `db:"project_id"`
	EnvironmentID string    `db:"environment_id"`
	Seed          string    `db:"seed"`
	CreatedBy     *string   `db:"created_by"`
	CreatedAt     time.Time `db:"created_at"`
}

// request is one call of the API, named for its subtest.
type request struct {
	name, method, path string
	body               any
}

type suite struct {
	s *harness.Server
	w *harness.World
}

func newSuite(t *testing.T) *suite {
	t.Helper()
	s := harness.StartServer(t)
	return &suite{s: s, w: harness.SeedWorld(t, s)}
}

func (f *suite) owner() harness.Credential { return f.w.A.As(harness.RoleOwner) }

// newProject seeds a project with one environment in organization A, one per case.
func (f *suite) newProject(t *testing.T, label string) harness.Tenant {
	t.Helper()
	return harness.SeedProject(t, f.w.A.Tenant, label)
}

func promptsPath(projectID string) string {
	return harness.ProjectsPath + "/" + projectID + "/prompts"
}

func promptPath(projectID, promptID string) string { return promptsPath(projectID) + "/" + promptID }

func versionsPath(projectID, promptID string) string {
	return promptPath(projectID, promptID) + "/versions"
}

func rolloutsPath(projectID, environmentID, promptID string) string {
	return harness.ProjectsPath + "/" + projectID + "/environments/" + environmentID + "/prompts/" + promptID + "/rollouts"
}

func send[T any](t *testing.T, f *suite, method, path string, body any) T {
	t.Helper()
	return harness.OK[T](t, harness.API(t, f.s, f.owner(), method, path, body))
}

func (f *suite) create(t *testing.T, projectID, name, text string) prompt {
	t.Helper()
	return send[prompt](t, f, http.MethodPost, promptsPath(projectID), map[string]any{"name": name, "text": text})
}

func (f *suite) get(t *testing.T, projectID, id string) prompt {
	t.Helper()
	return send[prompt](t, f, http.MethodGet, promptPath(projectID, id), nil)
}

// list reads the prompts of the project; suffix is the query.
func (f *suite) list(t *testing.T, projectID, suffix string) []prompt {
	t.Helper()
	return send[[]prompt](t, f, http.MethodGet, promptsPath(projectID)+suffix, nil)
}

func (f *suite) patch(t *testing.T, projectID, id string, body map[string]any) prompt {
	t.Helper()
	return send[prompt](t, f, http.MethodPatch, promptPath(projectID, id), body)
}

func (f *suite) addVersion(t *testing.T, projectID, id, text string) version {
	t.Helper()
	return send[version](t, f, http.MethodPost, versionsPath(projectID, id), map[string]any{"text": text})
}

func (f *suite) versions(t *testing.T, projectID, id string) []version {
	t.Helper()
	return harness.Paged[version](t, f.s, f.owner(), versionsPath(projectID, id)+"?")
}

func (f *suite) publish(t *testing.T, tn harness.Tenant, id string, variants ...variant) rollout {
	t.Helper()
	path := rolloutsPath(tn.ProjectID, tn.EnvironmentID, id)
	return send[rollout](t, f, http.MethodPost, path, map[string]any{"variants": variants})
}

func (f *suite) rollouts(t *testing.T, tn harness.Tenant, id string) []rollout {
	t.Helper()
	return harness.Paged[rollout](t, f.s, f.owner(), rolloutsPath(tn.ProjectID, tn.EnvironmentID, id)+"?")
}

// sorted orders variants by version, the order every answer must use.
func sorted(v []variant) []variant {
	out := slices.Clone(v)
	slices.SortFunc(out, func(a, b variant) int { return cmp.Compare(a.Version, b.Version) })
	return out
}

// promptColumns selects a prompt row.
const promptColumns = `select id, tenant_id, project_id, name, description, archived_at, created_at from prompt`

func promptRows(t *testing.T, projectID string) []promptRow {
	t.Helper()
	return harness.Rows[promptRow](t, promptColumns+` where project_id = $1 order by name`, projectID)
}

func promptRowOf(t *testing.T, projectID, id string) promptRow {
	t.Helper()
	return harness.One[promptRow](t, promptColumns+` where project_id = $1 and id = $2`, projectID, id)
}

func versionRows(t *testing.T, promptID string) []versionRow {
	t.Helper()
	return harness.Rows[versionRow](t, `select id, tenant_id, project_id, version, text, note, created_by, created_at
		from prompt_version where prompt_id = $1 order by version`, promptID)
}

// rolloutRows lists the publications of a prompt in an environment, oldest first.
func rolloutRows(t *testing.T, promptID, environmentID string) []rolloutRow {
	t.Helper()
	return harness.Rows[rolloutRow](t, `select id, tenant_id, project_id, environment_id, seed, created_by, created_at
		from prompt_rollout where prompt_id = $1 and environment_id = $2 order by created_at, id`, promptID, environmentID)
}

func variantRows(t *testing.T, rolloutID string) []variant {
	t.Helper()
	return harness.Rows[variant](t, `select v.version, r.weight from prompt_rollout_variant r
		join prompt_version v on v.id = r.version_id where r.rollout_id = $1 order by v.version`, rolloutID)
}

func seedOf(t *testing.T, rolloutID string) string {
	t.Helper()
	return harness.One[string](t, `select seed from prompt_rollout where id = $1`, rolloutID)
}
