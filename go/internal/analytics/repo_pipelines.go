package analytics

import (
	"context"
	"fmt"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/db"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/semconv"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/trace"
)

// The reads of the pipeline readers: carriers of the runs, their artifacts, the run marks of the traces. Each read is
// pinned by the chain key and narrowed by what the caller already has (a page of runs, the traces of those runs).

// maxTracesPerLoad is the most traces one trace-label load reads: the callers narrow to a page first.
const maxTracesPerLoad = 100

// stepRow is a latest span version as the lineage readers need it.
type stepRow struct {
	ID                int64   `json:"id"`
	TraceID           string  `json:"trace_id"`
	SpanID            string  `json:"span_id"`
	SpanRef           string  `json:"span_ref"`
	TraceRef          string  `json:"trace_ref"`
	ParentSpanID      *string `json:"parent_span_id"`
	Name              string  `json:"name"`
	ServiceName       *string `json:"service_name"`
	Status            string  `json:"status"`
	StepName          string  `json:"step_name"`
	StepAttempt       *int    `json:"step_attempt"`
	StepKind          *string `json:"step_kind"`
	StepDerivation    *string `json:"step_derivation"`
	PipelineRef       *string `json:"pipeline_ref"`
	PipelineName      *string `json:"pipeline_name"`
	PipelineParentRef *string `json:"pipeline_parent_ref"`
	StartedText       *string `json:"started_text"`
	EndedText         *string `json:"ended_text"`
	StartedISO        *string `json:"started_iso"`
	EndedISO          *string `json:"ended_iso"`
	StepSourceID      *string `json:"step_source_id"`
	StepVersionLabel  *string `json:"step_version_label"`
	StepVersionHash   *string `json:"step_version_hash"`
	StepChunkerVer    *string `json:"step_chunker_version"`
	StepEmbedModel    *string `json:"step_embed_model"`
	StepIDMode        *string `json:"step_id_mode"`
	IsStep            bool    `json:"is_step"`
}

func (r stepRow) lineage() lineageStep {
	return lineageStep{RowID: r.ID, TraceID: r.TraceID, SpanID: r.SpanID, Name: r.Name, StepName: r.StepName,
		Failed: r.Status == "error", Attempt: r.StepAttempt, StartedAt: r.StartedText, EndedAt: r.EndedText,
		Derivation: r.StepDerivation, Kind: r.StepKind, PipelineRef: r.PipelineRef}
}

func loadStepRowsOfRuns(ctx context.Context, tx db.TenantTx, env db.Environment, runs []string) ([]stepRow, error) {
	bodies, err := New(db.Q(tx)).StepRowsOfRuns(ctx, StepRowsOfRunsParams{
		TenantID: env.TenantID, ProjectID: env.ProjectID, EnvironmentID: env.EnvironmentID, Runs: runs, ReceivedFloor: env.ReceivedFrom(),
	})
	if err != nil {
		return nil, fmt.Errorf("step rows of runs: %w", err)
	}
	return decodeBodies[stepRow](bodies, "step rows")
}

func loadUnmarkedUnits(ctx context.Context, tx db.TenantTx, env db.Environment, runs []string) ([]stepRow, error) {
	bodies, err := New(db.Q(tx)).StepRowsUnmarkedOfRuns(ctx, StepRowsUnmarkedOfRunsParams{
		TenantID: env.TenantID, ProjectID: env.ProjectID, EnvironmentID: env.EnvironmentID, Runs: runs,
	})
	if err != nil {
		return nil, fmt.Errorf("unmarked units: %w", err)
	}
	return decodeBodies[stepRow](bodies, "unmarked units")
}

func loadStepRowsOfSpans(ctx context.Context, tx db.TenantTx, env db.Environment, traceIDs, spanIDs []string) ([]stepRow, error) {
	bodies, err := New(db.Q(tx)).StepRowsOfSpans(ctx, StepRowsOfSpansParams{
		TenantID: env.TenantID, ProjectID: env.ProjectID, EnvironmentID: env.EnvironmentID, TraceIds: traceIDs, SpanIds: spanIDs,
	})
	if err != nil {
		return nil, fmt.Errorf("step rows of spans: %w", err)
	}
	return decodeBodies[stepRow](bodies, "step rows of spans")
}

// loadStepUnits are the steps and lineage spans of the traces of the runs and of the given traces.
func loadStepUnits(ctx context.Context, tx db.TenantTx, env db.Environment, runs, traceIDs []string) ([]stepRow, error) {
	bodies, err := New(db.Q(tx)).StepUnitsInScope(ctx, StepUnitsInScopeParams{
		TenantID: env.TenantID, ProjectID: env.ProjectID, EnvironmentID: env.EnvironmentID,
		HasRuns: len(runs) > 0, Runs: runs, TraceIds: traceIDs,
	})
	if err != nil {
		return nil, fmt.Errorf("step units: %w", err)
	}
	return decodeBodies[stepRow](bodies, "step units")
}

// loadStepArtifacts are the artifacts named by the span rows, by row id: one read of each child table.
func loadStepArtifacts(ctx context.Context, tx db.TenantTx, env db.Environment, rowIDs []int64) (map[int64]*stepArtifacts, error) {
	out := map[int64]*stepArtifacts{}
	if len(rowIDs) == 0 {
		return out, nil
	}
	q := New(db.Q(tx))
	refs, err := q.StepArtifactRefs(ctx, StepArtifactRefsParams{TenantID: env.TenantID, ProjectID: env.ProjectID, EnvironmentID: env.EnvironmentID, SpanIds: rowIDs})
	if err != nil {
		return nil, fmt.Errorf("step artifact refs: %w", err)
	}
	pairs, err := q.StepArtifactPairs(ctx, StepArtifactPairsParams{TenantID: env.TenantID, ProjectID: env.ProjectID, EnvironmentID: env.EnvironmentID, SpanIds: rowIDs})
	if err != nil {
		return nil, fmt.Errorf("step artifact pairs: %w", err)
	}
	of := func(id int64) *stepArtifacts {
		a := out[id]
		if a == nil {
			a = &stepArtifacts{}
			out[id] = a
		}
		return a
	}
	for _, r := range refs {
		a := of(r.SpanID)
		item := stepArtifact{Position: int(r.Position), versionRef: versionRef{
			Kind: r.ArtifactKind, Ref: r.ArtifactRef, VersionKey: versionKeyOf(r.VersionLabel, r.VersionHash), VersionLabel: r.VersionLabel}}
		switch r.Direction {
		case "input":
			a.Inputs = append(a.Inputs, item)
		case "output":
			a.Outputs = append(a.Outputs, item)
		default:
			a.Documents = append(a.Documents, item)
		}
	}
	for _, p := range pairs {
		a := of(p.SpanID)
		a.Pairs = append(a.Pairs, artifactPair{int(p.InputPosition), int(p.OutputPosition)})
	}
	return out, nil
}

func loadTracesOfRuns(ctx context.Context, tx db.TenantTx, env db.Environment, runs []string) ([]string, error) {
	ids, err := New(db.Q(tx)).PipelineTracesOfRuns(ctx, PipelineTracesOfRunsParams{
		TenantID: env.TenantID, ProjectID: env.ProjectID, EnvironmentID: env.EnvironmentID, Runs: runs,
	})
	if err != nil {
		return nil, fmt.Errorf("traces of runs: %w", err)
	}
	return ids, nil
}

// traceSpanRow is a row of the labelling read.
type traceSpanRow struct {
	TraceID         string  `json:"trace_id"`
	SpanID          string  `json:"span_id"`
	ParentSpanID    *string `json:"parent_span_id"`
	StartedAt       *string `json:"started_at"`
	EndedAt         *string `json:"ended_at"`
	Status          string  `json:"status"`
	ConversationKey *string `json:"conversation_key"`
	EndUserRef      *string `json:"end_user_ref"`
	PipelineRef     *string `json:"pipeline_ref"`
	StepName        *string `json:"step_name"`
	TurnKind        *string `json:"turn_kind"`
	ToolKind        *string `json:"tool_kind"`
	AgentName       *string `json:"agent_name"`
	AgentKey        *string `json:"agent_key"`
	LlmOperation    *string `json:"llm_operation"`
}

// labeledTrace is a trace with its latest span versions and the labels the per-trace rules give them.
type labeledTrace struct {
	TraceID string
	Spans   []trace.LabelSpan
	Labels  trace.Labels
}

// loadLabeledTraces reads the spans of the traces (in batches) and labels each one; a trace with no span is absent.
func loadLabeledTraces(ctx context.Context, tx db.TenantTx, env db.Environment, traceIDs []string) (map[string]*labeledTrace, error) {
	out := map[string]*labeledTrace{}
	for i := 0; i < len(traceIDs); i += maxTracesPerLoad {
		end := min(i+maxTracesPerLoad, len(traceIDs))
		bodies, err := New(db.Q(tx)).TraceSpansForLabel(ctx, TraceSpansForLabelParams{
			TenantID: env.TenantID, ProjectID: env.ProjectID, EnvironmentID: env.EnvironmentID, TraceIds: traceIDs[i:end],
		})
		if err != nil {
			return nil, fmt.Errorf("trace spans: %w", err)
		}
		rows, err := decodeBodies[traceSpanRow](bodies, "trace spans")
		if err != nil {
			return nil, err
		}
		spans := map[string][]trace.LabelSpan{}
		var order []string
		for _, r := range rows {
			if _, ok := spans[r.TraceID]; !ok {
				order = append(order, r.TraceID)
			}
			spans[r.TraceID] = append(spans[r.TraceID], trace.LabelSpan{
				TraceID: r.TraceID, SpanID: r.SpanID, ParentSpanID: r.ParentSpanID, StartedAt: timeOf(r.StartedAt), EndedAt: timeOf(r.EndedAt), Status: r.Status,
				ConversationKey: r.ConversationKey, EndUserRef: r.EndUserRef, PipelineRef: r.PipelineRef, StepName: r.StepName,
				TurnKind: r.TurnKind, ToolKind: r.ToolKind, AgentName: r.AgentName, AgentKey: r.AgentKey, LlmOperation: r.LlmOperation})
		}
		for _, id := range order {
			out[id] = &labeledTrace{TraceID: id, Spans: spans[id], Labels: trace.LabelTrace(spans[id])}
		}
	}
	return out, nil
}

// runOfSpan is the run of a span of one trace: its own mark, else the one the labeller gives it; nil when none.
type runOfSpan func(spanID string) *string

// loadRunOfSpans is the run of each span of the traces, by trace. A trace with one run value is that run for all its
// spans; a trace with several is labelled; one with none has no run.
func loadRunOfSpans(ctx context.Context, tx db.TenantTx, env db.Environment, traceIDs []string) (map[string]runOfSpan, error) {
	out := map[string]runOfSpan{}
	seen := map[string]bool{}
	var unique []string
	for _, id := range traceIDs {
		if !seen[id] {
			seen[id] = true
			unique = append(unique, id)
		}
	}
	if len(unique) == 0 {
		return out, nil
	}
	rows, err := New(db.Q(tx)).PipelineRunOfTraces(ctx, PipelineRunOfTracesParams{
		TenantID: env.TenantID, ProjectID: env.ProjectID, EnvironmentID: env.EnvironmentID, TraceIds: unique,
	})
	if err != nil {
		return nil, fmt.Errorf("run of traces: %w", err)
	}
	marked := map[string]bool{}
	var many []string
	for _, r := range rows {
		marked[r.TraceID] = true
		if len(r.Refs) == 1 {
			ref := r.Refs[0]
			out[r.TraceID] = func(string) *string { return &ref }
		} else {
			many = append(many, r.TraceID)
		}
	}
	for _, id := range unique {
		if !marked[id] {
			out[id] = func(string) *string { return nil }
		}
	}
	labeled, err := loadLabeledTraces(ctx, tx, env, many)
	if err != nil {
		return nil, err
	}
	for id, t := range labeled {
		labels := t.Labels
		out[id] = func(spanID string) *string { return labels.Spans[spanID].Run.Value }
	}
	return out, nil
}

// withRun gives each row with no run mark the run its trace gives it.
func withRun(rows []stepRow, ofRun map[string]runOfSpan) []stepRow {
	out := make([]stepRow, len(rows))
	for i, r := range rows {
		if r.PipelineRef == nil {
			if f := ofRun[r.TraceID]; f != nil {
				r.PipelineRef = f(r.SpanID)
			}
		}
		out[i] = r
	}
	return out
}

// runError is an error raised in a run outside any step.
type runError struct {
	Type    *string
	Message *string
	Time    *string
	TraceID string
	SpanID  string
}

type runErrorRow struct {
	Run     string  `json:"run"`
	Type    *string `json:"type"`
	Message *string `json:"message"`
	Time    *string `json:"time"`
	TraceID string  `json:"trace_id"`
	SpanID  string  `json:"span_id"`
}

// loadRunErrors are the run-level errors of the runs, by run.
func loadRunErrors(ctx context.Context, tx db.TenantTx, env db.Environment, runs []string) (map[string][]runError, error) {
	out := map[string][]runError{}
	if len(runs) == 0 {
		return out, nil
	}
	traces, err := loadTracesOfRuns(ctx, tx, env, runs)
	if err != nil || len(traces) == 0 {
		return out, err
	}
	bodies, err := New(db.Q(tx)).PipelineRunErrors(ctx, PipelineRunErrorsParams{
		TenantID: env.TenantID, ProjectID: env.ProjectID, EnvironmentID: env.EnvironmentID,
		TraceIds: traces, RunAttribute: semconv.PipelineID, Runs: runs,
	})
	if err != nil {
		return nil, fmt.Errorf("run errors: %w", err)
	}
	rows, err := decodeBodies[runErrorRow](bodies, "run errors")
	if err != nil {
		return nil, err
	}
	for _, r := range rows {
		out[r.Run] = append(out[r.Run], runError{r.Type, r.Message, r.Time, r.TraceID, r.SpanID})
	}
	return out, nil
}

func loadRunNames(ctx context.Context, tx db.TenantTx, env db.Environment, runs []string) (map[string]string, error) {
	out := map[string]string{}
	if len(runs) == 0 {
		return out, nil
	}
	rows, err := New(db.Q(tx)).PipelineRunNames(ctx, PipelineRunNamesParams{
		TenantID: env.TenantID, ProjectID: env.ProjectID, EnvironmentID: env.EnvironmentID, Runs: runs,
	})
	if err != nil {
		return nil, fmt.Errorf("run names: %w", err)
	}
	for _, r := range rows {
		out[r.PipelineRef] = r.Name
	}
	return out, nil
}

// loadRunChildren are the child runs of the parents that are not in exclude, oldest first.
func loadRunChildren(ctx context.Context, tx db.TenantTx, env db.Environment, parents, exclude []string, limit int) ([]string, error) {
	refs, err := New(db.Q(tx)).PipelineRunChildren(ctx, PipelineRunChildrenParams{
		TenantID: env.TenantID, ProjectID: env.ProjectID, EnvironmentID: env.EnvironmentID,
		Parents: parents, Exclude: exclude, RowLimit: int64(limit),
	})
	if err != nil {
		return nil, fmt.Errorf("run children: %w", err)
	}
	return refs, nil
}

func loadRunKnown(ctx context.Context, tx db.TenantTx, env db.Environment, run string) (bool, error) {
	known, err := New(db.Q(tx)).PipelineRunKnown(ctx, PipelineRunKnownParams{
		TenantID: env.TenantID, ProjectID: env.ProjectID, EnvironmentID: env.EnvironmentID, RunRef: run,
	})
	if err != nil {
		return false, fmt.Errorf("run known: %w", err)
	}
	return known, nil
}

func loadInstrumented(ctx context.Context, tx db.TenantTx, env db.Environment) (bool, error) {
	found, err := New(db.Q(tx)).PipelineInstrumented(ctx, PipelineInstrumentedParams{
		TenantID: env.TenantID, ProjectID: env.ProjectID, EnvironmentID: env.EnvironmentID, ReceivedFloor: env.ReceivedFrom(),
	})
	if err != nil {
		return false, fmt.Errorf("instrumented: %w", err)
	}
	return found, nil
}

// runPageFilter is the filters of a page of runs that SQL can decide.
type runPageFilter struct {
	From, To                  *time.Time
	ArtifactKind, ArtifactRef *string
	Name, QLike, Worker, Step *string
	GroupName, GroupWorker    *string
	DayFrom, DayTo            *time.Time
	WantFailed                bool
	OffCarrier                []string
	After                     *runCursor
	Limit                     *int
}

// runPageEntry is a run of a page with its order key.
type runPageEntry struct {
	Ref     string
	OrderAt string
}

func loadRunPage(ctx context.Context, tx db.TenantTx, env db.Environment, f runPageFilter) ([]runPageEntry, error) {
	p := runPageParams(f, env)
	rows, err := New(db.Q(tx)).PipelineRunPage(ctx, p)
	if err != nil {
		return nil, fmt.Errorf("run page: %w", err)
	}
	out := make([]runPageEntry, len(rows))
	for i, r := range rows {
		out[i] = runPageEntry{r.PipelineRef, r.OrderAt}
	}
	return out, nil
}

// runPageParams maps the filter to the parameters of the page query.
func runPageParams(f runPageFilter, env db.Environment) PipelineRunPageParams {
	p := PipelineRunPageParams{
		TenantID: env.TenantID, ProjectID: env.ProjectID, EnvironmentID: env.EnvironmentID, ReceivedFloor: env.ReceivedFrom(),
		WindowFrom: f.From, WindowTo: f.To, ArtifactKind: f.ArtifactKind, ArtifactRef: f.ArtifactRef, Name: f.Name, QLike: f.QLike,
		Worker: f.Worker, Step: f.Step, GroupName: f.GroupName, GroupWorker: f.GroupWorker, DayFrom: f.DayFrom, DayTo: f.DayTo,
		WantFailed: f.WantFailed, OffCarrier: f.OffCarrier,
	}
	if p.OffCarrier == nil {
		p.OffCarrier = []string{}
	}
	if f.After != nil {
		p.HasAfter, p.AfterAt, p.AfterRef = true, f.After.At, f.After.Ref
	}
	if f.Limit != nil {
		l := int64(*f.Limit)
		p.RowLimit = &l
	}
	return p
}

// loadFailedOffCarrier are the runs that may fail without a failed carrier: failed unmarked lineage spans in the
// window, and run-level error events.
func loadFailedOffCarrier(ctx context.Context, tx db.TenantTx, env db.Environment, from, to *time.Time) ([]string, error) {
	q := New(db.Q(tx))
	marked, err := q.PipelineOffCarrierFailed(ctx, PipelineOffCarrierFailedParams{
		TenantID: env.TenantID, ProjectID: env.ProjectID, EnvironmentID: env.EnvironmentID, ReceivedFloor: env.ReceivedFrom(), WindowFrom: from, WindowTo: to,
	})
	if err != nil {
		return nil, fmt.Errorf("off carrier failed: %w", err)
	}
	events, err := q.PipelineRunsWithErrorEvents(ctx, PipelineRunsWithErrorEventsParams{
		TenantID: env.TenantID, ProjectID: env.ProjectID, EnvironmentID: env.EnvironmentID, ReceivedFloor: env.ReceivedFrom(),
		RunAttribute: semconv.PipelineID, WindowFrom: from, WindowTo: to,
	})
	if err != nil {
		return nil, fmt.Errorf("runs with error events: %w", err)
	}
	seen := map[string]bool{}
	var out []string
	for _, r := range append(marked, events...) {
		if !seen[r] {
			seen[r] = true
			out = append(out, r)
		}
	}
	return out, nil
}

// loadFacets are the distinct values the filter pickers offer, one past the cap.
func loadFacets(ctx context.Context, tx db.TenantTx, env db.Environment, limit int) (names, workers, steps, kinds []string, err error) {
	q := New(db.Q(tx))
	lim := int64(limit)
	if names, err = q.PipelineFacetNames(ctx, PipelineFacetNamesParams{TenantID: env.TenantID, ProjectID: env.ProjectID, EnvironmentID: env.EnvironmentID, RowLimit: lim}); err != nil {
		return nil, nil, nil, nil, fmt.Errorf("facet names: %w", err)
	}
	if workers, err = q.PipelineFacetWorkers(ctx, PipelineFacetWorkersParams{TenantID: env.TenantID, ProjectID: env.ProjectID, EnvironmentID: env.EnvironmentID, RowLimit: lim}); err != nil {
		return nil, nil, nil, nil, fmt.Errorf("facet workers: %w", err)
	}
	if steps, err = q.PipelineFacetSteps(ctx, PipelineFacetStepsParams{TenantID: env.TenantID, ProjectID: env.ProjectID, EnvironmentID: env.EnvironmentID, RowLimit: lim}); err != nil {
		return nil, nil, nil, nil, fmt.Errorf("facet steps: %w", err)
	}
	if kinds, err = q.PipelineFacetKinds(ctx, PipelineFacetKindsParams{TenantID: env.TenantID, ProjectID: env.ProjectID, EnvironmentID: env.EnvironmentID, RowLimit: lim}); err != nil {
		return nil, nil, nil, nil, fmt.Errorf("facet kinds: %w", err)
	}
	return names, workers, steps, kinds, nil
}

// timeOf reads an ISO 8601 UTC text; nil when absent or malformed.
func timeOf(text *string) *time.Time {
	if text == nil {
		return nil
	}
	t, err := time.Parse(time.RFC3339Nano, *text)
	if err != nil {
		return nil
	}
	return &t
}
