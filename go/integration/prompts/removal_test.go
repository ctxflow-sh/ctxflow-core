//go:build integration

package prompts

import (
	"net/http"
	"testing"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

// kept counts the rows of the four tables of a project.
func kept(t *testing.T, projectID string) [4]int {
	t.Helper()
	count := func(table string) int {
		return harness.RowsWhere(t, "project_id", projectID)[table]
	}
	return [4]int{count("prompt"), count("prompt_version"), count("prompt_rollout"), count("prompt_rollout_variant")}
}

// remove deletes the resource at path: it then waits for its purge.
func (f *suite) remove(t *testing.T, path string) {
	t.Helper()
	harness.API(t, f.s, f.owner(), http.MethodDelete, path, nil).RequireStatus(t, http.StatusOK)
}

// purge asks for the purge of the deleted resource at path and runs the sweep until gone.
func (f *suite) purge(t *testing.T, path string, gone func() bool) {
	t.Helper()
	harness.API(t, f.s, f.owner(), http.MethodPost, path+"/purge", map[string]any{}).RequireStatus(t, http.StatusOK)
	harness.RunTaskUntil(t, f.s, harness.TaskPurgeSweep, gone, 0)
}

// hiddenWhilePending checks a deleted environment that still waits for its purge: out of live, its rollouts not found.
func (f *suite) hiddenWhilePending(t *testing.T, kept, gone harness.Tenant, promptID string) {
	t.Helper()
	harness.Equal(t, "publications still stored", len(rolloutRows(t, promptID, gone.EnvironmentID)), 2)
	listed := harness.Only(t, f.list(t, kept.ProjectID, ""), "prompts")
	for _, p := range []prompt{f.get(t, kept.ProjectID, promptID), listed} {
		harness.Equal(t, "live environment", harness.Only(t, p.Live, "live").EnvironmentID, kept.EnvironmentID)
	}
	path := rolloutsPath(gone.ProjectID, gone.EnvironmentID, promptID)
	before := harness.SnapshotTenant(t, kept.TenantID)
	harness.AssertCode(t, harness.Get(t, f.s, f.owner(), path), http.StatusNotFound, "NOT_FOUND")
	body := map[string]any{"variants": []variant{{1, 100}}}
	harness.AssertCode(t, harness.API(t, f.s, f.owner(), http.MethodPost, path, body), http.StatusNotFound, "NOT_FOUND")
	harness.AssertUnchanged(t, kept.TenantID, before)
}

func TestPromptRemoval(t *testing.T) {
	f := newSuite(t)
	tn := f.newProject(t, "removal")
	staging := harness.SeedEnvironment(t, tn, "removal-staging")
	p := f.create(t, tn.ProjectID, "removed", "one")
	f.addVersion(t, tn.ProjectID, p.ID, "two")
	f.publish(t, tn, p.ID, variant{1, 100})
	f.publish(t, staging, p.ID, variant{1, 50}, variant{2, 50})
	f.publish(t, staging, p.ID, variant{2, 100})
	other := f.newProject(t, "removal-other")
	sibling := f.create(t, other.ProjectID, "stays", "one")
	f.publish(t, other, sibling.ID, variant{1, 100})
	harness.Equal(t, "rows before", kept(t, tn.ProjectID), [4]int{1, 2, 3, 4})

	t.Run("an environment takes its publications with it", func(t *testing.T) {
		history := f.rollouts(t, tn, p.ID)
		versions := f.versions(t, tn.ProjectID, p.ID)
		path := harness.ProjectsPath + "/" + tn.ProjectID + "/environments/" + staging.EnvironmentID
		f.remove(t, path)
		f.hiddenWhilePending(t, tn, staging, p.ID)
		f.purge(t, path, func() bool {
			_, exists := harness.FindEnvRow(t, staging.EnvironmentID)
			return !exists
		})
		harness.Equal(t, "rows", kept(t, tn.ProjectID), [4]int{1, 2, 1, 1})
		harness.Equal(t, "publications of the removed environment", len(rolloutRows(t, p.ID, staging.EnvironmentID)), 0)
		harness.Equal(t, "rollouts of the other environment", f.rollouts(t, tn, p.ID), history)
		harness.Equal(t, "versions", f.versions(t, tn.ProjectID, p.ID), versions)
		now := harness.Only(t, f.get(t, tn.ProjectID, p.ID).Live, "live environments")
		harness.Equal(t, "live environment", now.EnvironmentID, tn.EnvironmentID)
	})
	t.Run("a project takes everything with it", func(t *testing.T) {
		f.remove(t, harness.ProjectsPath+"/"+tn.ProjectID)
		f.purge(t, harness.ProjectsPath+"/"+tn.ProjectID, func() bool {
			_, exists := harness.FindProjectRow(t, tn.ProjectID)
			return !exists
		})
		harness.Equal(t, "rows", kept(t, tn.ProjectID), [4]int{})
		harness.Equal(t, "rows of the other project", kept(t, other.ProjectID), [4]int{1, 1, 1, 1})
		harness.AssertCode(t, harness.API(t, f.s, f.owner(), http.MethodGet, promptPath(tn.ProjectID, p.ID), nil),
			http.StatusNotFound, "NOT_FOUND")
	})
}
