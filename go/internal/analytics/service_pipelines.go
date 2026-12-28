package analytics

import (
	"context"
	"sort"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/collation"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/apierr"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/db"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/tenant"
)

// PipelinesQuery is the query of the list of runs: a window by the start of the run, filters, a group and a page.
type PipelinesQuery struct {
	Range
	Status, Q, Name, Worker, Step string
	ArtifactKind, ArtifactRef     string
	GroupBy, Group, TZ            string
	Cursor                        string
	Limit                         int
}

func noPipelineRun() error { return apierr.NewNotFound("Run not found") }

func invalidGroup() error {
	return apierr.Of(apierr.Validation, "Invalid group", apierr.ValidationData{Issues: []apierr.ValidationIssue{}})
}

func optText(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

// readSteps reads the run spans of the runs, with the lineage spans of their traces that carry no run mark.
func readRunFacts(ctx context.Context, tx db.TenantTx, env db.Environment, refs []string) (map[string]*runFacts, error) {
	facts := map[string]*runFacts{}
	for i := 0; i < len(refs); i += runsPerRead {
		chunk := refs[i:min(i+runsPerRead, len(refs))]
		rows, err := loadStepRowsOfRuns(ctx, tx, env, chunk)
		if err != nil {
			return nil, err
		}
		chunkFacts := factsOf(rows)
		unmarked, err := unmarkedUnitsOf(ctx, tx, env, chunk)
		if err != nil {
			return nil, err
		}
		for ref, units := range unmarked {
			if f := chunkFacts[ref]; f != nil {
				f.Units = append(f.Units, units...)
			}
		}
		for ref, f := range chunkFacts {
			f.StepLineage, f.UnitLineage = lineageStepOf(f.Steps), lineageStepOf(f.Units)
			facts[ref] = f
		}
	}
	return facts, nil
}

// unmarkedUnitsOf are the lineage spans of the traces of the runs that carry no run mark, by the run each belongs to.
func unmarkedUnitsOf(ctx context.Context, tx db.TenantTx, env db.Environment, refs []string) (map[string][]stepRow, error) {
	out := map[string][]stepRow{}
	rows, err := loadUnmarkedUnits(ctx, tx, env, refs)
	if err != nil || len(rows) == 0 {
		return out, err
	}
	traces := make([]string, len(rows))
	for i, r := range rows {
		traces[i] = r.TraceID
	}
	ofRun, err := loadRunOfSpans(ctx, tx, env, traces)
	if err != nil {
		return nil, err
	}
	for _, r := range withRun(rows, ofRun) {
		if r.PipelineRef != nil {
			out[*r.PipelineRef] = append(out[*r.PipelineRef], r)
		}
	}
	return out, nil
}

func lineageStepOf(rows []stepRow) []lineageStep {
	out := make([]lineageStep, len(rows))
	for i, r := range rows {
		out[i] = r.lineage()
	}
	return out
}

// readRunRows are the runs refs with their steps, status, failures and inputs not through.
func readRunRows(ctx context.Context, tx db.TenantTx, env db.Environment, refs []string) (map[string]*runRow, error) {
	return readRunRowsAmong(ctx, tx, env, refs, nil)
}

// readRunRowsAmong is readRunRows with the run-level errors looked for in the traces of the runs among, which hold
// refs: the error of a run can be on a span of a trace that only another run has a span in. nil is the runs of refs.
func readRunRowsAmong(ctx context.Context, tx db.TenantTx, env db.Environment, refs, among []string) (map[string]*runRow, error) {
	out := map[string]*runRow{}
	if len(refs) == 0 {
		return out, nil
	}
	facts, err := readRunFacts(ctx, tx, env, refs)
	if err != nil {
		return nil, err
	}
	var allUnits []lineageStep
	for _, f := range facts {
		allUnits = append(allUnits, f.UnitLineage...)
	}
	artifacts, err := loadStepArtifacts(ctx, tx, env, candidatesOf(allUnits))
	if err != nil {
		return nil, err
	}
	lo := decideLineage(facts, artifacts)
	errs, names, err := loadRunExtras(ctx, tx, env, facts, among)
	if err != nil {
		return nil, err
	}
	for ref, f := range facts {
		out[ref] = buildRunRow(f, lo, errs[ref], parentNameOf(f, names))
	}
	return out, nil
}

func parentNameOf(f *runFacts, names map[string]string) *string {
	if f.ParentRef == nil {
		return nil
	}
	if n, ok := names[*f.ParentRef]; ok {
		return &n
	}
	return nil
}

// loadRunExtras are the errors of the runs (of all of among, when given) and the names of their parents.
func loadRunExtras(ctx context.Context, tx db.TenantTx, env db.Environment, facts map[string]*runFacts, among []string) (map[string][]runError, map[string]string, error) {
	keys := make([]string, 0, len(facts))
	var parents []string
	for k, f := range facts {
		keys = append(keys, k)
		if f.ParentRef != nil {
			parents = append(parents, *f.ParentRef)
		}
	}
	if among != nil {
		keys = among
	}
	errs, err := loadRunErrors(ctx, tx, env, keys)
	if err != nil {
		return nil, nil, err
	}
	names, err := loadRunNames(ctx, tx, env, parents)
	return errs, names, err
}

// pipelineConditions is what a query asks of the runs: the filter SQL decides and what is left to check once read.
type pipelineConditions struct {
	filter runPageFilter
	exact  exactFilter
}

func runConditions(q PipelinesQuery, unmarkedFailed []string) (pipelineConditions, error) {
	f := runPageFilter{From: &q.From, To: &q.To, UnmarkedFailed: unmarkedFailed}
	f.Name, f.Worker, f.Step = optText(q.Name), optText(q.Worker), optText(q.Step)
	if q.Q != "" {
		like := likeOf(q.Q)
		f.QLike = &like
	}
	if q.ArtifactKind != "" || q.ArtifactRef != "" {
		f.ArtifactKind, f.ArtifactRef = &q.ArtifactKind, &q.ArtifactRef
	}
	exact := exactFilter{Status: q.Status}
	if q.GroupBy != "" && q.Group != "" {
		if err := applyGroup(q, &f, &exact); err != nil {
			return pipelineConditions{}, err
		}
	}
	f.WantFailed = exact.Status == "failed" || exact.NotThrough
	return pipelineConditions{filter: f, exact: exact}, nil
}

// applyGroup narrows the filter to the group the query chose.
func applyGroup(q PipelinesQuery, f *runPageFilter, exact *exactFilter) error {
	switch q.GroupBy {
	case "name":
		f.GroupName = &q.Group
	case "worker":
		f.GroupWorker = &q.Group
	case "day":
		day, ok := validDay(q.Group)
		loc, okZone := zoneOf(q.TZ)
		if !ok || !okZone {
			return invalidGroup()
		}
		from, to := dayBounds(day, loc)
		f.DayFrom, f.DayTo = &from, &to
	case "status":
		switch q.Group {
		case "ok", "failed":
			exact.Status = q.Group
		case "notThrough":
			exact.NotThrough = true
		default:
			return invalidGroup()
		}
	}
	return nil
}

// failedUnmarkedFailed are the runs that may fail without a failed run span; read only when the query wants failed runs.
func failedUnmarkedFailed(ctx context.Context, tx db.TenantTx, env db.Environment, q PipelinesQuery) ([]string, error) {
	wants := q.Status == "failed" || (q.GroupBy == "status" && (q.Group == "failed" || q.Group == "notThrough"))
	if !wants {
		return nil, nil
	}
	return loadUnmarkedFailedRuns(ctx, tx, env, &q.From, &q.To)
}

func (c pipelineConditions) needsRows() bool { return c.exact.Status != "" || c.exact.NotThrough }

type passingRun struct {
	row     *runRow
	orderAt string
}

// pageScan is the state of the rounds of a page of runs.
type pageScan struct {
	found []passingRun
	after *runCursor
	more  bool
}

// scanRound reads one batch of runs and keeps those that pass the exact filter; done is true when the scan ends.
func scanRound(ctx context.Context, tx db.TenantTx, env db.Environment, cond pipelineConditions, st *pageScan, take int) (done bool, err error) {
	batch := take
	if cond.needsRows() {
		batch = max(take*2, 50)
	}
	f := cond.filter
	f.After, f.Limit = st.after, &batch
	refs, err := loadRunPage(ctx, tx, env, f)
	if err != nil {
		return true, err
	}
	names := make([]string, len(refs))
	for i, r := range refs {
		names[i] = r.Ref
	}
	rows, err := readRunRows(ctx, tx, env, names)
	if err != nil {
		return true, err
	}
	for _, r := range refs {
		if row := rows[r.Ref]; row != nil && cond.exact.passes(row) {
			st.found = append(st.found, passingRun{row, r.OrderAt})
		}
	}
	if len(refs) == 0 || len(refs) < batch {
		st.more = false
		return true, nil
	}
	last := refs[len(refs)-1]
	c, _ := decodeRunCursor(encodedCursorText(last.OrderAt, last.Ref))
	st.after = &c
	st.more = true
	return len(st.found) >= take || !cond.needsRows(), nil
}

// nextCursorOf is the cursor after the page: past the last run shown, or past the last run read.
func nextCursorOf(st *pageScan, page []passingRun, limit int) *string {
	switch {
	case len(st.found) > limit && len(page) > 0:
		last := page[len(page)-1]
		return encodeRunCursor(last.orderAt, last.row.Ref)
	case st.more && st.after != nil:
		return encodeRunCursor(st.after.Text, st.after.Ref)
	}
	return nil
}

// listRuns is a page of runs, newest first. A filter on the exact status of a run reads runs in rounds until the
// page is full.
func listRuns(ctx context.Context, tx db.TenantTx, env db.Environment, q PipelinesQuery) (PipelineRunPage, error) {
	st := &pageScan{}
	if q.Cursor != "" {
		c, ok := decodeRunCursor(q.Cursor)
		if !ok {
			return PipelineRunPage{}, invalidCursor()
		}
		st.after = &c
	}
	off, err := failedUnmarkedFailed(ctx, tx, env, q)
	if err != nil {
		return PipelineRunPage{}, err
	}
	cond, err := runConditions(q, off)
	if err != nil {
		return PipelineRunPage{}, err
	}
	for range maxListRounds {
		done, err := scanRound(ctx, tx, env, cond, st, q.Limit+1)
		if err != nil {
			return PipelineRunPage{}, err
		}
		if done {
			break
		}
	}
	page := st.found
	if len(page) > q.Limit {
		page = page[:q.Limit]
	}
	instrumented, err := loadInstrumented(ctx, tx, env)
	if err != nil {
		return PipelineRunPage{}, err
	}
	items := make([]PipelineRunSummary, len(page))
	for i, p := range page {
		items[i] = p.row.summary()
	}
	return PipelineRunPage{Items: items, NextCursor: nextCursorOf(st, page, q.Limit), Instrumented: instrumented}, nil
}

// encodedCursorText is a cursor of a position, so that it goes through the same validation as one from a client.
func encodedCursorText(text, ref string) string {
	if s := encodeRunCursor(text, ref); s != nil {
		return *s
	}
	return ""
}

// addToGroups counts a run in each group it belongs to.
func addToGroups(groups map[string]*PipelineRunGroup, r *runRow, groupBy string, loc *time.Location) {
	for _, key := range groupKeys(r, groupBy, loc) {
		g := groups[key]
		if g == nil {
			g = &PipelineRunGroup{Key: key, Label: groupLabel(groupBy, key)}
			groups[key] = g
		}
		g.Runs++
		if r.Status == "failed" {
			g.FailedRuns++
		}
		if r.NotThrough > 0 {
			g.NotThroughRuns++
		}
		if started := textOr(r.StartedISO, ""); started > g.LastStartedAt {
			g.LastStartedAt = started
		}
	}
}

func sortedGroups(groups map[string]*PipelineRunGroup) []PipelineRunGroup {
	ordered := make([]PipelineRunGroup, 0, len(groups))
	for _, g := range groups {
		ordered = append(ordered, *g)
	}
	sort.Slice(ordered, func(i, j int) bool {
		if c := collation.Compare(ordered[i].LastStartedAt, ordered[j].LastStartedAt); c != 0 {
			return c > 0
		}
		return collation.Compare(ordered[i].Key, ordered[j].Key) < 0
	})
	return ordered
}

// groupedRuns are the groups of the runs of the window, and whether more runs than the cap matched.
func groupedRuns(ctx context.Context, tx db.TenantTx, env db.Environment, q PipelinesQuery, groupBy string) (ordered []PipelineRunGroup, truncated bool, err error) {
	off, err := failedUnmarkedFailed(ctx, tx, env, q)
	if err != nil {
		return nil, false, err
	}
	cond, err := runConditions(q, off)
	if err != nil {
		return nil, false, err
	}
	g, err := groupRunsOf(ctx, tx, env, cond, q.TZ, groupBy)
	return g.ordered, g.truncated, err
}

// groupedRead is the runs of a grouped read (newest first), their rows and the groups they fall in.
type groupedRead struct {
	ordered   []PipelineRunGroup
	refs      []runPageEntry
	rows      map[string]*runRow
	truncated bool
}

// groupRunsOf reads the newest runs the conditions select (up to the cap) and groups them.
func groupRunsOf(ctx context.Context, tx db.TenantTx, env db.Environment, cond pipelineConditions, tz, groupBy string) (groupedRead, error) {
	limit := maxGroupRuns + 1
	f := cond.filter
	f.Limit = &limit
	refs, err := loadRunPage(ctx, tx, env, f)
	if err != nil {
		return groupedRead{}, err
	}
	names := make([]string, 0, len(refs))
	for _, r := range refs[:min(len(refs), maxGroupRuns)] {
		names = append(names, r.Ref)
	}
	rows, err := readRunRows(ctx, tx, env, names)
	if err != nil {
		return groupedRead{}, err
	}
	loc, _ := zoneOf(tz)
	if loc == nil {
		loc = time.UTC
	}
	groups := map[string]*PipelineRunGroup{}
	for _, name := range names {
		if r := rows[name]; r != nil && cond.exact.passes(r) {
			addToGroups(groups, r, groupBy, loc)
		}
	}
	return groupedRead{ordered: sortedGroups(groups), refs: refs, rows: rows, truncated: len(refs) > maxGroupRuns}, nil
}

func listRunGroups(ctx context.Context, tx db.TenantTx, env db.Environment, q PipelinesQuery) (PipelineGroupPage, error) {
	ordered, truncated, err := groupedRuns(ctx, tx, env, q, q.GroupBy)
	if err != nil {
		return PipelineGroupPage{}, err
	}
	instrumented, err := loadInstrumented(ctx, tx, env)
	if err != nil {
		return PipelineGroupPage{}, err
	}
	shown := ordered
	if len(shown) > maxRunGroups {
		shown = shown[:maxRunGroups]
	}
	return PipelineGroupPage{Groups: shown, GroupsTruncated: len(ordered) > maxRunGroups || truncated, Instrumented: instrumented}, nil
}

// PipelineRuns is the runs of the environment: the groups when the query groups with no group chosen, else a page.
func (s *Service) PipelineRuns(ctx context.Context, c tenant.Context, environmentID string, q PipelinesQuery) (runs *PipelineRunPage, groups *PipelineGroupPage, err error) {
	err = s.read(ctx, c, environmentID, func(ctx context.Context, tx db.TenantTx, env db.Environment) error {
		if err := tx.SetLocal(ctx, db.JIT(false)); err != nil {
			return err
		}
		if q.GroupBy != "" && q.Group == "" {
			g, err := listRunGroups(ctx, tx, env, q)
			groups = &g
			return err
		}
		r, err := listRuns(ctx, tx, env, q)
		runs = &r
		return err
	})
	return runs, groups, err
}

// PipelineFacets are the names, workers, steps and artifact kinds of the environment.
func (s *Service) PipelineFacets(ctx context.Context, c tenant.Context, environmentID string) (out PipelineFacets, err error) {
	err = s.read(ctx, c, environmentID, func(ctx context.Context, tx db.TenantTx, env db.Environment) error {
		names, workers, steps, kinds, err := loadFacets(ctx, tx, env, maxFacetValues+1)
		if err != nil {
			return err
		}
		cut := func(v []string) []string {
			if len(v) > maxFacetValues {
				return v[:maxFacetValues]
			}
			if v == nil {
				return []string{}
			}
			return v
		}
		out = PipelineFacets{Names: cut(names), Workers: cut(workers), Steps: cut(steps), ArtifactKinds: cut(kinds)}
		for _, v := range [][]string{names, workers, steps, kinds} {
			if len(v) > maxFacetValues {
				out.Truncated = true
			}
		}
		return nil
	})
	return out, err
}
