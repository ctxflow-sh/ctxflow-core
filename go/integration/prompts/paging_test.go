//go:build integration

package prompts

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

// paging is a prompt with more versions and more publications than a default page holds.
type paging struct {
	*suite
	tn, other harness.Tenant
	id, twin  string
}

const (
	manyVersions = 21
	manyRollouts = 51
)

func TestPromptPaging(t *testing.T) {
	p := &paging{suite: newSuite(t)}
	p.seed(t)
	t.Run("the versions are walked page by page, newest first", p.walkVersions)
	t.Run("the publications are walked page by page, newest first", p.walkRollouts)
	t.Run("an unreadable or foreign cursor and a limit out of range are refused", p.refusedQueries)
}

// seed makes a long prompt and a short twin, each published in two environments.
func (p *paging) seed(t *testing.T) {
	t.Helper()
	p.tn = p.newProject(t, "paging")
	p.other = harness.SeedEnvironment(t, p.tn, "paging-staging")
	p.id = p.create(t, p.tn.ProjectID, "long", "v1").ID
	p.twin = p.create(t, p.tn.ProjectID, "long-twin", "v1").ID
	for n := 2; n <= manyVersions; n++ {
		p.addVersion(t, p.tn.ProjectID, p.id, fmt.Sprintf("v%d", n))
	}
	p.addVersion(t, p.tn.ProjectID, p.twin, "v2")
	for n := range manyRollouts {
		p.publish(t, p.tn, p.id, variant{n%manyVersions + 1, 100})
	}
	for n := 1; n <= 2; n++ {
		p.publish(t, p.tn, p.twin, variant{n, 100})
		p.publish(t, p.other, p.id, variant{n, 100})
	}
}

// pagedList is a paged list, the id of its items and every id it holds, newest first.
type pagedList[T any] struct {
	path string
	id   func(T) string
	want []string
}

// walk reads every page of the list with the query and checks the sizes of the pages and the ids, in order.
func (l pagedList[T]) walk(t *testing.T, p *paging, query string, limit int) {
	t.Helper()
	pages := harness.Pages[T](t, p.s, p.owner(), l.path+query)
	got := []string{}
	sizes := make([]int, len(pages))
	for i, page := range pages {
		sizes[i] = len(page.Items)
		got = append(got, harness.Pluck(page.Items, l.id)...)
		harness.Equal(t, "nextCursor is null on the last page only", page.NextCursor == nil, i == len(pages)-1)
	}
	harness.Equal(t, "page sizes of "+query, sizes, sizesOf(len(l.want), limit))
	harness.Equal(t, "items of "+query, got, l.want)
}

// all walks the list with its default limit and with each of the limits.
func (l pagedList[T]) all(t *testing.T, p *paging, standard int, limits ...int) {
	t.Helper()
	l.walk(t, p, "?", standard)
	for _, limit := range limits {
		l.walk(t, p, fmt.Sprintf("?limit=%d", limit), limit)
	}
}

// sizesOf are the page sizes of a list of total items read limit by limit.
func sizesOf(total, limit int) []int {
	var sizes []int
	for ; total > limit; total -= limit {
		sizes = append(sizes, limit)
	}
	return append(sizes, total)
}

func (p *paging) walkVersions(t *testing.T) {
	want := harness.Pluck(versionRows(t, p.id), func(r versionRow) string { return r.ID })
	slices.Reverse(want)
	harness.Equal(t, "versions", len(want), manyVersions)
	list := pagedList[version]{versionsPath(p.tn.ProjectID, p.id), func(v version) string { return v.ID }, want}
	list.all(t, p, 20, 1, 2, 7, manyVersions, 50)
}

func (p *paging) walkRollouts(t *testing.T) {
	want := harness.Pluck(rolloutRows(t, p.id, p.tn.EnvironmentID), func(r rolloutRow) string { return r.ID })
	slices.Reverse(want)
	harness.Equal(t, "publications", len(want), manyRollouts)
	path := rolloutsPath(p.tn.ProjectID, p.tn.EnvironmentID, p.id)
	list := pagedList[rollout]{path, func(r rollout) string { return r.ID }, want}
	list.all(t, p, 50, 1, 17, 20, manyRollouts, 100)
}

// cursorOf is the cursor of the first page of one item of the list at path.
func (p *paging) cursorOf(t *testing.T, path string) string {
	t.Helper()
	page := harness.OK[harness.Page[map[string]any]](t, harness.Get(t, p.s, p.owner(), path+"?limit=1"))
	return harness.Deref(t, page.NextCursor, "nextCursor of "+path)
}

// refusedQuery is a query of a list that must be refused on one field.
type refusedQuery struct{ name, path, query, field string }

func (p *paging) refusedQueries(t *testing.T) {
	project := p.tn.ProjectID
	versions := versionsPath(project, p.id)
	rollouts := rolloutsPath(project, p.tn.EnvironmentID, p.id)
	ofVersions := "cursor=" + p.cursorOf(t, versions)
	ofRollouts := "cursor=" + p.cursorOf(t, rollouts)
	twinVersions := "cursor=" + p.cursorOf(t, versionsPath(project, p.twin))
	twinRollouts := "cursor=" + p.cursorOf(t, rolloutsPath(project, p.tn.EnvironmentID, p.twin))
	elsewhere := "cursor=" + p.cursorOf(t, rolloutsPath(project, p.other.EnvironmentID, p.id))
	long := "cursor=" + strings.Repeat("a", 513)
	for _, c := range []refusedQuery{
		{"versions: unreadable", versions, "cursor=not-a-cursor", "cursor"},
		{"versions: 513 characters", versions, long, "cursor"},
		{"versions: of another prompt", versions, twinVersions, "cursor"},
		{"versions: of the publications", versions, ofRollouts, "cursor"},
		{"versions: limit 0", versions, "limit=0", "limit"},
		{"versions: limit 51", versions, "limit=51", "limit"},
		{"rollouts: unreadable", rollouts, "cursor=not-a-cursor", "cursor"},
		{"rollouts: 513 characters", rollouts, long, "cursor"},
		{"rollouts: of another prompt", rollouts, twinRollouts, "cursor"},
		{"rollouts: of another environment", rollouts, elsewhere, "cursor"},
		{"rollouts: of the versions", rollouts, ofVersions, "cursor"},
		{"rollouts: limit 0", rollouts, "limit=0", "limit"},
		{"rollouts: limit 101", rollouts, "limit=101", "limit"},
	} {
		t.Run(c.name, func(t *testing.T) {
			harness.AssertInvalid(t, harness.Get(t, p.s, p.owner(), c.path+"?"+c.query), c.field)
		})
	}
}
