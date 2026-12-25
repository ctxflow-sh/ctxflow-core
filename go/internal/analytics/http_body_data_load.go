package analytics

import (
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/api"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/slicesx"
)

// The wire shape of the data reads: the spans received and the pipeline runs of a range.

// IngestTotalBody is the spans received in the whole range.
type IngestTotalBody struct {
	Spans FigureBody[int]     `json:"spans"`
	Lag   FigureBody[Latency] `json:"lag"`
}

// IngestDayBody is the spans received on one UTC day.
type IngestDayBody struct {
	Day   string                `json:"day" format:"date"`
	Spans int                   `json:"spans"`
	Lag   api.Nullable[Latency] `json:"lag"`
}

// IngestMetricsBody is the response of the ingest metrics. A day with no span is not listed.
type IngestMetricsBody struct {
	Window AppliedWindow   `json:"window"`
	Total  IngestTotalBody `json:"total"`
	Days   []IngestDayBody `json:"days"`
}

// RunLoadDayBody is the pipeline runs started on one UTC day.
type RunLoadDayBody struct {
	Day    string `json:"day" format:"date"`
	Runs   int    `json:"runs"`
	Failed *int   `json:"failed" nullable:"true" doc:"Null when not all the failed runs of the day are counted."`
}

// RunLoadBody is the pipeline runs of the whole range and per day.
type RunLoadBody struct {
	Total          FigureBody[int]   `json:"total"`
	StartedOutside int               `json:"startedOutside" doc:"Runs with a span received in the range, not counted because they started outside it."`
	Failed         FigureBody[Ratio] `json:"failed"`
	Days           []RunLoadDayBody  `json:"days"`
}

// StepLoadBody is the step spans of one pipeline and step name.
type StepLoadBody struct {
	Pipeline   *string               `json:"pipeline" nullable:"true"`
	Step       string                `json:"step"`
	Runs       int                   `json:"runs" doc:"Distinct runs."`
	Executions int                   `json:"executions" doc:"Step spans; a retry is one more."`
	Latency    api.Nullable[Latency] `json:"latency"`
}

// PipelineMetricsBody is the response of the pipeline metrics.
type PipelineMetricsBody struct {
	Window    AppliedWindow              `json:"window"`
	Runs      RunLoadBody                `json:"runs"`
	Steps     FigureBody[[]StepLoadBody] `json:"steps" doc:"By pipeline name, then most executions, then step; at most 100."`
	MoreSteps int                        `json:"moreSteps" doc:"Step rows past the ones listed."`
}

func ingestDayBody(d IngestDayLoad) IngestDayBody {
	return IngestDayBody{Day: d.Day, Spans: d.Spans, Lag: nullableOf(d.Lag)}
}

func ingestMetricsBody(r Range, i IngestLoad) IngestMetricsBody {
	return IngestMetricsBody{
		Window: loadWindowBody(r), Total: IngestTotalBody{Spans: figureBody(i.Spans), Lag: figureBody(i.Lag)},
		Days: slicesx.Map(i.Days, ingestDayBody),
	}
}

func runLoadDayBody(d RunDayLoad) RunLoadDayBody { return RunLoadDayBody(d) }

func stepLoadBody(s StepLoad) StepLoadBody {
	return StepLoadBody{Pipeline: s.Pipeline, Step: s.Step, Runs: s.Runs, Executions: s.Executions, Latency: nullableOf(s.Latency)}
}

func stepsFigureBody(f Figure[[]StepLoad]) FigureBody[[]StepLoadBody] {
	var rows *[]StepLoadBody
	if f.Value != nil {
		rows = new(slicesx.Map(*f.Value, stepLoadBody))
	}
	return figureBody(Figure[[]StepLoadBody]{Status: f.Status, Value: rows, Reason: f.Reason, UnlockedBy: f.UnlockedBy, DocsPath: f.DocsPath})
}

func pipelineMetricsBody(r Range, p PipelineLoad) PipelineMetricsBody {
	return PipelineMetricsBody{
		Window: loadWindowBody(r),
		Runs: RunLoadBody{
			Total: figureBody(p.Runs), StartedOutside: p.StartedOutside, Failed: figureBody(p.Failed),
			Days: slicesx.Map(p.Days, runLoadDayBody),
		},
		Steps:     stepsFigureBody(p.Steps),
		MoreSteps: p.MoreSteps,
	}
}
