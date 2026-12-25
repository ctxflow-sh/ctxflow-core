//go:build integration

package prompts

import (
	"fmt"
	"net/http"
	"slices"
	"testing"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

const (
	firstText  = "Hello {{ name }}, {{\tquestion\t}} {{name}} {{_x1}} {{1bad}} {{a b}} {{a.b}} {single}"
	secondText = "Answer {{question}} shortly."
)

// life is one prompt followed from its creation to its return to the first version.
type life struct {
	*suite
	tn      harness.Tenant
	created prompt
	v1, v2  version
	// published are the publications, oldest first.
	published []rollout
}

func TestPromptLife(t *testing.T) {
	l := &life{suite: newSuite(t)}
	l.tn = l.newProject(t, "life")
	steps := []struct {
		name string
		run  func(*testing.T)
	}{
		{"create makes the prompt and version 1 and publishes nothing", l.createStep},
		{"the author is shown as on an evaluator version", l.author},
		{"a new version gets the next number and publishes nothing", l.newVersion},
		{"publish makes one version live in the environment", l.publishStep},
		{"split serves two versions under a new seed", l.split},
		{"new weights of the same versions keep the seed", l.reweigh},
		{"going back is one more publication", l.goBack},
	}
	for _, s := range steps {
		if !t.Run(s.name, s.run) {
			t.FailNow()
		}
	}
}

// readBack checks that get and list answer the same prompt.
func (l *life) readBack(t *testing.T) prompt {
	t.Helper()
	got := l.get(t, l.tn.ProjectID, l.created.ID)
	listed := harness.Only(t, l.list(t, l.tn.ProjectID, ""), "listed prompts")
	harness.Equal(t, "listed prompt", listed, got)
	return got
}

func (l *life) createStep(t *testing.T) {
	body := map[string]any{"name": "support-answer", "text": firstText, "description": "Answers support", "note": "first"}
	l.created = send[prompt](t, l.suite, http.MethodPost, promptsPath(l.tn.ProjectID), body)
	harness.Equal(t, "name and description", [2]string{l.created.Name, l.created.Description}, [2]string{"support-answer", "Answers support"})
	harness.Equal(t, "archivedAt", l.created.ArchivedAt, nil)
	harness.Equal(t, "latestVersion", l.created.LatestVersion, 1)
	harness.Equal(t, "live items", len(l.created.Live), 0)

	row := harness.Only(t, promptRows(t, l.tn.ProjectID), "prompt rows")
	harness.Equal(t, "prompt row", [4]string{row.ID, row.TenantID, row.ProjectID, row.Name},
		[4]string{l.created.ID, l.tn.TenantID, l.tn.ProjectID, "support-answer"})
	harness.Equal(t, "row description", harness.Deref(t, row.Description, "description"), "Answers support")
	harness.Equal(t, "row archived_at", row.ArchivedAt, nil)
	harness.AssertTimeText(t, "createdAt", l.created.CreatedAt, row.CreatedAt)

	l.v1 = harness.Only(t, l.versions(t, l.tn.ProjectID, l.created.ID), "versions")
	harness.Equal(t, "version 1", [3]any{l.v1.Version, l.v1.Text, l.v1.Note}, [3]any{1, firstText, "first"})
	harness.Equal(t, "variables, distinct and in order of first use", l.v1.Variables, []string{"name", "question", "_x1"})
	l.assertVersionRow(t, l.v1)
	harness.Equal(t, "publications", len(rolloutRows(t, l.created.ID, l.tn.EnvironmentID)), 0)
	harness.Equal(t, "rollouts", len(l.rollouts(t, l.tn, l.created.ID)), 0)
	harness.Equal(t, "read back", l.readBack(t), l.created)
}

func (l *life) assertVersionRow(t *testing.T, v version) {
	t.Helper()
	row := harness.Find(t, versionRows(t, l.created.ID), "version row", func(r versionRow) bool { return r.ID == v.ID })
	harness.Equal(t, "version row", [4]any{row.TenantID, row.ProjectID, row.Version, row.Text},
		[4]any{l.tn.TenantID, l.tn.ProjectID, v.Version, v.Text})
	note := ""
	if row.Note != nil {
		note = *row.Note
	}
	harness.Equal(t, "row note", note, v.Note)
	if harness.Deref(t, row.CreatedBy, "created_by") == "" || v.CreatedBy == "" {
		t.Errorf("version without an author: %+v", v)
	}
	harness.AssertTimeText(t, "createdAt", v.CreatedAt, row.CreatedAt)
}

// author compares the createdBy of a prompt version with the one of an evaluator version of the same user.
func (l *life) author(t *testing.T) {
	project := harness.ProjectsPath + "/" + l.tn.ProjectID
	field := send[struct {
		ID string `json:"id"`
	}](t, l.suite, http.MethodPost, project+"/score-configs", map[string]any{"name": "tone", "valueType": "like"})
	type evaluatorVersion struct {
		CreatedBy *string `json:"createdBy"`
	}
	evaluator := send[struct {
		ID string `json:"id"`
	}](t, l.suite, http.MethodPost, project+"/evaluators",
		map[string]any{"name": "tone judge", "fieldId": field.ID, "instructions": "Is {{answer}} polite?"})
	listed := send[[]evaluatorVersion](t, l.suite, http.MethodGet, project+"/evaluators/"+evaluator.ID+"/versions", nil)
	want := harness.Deref(t, harness.First(t, listed, "evaluator versions").CreatedBy, "createdBy of the evaluator version")
	harness.Equal(t, "createdBy", l.v1.CreatedBy, want)
}

func (l *life) newVersion(t *testing.T) {
	l.v2 = l.addVersion(t, l.tn.ProjectID, l.created.ID, secondText)
	harness.Equal(t, "version 2", [3]any{l.v2.Version, l.v2.Text, l.v2.Note}, [3]any{2, secondText, ""})
	harness.Equal(t, "variables", l.v2.Variables, []string{"question"})
	l.assertVersionRow(t, l.v2)
	l.assertVersionRow(t, l.v1)
	harness.Equal(t, "version rows", len(versionRows(t, l.created.ID)), 2)
	harness.Equal(t, "versions, newest first", l.versions(t, l.tn.ProjectID, l.created.ID), []version{l.v2, l.v1})
	want := l.created
	want.LatestVersion = 2
	harness.Equal(t, "prompt", l.readBack(t), want)
	harness.Equal(t, "publications", len(rolloutRows(t, l.created.ID, l.tn.EnvironmentID)), 0)
}

// publishAndCheck publishes the variants and checks the answer, the rows, the history and what the prompt says is live.
func (l *life) publishAndCheck(t *testing.T, variants ...variant) rollout {
	t.Helper()
	got := l.publish(t, l.tn, l.created.ID, variants...)
	harness.Equal(t, "published variants", sorted(got.Variants), sorted(variants))
	harness.Equal(t, "createdBy", got.CreatedBy, l.v1.CreatedBy)
	l.published = append(l.published, got)

	rows := rolloutRows(t, l.created.ID, l.tn.EnvironmentID)
	harness.Equal(t, "rows, one per publication", harness.Pluck(rows, func(r rolloutRow) string { return r.ID }),
		harness.Pluck(l.published, func(r rollout) string { return r.ID }))
	for i, row := range rows {
		harness.Equal(t, "row owner", [2]string{row.TenantID, row.ProjectID}, [2]string{l.tn.TenantID, l.tn.ProjectID})
		if row.Seed == "" || harness.Deref(t, row.CreatedBy, "created_by") == "" {
			t.Errorf("publication without seed or author: %+v", row)
		}
		harness.AssertTimeText(t, "createdAt", l.published[i].CreatedAt, row.CreatedAt)
		harness.Equal(t, "variant rows", variantRows(t, row.ID), sorted(l.published[i].Variants))
	}

	history := slices.Clone(l.published)
	slices.Reverse(history)
	harness.Equal(t, "rollouts, newest first", l.rollouts(t, l.tn, l.created.ID), history)
	now := harness.Only(t, l.readBack(t).Live, "live environments")
	harness.Equal(t, "live", [2]any{now.EnvironmentID, sorted(now.Variants)}, [2]any{l.tn.EnvironmentID, sorted(variants)})
	harness.Equal(t, "publishedAt", now.PublishedAt, got.CreatedAt)
	return got
}

func (l *life) publishStep(t *testing.T) {
	l.publishAndCheck(t, variant{1, 100})
}

func (l *life) split(t *testing.T) {
	before := seedOf(t, l.published[0].ID)
	got := l.publishAndCheck(t, variant{1, 50}, variant{2, 50})
	if seedOf(t, got.ID) == before {
		t.Error("another set of versions kept the seed")
	}
}

func (l *life) reweigh(t *testing.T) {
	before := seedOf(t, l.published[1].ID)
	got := l.publishAndCheck(t, variant{2, 99}, variant{1, 1})
	harness.Equal(t, "seed of the same set of versions", seedOf(t, got.ID), before)
}

func (l *life) goBack(t *testing.T) {
	first, split := seedOf(t, l.published[0].ID), seedOf(t, l.published[2].ID)
	got := l.publishAndCheck(t, variant{1, 100})
	if seed := seedOf(t, got.ID); seed == split || seed == first {
		t.Errorf("seed %q of another set than the live one is not new", seed)
	}
	harness.Equal(t, "versions are never updated", l.versions(t, l.tn.ProjectID, l.created.ID), []version{l.v2, l.v1})
}

func TestPromptSeedsAndConcurrency(t *testing.T) {
	f := newSuite(t)
	t.Run("the seed follows the set of versions of the live publication", f.seeds)
	t.Run("concurrent new versions get every number once", f.concurrentVersions)
}

func (f *suite) seeds(t *testing.T) {
	tn := f.newProject(t, "seeds")
	other := harness.SeedEnvironment(t, tn, "seeds-staging")
	first := f.create(t, tn.ProjectID, "seeded", "one")
	second := f.create(t, tn.ProjectID, "seeded-too", "one")
	for i := range 2 {
		f.addVersion(t, tn.ProjectID, first.ID, fmt.Sprintf("more %d", i))
	}
	seed := func(env harness.Tenant, id string, variants ...variant) string {
		return seedOf(t, f.publish(t, env, id, variants...).ID)
	}
	plain := seed(tn, first.ID, variant{1, 100})
	harness.Equal(t, "same publication again", seed(tn, first.ID, variant{1, 100}), plain)
	elsewhere := seed(other, first.ID, variant{1, 100})
	twin := seed(tn, second.ID, variant{1, 100})
	pair := seed(tn, first.ID, variant{1, 50}, variant{2, 50})
	harness.Equal(t, "same pair, other weights and order", seed(tn, first.ID, variant{2, 10}, variant{1, 90}), pair)
	three := seed(tn, first.ID, variant{1, 40}, variant{2, 30}, variant{3, 30})
	swapped := seed(tn, first.ID, variant{1, 50}, variant{3, 50})
	single := seed(tn, first.ID, variant{3, 100})
	seen := map[string]bool{}
	for _, s := range []string{plain, elsewhere, twin, pair, three, swapped, single} {
		if s == "" || seen[s] {
			t.Errorf("seed %q is empty or repeated between publications that each need a new one", s)
		}
		seen[s] = true
	}
	harness.Equal(t, "the other environment keeps its own publication",
		variantRows(t, harness.Only(t, rolloutRows(t, first.ID, other.EnvironmentID), "rows").ID), []variant{{1, 100}})
}

func (f *suite) concurrentVersions(t *testing.T) {
	tn := f.newProject(t, "race")
	for round := range 3 {
		p := f.create(t, tn.ProjectID, fmt.Sprintf("race-%d", round), "base")
		const extra = 12
		bodies := make([]any, extra)
		for i := range bodies {
			bodies[i] = map[string]any{"text": fmt.Sprintf("text %d", i)}
		}
		answers := harness.APIConcurrently(t, f.s, f.owner(), http.MethodPost, versionsPath(tn.ProjectID, p.ID), bodies)
		made := harness.Pluck(answers, func(r harness.Resp) version { return harness.OK[version](t, r) })
		numbers := harness.Pluck(made, func(v version) int { return v.Version })
		slices.Sort(numbers)
		want := []int{2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13}
		harness.Equal(t, "numbers answered", numbers, want)
		rows := versionRows(t, p.ID)
		harness.Equal(t, "numbers stored", harness.Pluck(rows, func(r versionRow) int { return r.Version }), append([]int{1}, want...))
		for i, v := range made {
			harness.Equal(t, "text of the answer", v.Text, fmt.Sprintf("text %d", i))
			row := harness.Find(t, rows, "row of "+v.ID, func(r versionRow) bool { return r.ID == v.ID })
			harness.Equal(t, "stored number and text", [2]any{row.Version, row.Text}, [2]any{v.Version, v.Text})
		}
		harness.Equal(t, "latestVersion", f.get(t, tn.ProjectID, p.ID).LatestVersion, extra+1)
		harness.Equal(t, "listed", len(f.versions(t, tn.ProjectID, p.ID)), extra+1)
	}
}
