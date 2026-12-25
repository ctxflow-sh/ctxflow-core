package analytics

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/collation"
)

// The data side of the load of an environment: the spans received with their ingest lag, and the pipeline runs with
// their steps.

// maxLoadSteps is the most step rows a read lists.
const maxLoadSteps = 100

const (
	// runSample is the newest runs of a range that are read: for the failed ones, the duration and the inputs not through.
	runSample = 500

	noteNothingReceived = "No span was received in this environment"
	noteNoPipelineSteps = "No pipeline step was received in this environment"
	pipelineStepsUnlock = "Pipeline steps: ctxflow.step.name on the ingestion spans (the ctxflow SDK sends them)"

	noteNoSpansInRange = "No span was received in this range"
	noteNoStepsInRange = "No step of a run that started in this range was received"
)

// ingestReading is the spans of one day received, or of the whole range (isTotal), with the ones that have no lag.
type ingestReading struct {
	isTotal         bool
	day             string
	spans           int
	noEnd, endsLate int
	lag             latencyReading
}

// IngestDayLoad is the spans received on one UTC day.
type IngestDayLoad struct {
	Day   string
	Spans int
	Lag   *Latency
}

// IngestLoad is the spans received in a range, re-sent ones included, and their ingest lag.
type IngestLoad struct {
	Spans Figure[int]
	Lag   Figure[Latency]
	Days  []IngestDayLoad
}

// unmeasuredSpans says why spans have no lag.
func unmeasuredSpans(r ingestReading) string {
	return fmt.Sprintf("%d with no end time and %d that end after they were received", r.noEnd, r.endsLate)
}

func ingestLagFigure(total ingestReading) Figure[Latency] {
	lag := latencyOf(total.spans, total.lag)
	switch {
	case total.spans == 0:
		return unavailable[Latency](noteNoSpansInRange, nil, nil)
	case lag == nil:
		return unavailable[Latency]("No span in this range has a lag: "+unmeasuredSpans(total), nil, nil)
	case lag.Measured < total.spans:
		return partial(*lag, fmt.Sprintf("Lag is measured for spans: %d of %d. Not measured: %s",
			lag.Measured, total.spans, unmeasuredSpans(total)), nil, nil)
	}
	return available(*lag)
}

// ingestLoadOf arranges the readings of the spans received, the days oldest first; ever is whether the environment
// received any span.
func ingestLoadOf(ever bool, readings []ingestReading) IngestLoad {
	out := IngestLoad{Days: []IngestDayLoad{}}
	if !ever {
		out.Spans = unavailable[int](noteNothingReceived, nil, nil)
		out.Lag = unavailable[Latency](noteNothingReceived, nil, nil)
		return out
	}
	var total ingestReading
	for _, r := range readings {
		if r.isTotal {
			total = r
			continue
		}
		out.Days = append(out.Days, IngestDayLoad{Day: r.day, Spans: r.spans, Lag: latencyOf(r.spans, r.lag)})
	}
	slices.SortFunc(out.Days, func(a, b IngestDayLoad) int { return cmp.Compare(a.Day, b.Day) })
	out.Spans, out.Lag = available(total.spans), ingestLagFigure(total)
	return out
}

// stepReading is the step spans of one pipeline and step name.
type stepReading struct {
	pipeline         *string
	step             string
	runs, executions int
	latency          latencyReading
}

// StepLoad is the steps of one pipeline and step name: a retry is one more execution of the same run.
type StepLoad struct {
	Pipeline         *string
	Step             string
	Runs, Executions int
	Latency          *Latency
}

// RunDayLoad is the runs started on one UTC day; Failed is nil when the failed ones of the day are not all counted.
type RunDayLoad struct {
	Day    string
	Runs   int
	Failed *int
}

// PipelineLoad is the pipeline runs and steps of a range. StartedOutside is the runs with a span received in the range
// that are not counted because they started outside it; MoreSteps is the step rows past the ones listed.
type PipelineLoad struct {
	Runs           Figure[int]
	StartedOutside int
	Failed         Figure[Ratio]
	Days           []RunDayLoad
	Steps          Figure[[]StepLoad]
	MoreSteps      int
}

// uninstrumentedPipelineLoad is the pipeline load of an environment that never sent a pipeline step.
func uninstrumentedPipelineLoad(docsPath *string) PipelineLoad {
	unlock := new(pipelineStepsUnlock)
	return PipelineLoad{
		Runs:   unavailable[int](noteNoPipelineSteps, unlock, docsPath),
		Failed: unavailable[Ratio](noteNoPipelineSteps, unlock, docsPath),
		Steps:  unavailable[[]StepLoad](noteNoPipelineSteps, unlock, docsPath),
		Days:   []RunDayLoad{},
	}
}

// failedRunStarts is the failed runs that started in the range: the start of each, newest first. When the list was cut
// at the sample cap, coveredAfter is the order time of the last run read: only the days after its day are complete.
type failedRunStarts struct {
	starts       []time.Time
	cut          bool
	coveredAfter time.Time
}

func totalRuns(byDay map[string]int) (total int) {
	for _, n := range byDay {
		total += n
	}
	return total
}

// failedRunsFigure is the failed runs over the runs of a range, partial when the failed ones were cut at the sample cap.
func failedRunsFigure(failed, total int, cut bool) Figure[Ratio] {
	if total == 0 {
		return unavailable[Ratio]("No run started in this range", nil, nil)
	}
	if !cut {
		return available(ratioOf(failed, total))
	}
	return partial(ratioOf(failed, total), fmt.Sprintf("Counted from the newest %d failed runs of the range.", runSample), nil, nil)
}

// runDaysOf is the days with runs, oldest first, each with its failed runs when all of them were read.
func runDaysOf(counts map[string]int, failed failedRunStarts) []RunDayLoad {
	failedOn := map[string]int{}
	for _, at := range failed.starts {
		failedOn[at.UTC().Format(time.DateOnly)]++
	}
	coveredAfter := ""
	if failed.cut {
		coveredAfter = failed.coveredAfter.UTC().Format(time.DateOnly)
	}
	out := []RunDayLoad{}
	for day, runs := range counts {
		d := RunDayLoad{Day: day, Runs: runs}
		if day > coveredAfter {
			d.Failed = new(failedOn[day])
		}
		out = append(out, d)
	}
	slices.SortFunc(out, func(a, b RunDayLoad) int { return strings.Compare(a.Day, b.Day) })
	return out
}

// stepsOf is the step rows by pipeline name (none last), then most executions, then step: the listed ones, how many
// more there are, and the figure over them.
func stepsOf(readings []stepReading) (Figure[[]StepLoad], int) {
	if len(readings) == 0 {
		return unavailable[[]StepLoad](noteNoStepsInRange, nil, nil), 0
	}
	slices.SortFunc(readings, func(a, b stepReading) int {
		return cmp.Or(compareNames(a.pipeline, b.pipeline), cmp.Compare(b.executions, a.executions), collation.Compare(a.step, b.step))
	})
	measured, executions := 0, 0
	rows := make([]StepLoad, 0, min(len(readings), maxLoadSteps))
	for i, r := range readings {
		measured, executions = measured+r.latency.measured, executions+r.executions
		if i < maxLoadSteps {
			rows = append(rows, StepLoad{
				Pipeline: r.pipeline, Step: r.step, Runs: r.runs, Executions: r.executions,
				Latency: latencyOf(r.executions, r.latency),
			})
		}
	}
	more := len(readings) - len(rows)
	if measured < executions {
		return partial(rows, fmt.Sprintf("Latency is measured for step executions: %d of %d", measured, executions), nil, nil), more
	}
	return available(rows), more
}

// pipelineLoadOf arranges the runs per day, the failed runs and the steps of an instrumented environment.
func pipelineLoadOf(counts map[string]int, startedOutside int, failed failedRunStarts, steps []stepReading) PipelineLoad {
	total := totalRuns(counts)
	out := PipelineLoad{
		Runs: available(total), StartedOutside: startedOutside, Failed: failedRunsFigure(len(failed.starts), total, failed.cut),
		Days: runDaysOf(counts, failed),
	}
	out.Steps, out.MoreSteps = stepsOf(steps)
	return out
}
