package analytics

import (
	"context"
	"fmt"
	"slices"
	"sort"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/auth"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/db"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/slicesx"
)

// The data side of health: what the ledger received, the pipeline runs, the artifacts and the chunk writes, over the
// range. A figure whose signal is missing is unavailable with the reason, never 0. Holds no content.

const (
	runPage = 50
	// runDetailCap is the runs with inputs not through whose rows are read to take the union of their inputs.
	runDetailCap = 50
)

// canReadKeys is whether the role may read API keys: only then does the data side say which key was rejected.
func canReadKeys(role string) bool {
	r, ok := auth.ParseRole(role)
	return ok && r.Allows(auth.Permissions{"apiKey": {"read"}})
}

// readHealthData is the data figures that need no stale context (ingestion, pipelines, artifacts and chunks).
func readHealthData(ctx context.Context, tx db.TenantTx, env db.Environment, role string, r Range, days []string) (HealthData, error) {
	var out HealthData
	var err error
	if out.Ingest.Received, err = ingestReceivedFigure(ctx, tx, env, r, days); err != nil {
		return out, err
	}
	if out.Ingest.Rejections, err = rejectionsFigure(ctx, tx, env, canReadKeys(role)); err != nil {
		return out, err
	}
	if out.Pipelines, err = pipelineFigures(ctx, tx, env, r, days); err != nil {
		return out, err
	}
	if out.Artifacts.Created, out.Artifacts.DocumentsUpdated, err = artifactFigures(ctx, tx, env, r, days); err != nil {
		return out, err
	}
	out.Artifacts.Chunks, err = chunkWritesFigure(ctx, tx, env, r)
	return out, err
}

func ingestReceivedFigure(ctx context.Context, tx db.TenantTx, env db.Environment, r Range, days []string) (Figure[IngestReceived], error) {
	byDay, err := loadReceivedDays(ctx, tx, env, r.From, r.To)
	if err != nil {
		return Figure[IngestReceived]{}, err
	}
	ever, err := loadIngestEver(ctx, tx, env)
	if err != nil {
		return Figure[IngestReceived]{}, err
	}
	if !ever {
		return unavailable[IngestReceived](noteNothingReceived, nil, nil), nil
	}
	out := IngestReceived{}
	for _, d := range byDay {
		out.Spans += d.spans
		out.Traces += d.traces
	}
	out.ByDay = slicesx.ByKey(days, byDay, func(day string, row **receivedDay) ReceivedDay {
		if row == nil {
			return ReceivedDay{Day: day}
		}
		return ReceivedDay{Day: day, Spans: (*row).spans, Traces: (*row).traces}
	})
	return available(out), nil
}

func rejectionsFigure(ctx context.Context, tx db.TenantTx, env db.Environment, canRead bool) (Figure[[]KeyLastRejection], error) {
	if !canRead {
		return unavailable[[]KeyLastRejection]("Your role cannot read API keys", nil, nil), nil
	}
	rows, err := loadKeyRejections(ctx, tx, env)
	if err != nil {
		return Figure[[]KeyLastRejection]{}, err
	}
	return available(rows), nil
}

// pagedRuns is the newest runs of the range (optionally of one status), paged up to the sample cap. When the cap cuts
// the list, next is the position it stopped at, else nil.
func pagedRuns(ctx context.Context, tx db.TenantTx, env db.Environment, r Range, status string) (items []PipelineRunSummary, next *string, err error) {
	// Without a status the list has no exact filter to read in rounds: the sample is one page. The internal page
	// exceeds the public API cap of 50 on purpose: this is not an endpoint.
	size := runPage
	if status == "" {
		size = runSample
	}
	cursor := ""
	for {
		page, err := listRuns(ctx, tx, env, PipelinesQuery{Range: r, Status: status, Limit: size, Cursor: cursor})
		if err != nil {
			return nil, nil, err
		}
		items = append(items, page.Items...)
		if page.NextCursor == nil || len(items) >= runSample {
			return items, page.NextCursor, nil
		}
		cursor = *page.NextCursor
	}
}

func startsIn(iso string, r Range) bool {
	t := parseISO(iso)
	return !t.Before(r.From) && t.Before(r.To)
}

// notThroughInputs is the distinct inputs not through across the sample: the union of the keys the run details list.
// Only the run rows of the sampled runs are read, in one call: nothing else of a run detail says anything of them.
func notThroughInputs(ctx context.Context, tx db.TenantTx, env db.Environment, sample []PipelineRunSummary) (inputs int, listCut bool, err error) {
	var refs []string
	for _, r := range sample {
		if r.NotThrough > 0 {
			refs = append(refs, r.Ref)
		}
	}
	listCut = len(refs) > runDetailCap
	refs = refs[:min(len(refs), runDetailCap)]
	rows, err := readRunRows(ctx, tx, env, refs)
	if err != nil {
		return 0, false, err
	}
	keys := map[string]bool{}
	for _, ref := range refs {
		if run := rows[ref]; run != nil && collectNotThrough(run, keys) {
			listCut = true
		}
	}
	return len(keys), listCut, nil
}

// collectNotThrough adds to keys the inputs not through that the detail of a run lists: those of its first maxRunSteps
// steps, at most maxStepNotThrough per step. True when a step lists fewer than it counts.
func collectNotThrough(run *runRow, keys map[string]bool) (cut bool) {
	for _, step := range run.Steps[:min(len(run.Steps), maxRunSteps)] {
		missing := run.NotThroughBy[step.ID]
		cut = cut || len(missing) > maxStepNotThrough
		for _, n := range missing[:min(len(missing), maxStepNotThrough)] {
			keys[n.itemKey()] = true
		}
	}
	return cut
}

// durationFigure is the duration of the closed runs of the sample, partial when it is a sample of the range.
func durationFigure(sample []PipelineRunSummary, sampleNote string, sampled bool) Figure[RunDuration] {
	var closed []float64
	for _, r := range sample {
		if r.Open || r.EndedAt == nil {
			continue
		}
		closed = append(closed, float64(parseISO(*r.EndedAt).Sub(parseISO(r.StartedAt)).Milliseconds()))
	}
	if len(closed) == 0 {
		return unavailable[RunDuration]("No finished run started in this range", nil, nil)
	}
	sort.Float64s(closed)
	measured := RunDuration{P50Ms: percentile(closed, 0.5), P95Ms: percentile(closed, 0.95), Runs: len(closed)}
	if sampled {
		return partial(measured, sampleNote, nil, nil)
	}
	return available(measured)
}

func notThroughFigure(total, inputs int, sampled, listCut bool, sampleNote string) Figure[int] {
	if total == 0 {
		return unavailable[int]("No run started in this range", nil, nil)
	}
	if !sampled && !listCut {
		return available(inputs)
	}
	note := sampleNote
	if !sampled {
		note = fmt.Sprintf("Read from the runs with inputs not through, at most %d of them and %d inputs per step.", runDetailCap, maxStepNotThrough)
	}
	return partial(inputs, note, nil, nil)
}

// lastRunsOf is the newest run of each of the first pipelines (the groups by name, newest group first), and how many
// groups there are (at most maxRunGroups). The groups are made of the names of the newest maxGroupRuns runs; only the
// runs shown are read in full, with their errors looked for in the traces of all those runs: no read per group.
func lastRunsOf(ctx context.Context, tx db.TenantTx, env db.Environment) (runs []PipelineLastRun, groups int, err error) {
	shown, among, groups, err := lastRunRefs(ctx, tx, env)
	if err != nil {
		return nil, 0, err
	}
	rows, err := readRunRowsAmong(ctx, tx, env, shown, among)
	if err != nil {
		return nil, 0, err
	}
	for _, ref := range shown {
		if row := rows[ref]; row != nil {
			runs = append(runs, lastRunOf(row.summary()))
		}
	}
	return runs, groups, nil
}

// lastRunRefs are the runs lastRunsOf shows, in the order of their groups, the runs the groups are made of, and the
// count of groups.
func lastRunRefs(ctx context.Context, tx db.TenantTx, env db.Environment) (shown, among []string, groups int, err error) {
	limit := maxGroupRuns
	page, err := loadRunPage(ctx, tx, env, runPageFilter{Limit: &limit})
	if err != nil {
		return nil, nil, 0, err
	}
	refs := slicesx.Map(page, func(r runPageEntry) string { return r.Ref })
	heads, err := loadRunHeads(ctx, tx, env, refs)
	if err != nil {
		return nil, nil, 0, err
	}
	byName := map[string]*PipelineRunGroup{}
	for _, ref := range refs {
		if h, ok := heads[ref]; ok {
			among = append(among, ref)
			addToGroups(byName, &runRow{Name: &h.Name, StartedISO: &h.StartedISO}, "name", time.UTC)
		}
	}
	ordered := sortedGroups(byName)
	for _, group := range ordered[:min(len(ordered), maxLastRuns)] {
		// The page is newest first: the first run of the name is its last one.
		at := slices.IndexFunc(refs, func(ref string) bool {
			h, ok := heads[ref]
			return ok && h.Name == group.Key
		})
		shown = append(shown, refs[at])
	}
	return shown, among, min(len(ordered), maxRunGroups), nil
}

func lastRunOf(s PipelineRunSummary) PipelineLastRun {
	status := "ok"
	if s.Status == "failed" {
		status = "failed"
	} else if s.Open {
		status = "open"
	}
	return PipelineLastRun{Name: s.Name, RunRef: s.Ref, StepNames: s.StepNames, StepNameCount: s.StepNameCount, StartedAt: s.StartedAt, Status: status}
}

// readFailedRuns is the start of the failed runs that started in the range, from the newest ones up to the sample cap.
func readFailedRuns(ctx context.Context, tx db.TenantTx, env db.Environment, r Range) (failedRunStarts, error) {
	list, next, err := pagedRuns(ctx, tx, env, r, "failed")
	if err != nil {
		return failedRunStarts{}, err
	}
	out := failedRunStarts{cut: next != nil}
	for _, run := range list {
		if startsIn(run.StartedAt, r) {
			out.starts = append(out.starts, parseISO(run.StartedAt))
		}
	}
	// The runs not read are at or before this position in the list order (the first start inside the range), and no run
	// starts after its position there.
	if next != nil {
		at, ok := decodeRunCursor(*next)
		if !ok {
			return failedRunStarts{}, invalidCursor()
		}
		out.coveredAfter = at.At
	}
	return out, nil
}

// sampleRuns is the newest runs that started in the range, and the failed ones.
func sampleRuns(ctx context.Context, tx db.TenantTx, env db.Environment, r Range) (sample []PipelineRunSummary, failed failedRunStarts, err error) {
	all, _, err := pagedRuns(ctx, tx, env, r, "")
	if err != nil {
		return nil, failedRunStarts{}, err
	}
	if failed, err = readFailedRuns(ctx, tx, env, r); err != nil {
		return nil, failedRunStarts{}, err
	}
	for _, run := range all {
		if startsIn(run.StartedAt, r) {
			sample = append(sample, run)
		}
	}
	return sample, failed, nil
}

// pipelineFigures is the pipeline figures of the range, from the run readers of the pipelines page.
func pipelineFigures(ctx context.Context, tx db.TenantTx, env db.Environment, r Range, days []string) (HealthPipelines, error) {
	instrumented, err := loadInstrumented(ctx, tx, env)
	if err != nil {
		return HealthPipelines{}, err
	}
	if !instrumented {
		docs := signalGuidePath(SignalIndexWrites)
		return HealthPipelines{
			Runs: unavailable[PipelineRunCounts](noteNoPipelineSteps, new(pipelineStepsUnlock), docs), FailedRuns: unavailable[Ratio](noteNoPipelineSteps, new(pipelineStepsUnlock), docs),
			NotThrough: unavailable[int](noteNoPipelineSteps, new(pipelineStepsUnlock), docs), Duration: unavailable[RunDuration](noteNoPipelineSteps, new(pipelineStepsUnlock), docs),
			LastRuns: unavailable[LastRuns](noteNoPipelineSteps, new(pipelineStepsUnlock), docs),
		}, nil
	}
	counts, _, err := loadRunCounts(ctx, tx, env, r.From, r.To)
	if err != nil {
		return HealthPipelines{}, err
	}
	total := totalRuns(counts)
	sample, failed, err := sampleRuns(ctx, tx, env, r)
	if err != nil {
		return HealthPipelines{}, err
	}
	sampled := len(sample) < total
	sampleNote := fmt.Sprintf("Read from %d of the %d runs of the range (the newest).", len(sample), total)
	inputs, listCut, err := notThroughInputs(ctx, tx, env, sample)
	if err != nil {
		return HealthPipelines{}, err
	}
	lastRuns, groups, err := lastRunsOf(ctx, tx, env)
	if err != nil {
		return HealthPipelines{}, err
	}
	if lastRuns == nil {
		lastRuns = []PipelineLastRun{}
	}
	byDay := slicesx.ByKey(days, counts, func(day string, n *int) RunsDay {
		if n == nil {
			return RunsDay{Day: day}
		}
		return RunsDay{Day: day, Runs: *n}
	})
	return HealthPipelines{
		Runs:       available(PipelineRunCounts{Total: total, ByDay: byDay}),
		FailedRuns: failedRunsFigure(len(failed.starts), total, failed.cut),
		NotThrough: notThroughFigure(total, inputs, sampled, listCut, sampleNote),
		Duration:   durationFigure(sample, sampleNote, sampled),
		LastRuns:   available(LastRuns{Runs: lastRuns, More: max(0, groups-len(lastRuns))}),
	}, nil
}

// sumBy adds the counts of the rows under a key.
func sumBy(rows []kindDay, key func(kindDay) string) map[string]int {
	out := map[string]int{}
	for _, r := range rows {
		out[key(r)] += r.N
	}
	return out
}

// artifactFigures is the artifacts and versions first seen in the range, per kind and per day, and the documents that
// got a version after their first one.
func artifactFigures(ctx context.Context, tx db.TenantTx, env db.Environment, r Range, days []string) (Figure[ArtifactsCreated], Figure[int], error) {
	none := Figure[ArtifactsCreated]{}
	found, documents, err := loadArtifactsDeclared(ctx, tx, env)
	if err != nil {
		return none, Figure[int]{}, err
	}
	artifacts, err := loadArtifactsFirstSeen(ctx, tx, env, r.From, r.To)
	if err != nil {
		return none, Figure[int]{}, err
	}
	versions, updated, err := loadVersionsFirstSeen(ctx, tx, env, r.From, r.To)
	if err != nil {
		return none, Figure[int]{}, err
	}
	docsUpdated := unavailable[int]("No document was declared in this environment",
		new("Pipeline steps that declare documents (kind document)"), signalGuidePath(SignalIndexWrites))
	if documents {
		docsUpdated = available(len(updated))
	}
	if !found {
		return unavailable[ArtifactsCreated]("No artifact was declared in this environment",
			new("Pipeline steps or data.write spans that declare documents, chunks or records"), signalGuidePath(SignalIndexWrites)), docsUpdated, nil
	}
	kind := func(k kindDay) string { return k.Kind }
	day := func(k kindDay) string { return k.Day }
	aKind, vKind := sumBy(artifacts, kind), sumBy(versions, kind)
	aDay, vDay := sumBy(artifacts, day), sumBy(versions, day)
	kinds := map[string]bool{}
	for k := range aKind {
		kinds[k] = true
	}
	for k := range vKind {
		kinds[k] = true
	}
	sorted := make([]string, 0, len(kinds))
	for k := range kinds {
		sorted = append(sorted, k)
	}
	sort.Strings(sorted)
	out := ArtifactsCreated{ByKind: []ArtifactKindCount{}}
	for _, k := range sorted {
		out.ByKind = append(out.ByKind, ArtifactKindCount{Kind: k, Artifacts: aKind[k], Versions: vKind[k]})
	}
	for _, d := range days {
		out.ByDay = append(out.ByDay, ArtifactsDay{Day: d, Artifacts: aDay[d], Versions: vDay[d]})
	}
	return available(out), docsUpdated, nil
}

// chunkWritesFigure is the chunk writes and deletes of the index events received in the range.
func chunkWritesFigure(ctx context.Context, tx db.TenantTx, env db.Environment, r Range) (Figure[ChunkWrites], error) {
	writes, found, err := loadChunkWrites(ctx, tx, env, r.From, r.To)
	if err != nil {
		return Figure[ChunkWrites]{}, err
	}
	if found {
		return available(writes), nil
	}
	// No event in the range: tell "nothing in the range" from "nothing ever".
	ever, err := loadChunkWritesEver(ctx, tx, env)
	if err != nil {
		return Figure[ChunkWrites]{}, err
	}
	if ever {
		return available(ChunkWrites{}), nil
	}
	return unavailable[ChunkWrites]("No index write was seen in this environment", new(indexWritesUnlock), signalGuidePath(SignalIndexWrites)), nil
}

// turnDays are the UTC days of the turns sparkline, oldest first, ending at the last instant of the range.
func turnDays(to time.Time) (days []string, first, end time.Time) {
	last := dayStart(to.Add(-time.Millisecond))
	first = last.Add(-(turnsSparkDays - 1) * dayDuration)
	for i := range turnsSparkDays {
		days = append(days, first.Add(time.Duration(i)*dayDuration).Format("2006-01-02"))
	}
	return days, first, last.Add(dayDuration)
}
