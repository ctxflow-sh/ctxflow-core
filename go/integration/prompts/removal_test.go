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

// purge deletes the resource at path, asks for its purge and runs the sweep until gone.
func (f *suite) purge(t *testing.T, path string, gone func() bool) {
	t.Helper()
	harness.API(t, f.s, f.owner(), http.MethodDelete, path, nil).RequireStatus(t, http.StatusOK)
	harness.API(t, f.s, f.owner(), http.MethodPost, path+"/purge", map[string]any{}).RequireStatus(t, http.StatusOK)
	harness.RunTaskUntil(t, f.s, harness.TaskPurgeSweep, gone, 0)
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
		f.purge(t, harness.ProjectsPath+"/"+tn.ProjectID+"/environments/"+staging.EnvironmentID, func() bool {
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
