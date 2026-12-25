//go:build integration

package analytics

// The ingest and pipeline metrics of an environment (getIngestMetrics, getPipelineMetrics) read next to its health.
// The data goes in through OTLP; every expected figure is worked out by hand from the instants written here.

import (
	"strconv"
	"testing"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

// marchWindow holds the data of the two fixed days and is short enough for health to list each of its days.
const marchWindow = "from=2026-03-01T00:00:00Z&to=2026-04-01T00:00:00Z"

type ingestDay struct {
	Day   string         `json:"day"`
	Spans int            `json:"spans"`
	Lag   *metricLatency `json:"lag"`
}

type ingestMetrics struct {
	Window metricWindow `json:"window"`
	Total  struct {
		Spans figureOf[int]           `json:"spans"`
		Lag   figureOf[metricLatency] `json:"lag"`
	} `json:"total"`
	Days []ingestDay `json:"days"`
}

type runsDay struct {
	Day    string `json:"day"`
	Runs   int    `json:"runs"`
	Failed *int   `json:"failed"`
}

type stepLoad struct {
	Pipeline   *string        `json:"pipeline"`
	Step       string         `json:"step"`
	Runs       int            `json:"runs"`
	Executions int            `json:"executions"`
	Latency    *metricLatency `json:"latency"`
}

type pipelineMetrics struct {
	Window metricWindow `json:"window"`
	Runs   struct {
		Total          figureOf[int]         `json:"total"`
		StartedOutside int                   `json:"startedOutside"`
		Failed         figureOf[ratioFigure] `json:"failed"`
		Days           []runsDay             `json:"days"`
	} `json:"runs"`
	Steps     figureOf[[]stepLoad] `json:"steps"`
	MoreSteps int                  `json:"moreSteps"`
}

// readEnv reads a route of the environment of the account, requires 200 and the contract.
func readEnv[T any](t *testing.T, m metricsSuite, a dataAccount, route string) T {
	t.Helper()
	return harness.OK[T](t, harness.Get(t, m.s, a.cred, a.tenant.API()+route))
}

// runHealth is the figures of the health that the ingest and pipeline metrics must agree with.
type runHealth struct {
	Data struct {
		Ingest struct {
			Received figureOf[struct {
				Spans int `json:"spans"`
				ByDay []struct {
					Day   string `json:"day"`
					Spans int    `json:"spans"`
				} `json:"byDay"`
			}] `json:"received"`
		} `json:"ingest"`
		Pipelines struct {
			Runs figureOf[struct {
				Total int `json:"total"`
				ByDay []struct {
					Day  string `json:"day"`
					Runs int    `json:"runs"`
				} `json:"byDay"`
			}] `json:"runs"`
			FailedRuns figureOf[ratioFigure] `json:"failedRuns"`
		} `json:"pipelines"`
	} `json:"data"`
}

func (m metricsSuite) ingest(t *testing.T, a dataAccount, window string) ingestMetrics {
	t.Helper()
	got := readEnv[ingestMetrics](t, m, a, "/metrics/ingest?"+window)
	got.Total.Lag.Value = round3(got.Total.Lag.Value)
	for i := range got.Days {
		got.Days[i].Lag = round3(got.Days[i].Lag)
	}
	return got
}

func (m metricsSuite) pipelines(t *testing.T, a dataAccount, window string) pipelineMetrics {
	t.Helper()
	got := readEnv[pipelineMetrics](t, m, a, "/metrics/pipelines?"+window)
	if got.Steps.Value != nil {
		for i, row := range *got.Steps.Value {
			(*got.Steps.Value)[i].Latency = round3(row.Latency)
			// The steps cover the runs of the total, so no step has more runs.
			if total := harness.Deref(t, got.Runs.Total.Value, "runs with steps"); row.Runs > total {
				t.Errorf("step %s has %d runs, more than the %d of the total", row.Step, row.Runs, total)
			}
		}
	}
	return got
}

func (m metricsSuite) runHealth(t *testing.T, a dataAccount, window string) runHealth {
	t.Helper()
	return readEnv[runHealth](t, m, a, "/health?"+window)
}

// ingestAgrees fails unless the spans, in total and per day, are the ones health says were received.
func (m metricsSuite) ingestAgrees(t *testing.T, a dataAccount, window string) {
	t.Helper()
	got := m.ingest(t, a, window)
	received := m.runHealth(t, a, window).Data.Ingest.Received
	harness.Equal(t, "status of the spans", got.Total.Spans.Status, received.Status)
	value := harness.Deref(t, received.Value, "health received")
	harness.Equal(t, "spans", harness.Deref(t, got.Total.Spans.Value, "spans"), value.Spans)
	health, metrics := map[string]int{}, map[string]int{}
	for _, d := range value.ByDay {
		if d.Spans > 0 {
			health[d.Day] = d.Spans
		}
	}
	for _, d := range got.Days {
		metrics[d.Day] = d.Spans
	}
	assertSame(t, "spans per day", metrics, health)
}

// runsAgree fails unless the runs, in total, failed and per day, are the ones of health.
func (m metricsSuite) runsAgree(t *testing.T, a dataAccount, window string) {
	t.Helper()
	got := m.pipelines(t, a, window).Runs
	health := m.runHealth(t, a, window).Data.Pipelines
	harness.Equal(t, "status of the runs", got.Total.Status, health.Runs.Status)
	harness.Equal(t, "status of the failed runs", got.Failed.Status, health.FailedRuns.Status)
	assertSame(t, "failed runs", got.Failed.Value, health.FailedRuns.Value)
	days, metrics, total, failed, everyDay := map[string]int{}, map[string]int{}, 0, 0, true
	if value := health.Runs.Value; value != nil {
		total = value.Total
		for _, d := range value.ByDay {
			if d.Runs > 0 {
				days[d.Day] = d.Runs
			}
		}
	}
	for _, d := range got.Days {
		metrics[d.Day] = d.Runs
		if d.Failed != nil {
			failed += *d.Failed
		} else {
			everyDay = false
		}
	}
	assertSame(t, "runs per day", metrics, days)
	if got.Total.Value != nil {
		harness.Equal(t, "runs", *got.Total.Value, total)
	}
	// The days add up to the failed runs only when each of them is measured.
	if got.Failed.Value != nil && everyDay {
		harness.Equal(t, "failed runs of the days", failed, got.Failed.Value.Numerator)
	}
}

// receive sends the spans and dates their reception at the instant. No request can date a reception in the past, so
// this writes the span rows: the ones received now are the ones of this request.
func (m metricsSuite) receive(t *testing.T, a dataAccount, at time.Time, spans ...harness.OTLPSpan) {
	t.Helper()
	harness.IngestOK(t, m.s, a.tenant.Secret, harness.RequestBody("metrics-agent", spans...))
	harness.Exec(t, `update span set received_at = $2 where environment_id = $1 and received_at > $3`,
		a.tenant.EnvironmentID, at, time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC))
}

// lagging is a span that ends lag ms before the instant ms after the start of the day, when it is received.
func lagging(trace, span int, day string, received, lag int) harness.OTLPSpan {
	return spanAt(trace, span, 0, day, "work", received-lag-1000, received-lag)
}

// ingestAccount holds thirteen receptions. Day 1 (at noon): lags of 0 to 400 ms, a span that ends an hour after its
// reception and one with no end. Day 2: at midnight a span 2 s late, at noon the same span again 3 s late, one 10 s
// late and one that ends after its reception. Day 3 (at midnight): two spans with no end.
func (m metricsSuite) ingestAccount(t *testing.T) dataAccount {
	t.Helper()
	a := m.account(t, "metrics-ingest")
	const noon = 43200000
	at := func(month int, hour int) time.Time { return time.Date(2026, 3, month, hour, 0, 0, 0, time.UTC) }
	m.receive(t, a, at(10, 12),
		lagging(1, 1, metricDay1, noon, 0), lagging(1, 2, metricDay1, noon, 100), lagging(1, 3, metricDay1, noon, 200),
		lagging(1, 4, metricDay1, noon, 300), lagging(1, 5, metricDay1, noon, 400),
		lagging(1, 6, metricDay1, noon, -3600000), without(lagging(1, 7, metricDay1, noon, 0), endField))
	m.receive(t, a, at(11, 0), lagging(2, 1, metricDay2, 0, 2000))
	m.receive(t, a, at(11, 12), lagging(2, 1, metricDay2, noon, 3000),
		lagging(2, 2, metricDay2, noon, 10000), lagging(2, 3, metricDay2, noon, -3600000))
	m.receive(t, a, at(12, 0),
		without(lagging(3, 1, metricDay3, 0, 0), endField), without(lagging(3, 2, metricDay3, 0, 0), endField))
	return a
}

func (m metricsSuite) ingestFigures(t *testing.T) {
	a := m.ingestAccount(t)
	day1 := ingestDay{Day: metricDay1, Spans: 7, Lag: latencyOf(5, 7, 0, 200, 400, 380, 396)}
	day2 := ingestDay{Day: metricDay2, Spans: 4, Lag: latencyOf(3, 4, 2000, 5000, 10000, 9300, 9860)}

	t.Run("days, percentiles, re-sent spans and what is not measured", func(t *testing.T) {
		got := m.ingest(t, a, harness.Window)
		assertFullWindow(t, got.Window)
		assertFigure(t, "spans", got.Total.Spans, "available")
		assertSame(t, "spans", got.Total.Spans.Value, 13)
		// Three have no end and two end after their reception.
		assertFigure(t, "lag", got.Total.Lag, "partial", 3, 2)
		assertSame(t, "lag", got.Total.Lag.Value, latencyOf(8, 13, 0, 2000, 10000, 7550, 9510))
		assertSame(t, "days", got.Days, []ingestDay{day1, day2, {Day: metricDay3, Spans: 2}})
	})
	// from is inclusive (the reception at midnight of day 2 is in) and to exclusive (the one of day 3 is not).
	window := "from=" + metricDay2 + "T00:00:00Z&to=" + metricDay3 + "T00:00:00Z"
	t.Run("the range selects by the time received", func(t *testing.T) {
		got := m.ingest(t, a, window)
		assertSame(t, "spans", got.Total.Spans.Value, 4)
		assertSame(t, "lag", got.Total.Lag.Value, day2.Lag)
		assertSame(t, "days", got.Days, []ingestDay{day2})
	})
	t.Run("spans in total and per day are the ones of health", func(t *testing.T) {
		m.ingestAgrees(t, a, marchWindow)
		m.ingestAgrees(t, a, window)
	})
	t.Run("a range with no span is zero spans and no lag", func(t *testing.T) {
		empty := "from=2020-01-01T00:00:00Z&to=2020-02-01T00:00:00Z"
		got := m.ingest(t, a, empty)
		assertFigure(t, "spans", got.Total.Spans, "available")
		assertSame(t, "spans", got.Total.Spans.Value, 0)
		assertFigure(t, "lag", got.Total.Lag, "unavailable")
		harness.Equal(t, "days", len(got.Days), 0)
		m.ingestAgrees(t, a, empty)
	})
	t.Run("no span ever received is unavailable, never zero", func(t *testing.T) {
		got := m.ingest(t, m.account(t, "metrics-ingest-none"), harness.Window)
		assertFigure(t, "spans", got.Total.Spans, "unavailable")
		assertFigure(t, "lag", got.Total.Lag, "unavailable")
		harness.Equal(t, "days", len(got.Days), 0)
	})
}

// stepOf is a step of the run, from and to ms after the start of the day; an empty name leaves the pipeline unnamed.
func stepOf(trace, span int, day, step, run, name string, from, to int) harness.StepOptions {
	return harness.StepOptions{
		Name: step, Trace: trace, Span: span, At: day + "T00:00:00Z", From: from, To: to,
		Pipeline: &harness.Pipeline{ID: run, Name: name},
	}
}

// phaseAt is an ingestion span of the run, with no step name.
func phaseAt(day string, span int, operation string, from, to int) harness.OTLPSpan {
	return spanAt(4, span, 0, day, "ingest."+operation, from, to,
		harness.Attribute("ctxflow.ingest.operation", operation),
		harness.Attribute("ctxflow.pipeline.id", "b1"), harness.Attribute("ctxflow.pipeline.name", "beta"))
}

// knownRuns are four runs. Day 1: two of alpha (a1, with a retried load; a2, named by its job span, whose load fails)
// and one that no span names. Day 2: one of beta, of ingestion spans, with an upsert that has no end. The first request
// holds a first version of one step, with another duration: it counts once, with its latest version.
func knownRuns(day1, day2 string) [][]harness.OTLPSpan {
	failed := func(o harness.StepOptions, attempt int) harness.OTLPSpan {
		o.Failed, o.Attempt = true, attempt
		return harness.StepSpan(o)
	}
	retry := stepOf(1, 3, day1, "load", "a1", "", 1200, 1600)
	retry.Attempt = 2
	draft := stepOf(1, 1, day1, "extract", "a1", "alpha", 0, 90000)
	return [][]harness.OTLPSpan{
		{harness.StepSpan(draft)},
		{
			harness.StepSpan(stepOf(1, 1, day1, "extract", "a1", "alpha", 0, 1000)),
			failed(stepOf(1, 2, day1, "load", "a1", "", 1000, 1200), 1),
			harness.StepSpan(retry),
			spanAt(2, 1, 0, day1, "job alpha", 0, 5000,
				harness.Attribute("ctxflow.pipeline.id", "a2"), harness.Attribute("ctxflow.pipeline.name", "alpha")),
			harness.StepSpan(stepOf(2, 2, day1, "extract", "a2", "", 100, 400)),
			failed(stepOf(2, 3, day1, "load", "a2", "", 400, 500), 1),
			harness.StepSpan(stepOf(3, 1, day1, "extract", "u1", "", 0, 50)),
			phaseAt(day2, 1, "parse", 0, 10), phaseAt(day2, 2, "chunk", 0, 20), phaseAt(day2, 3, "embed", 0, 30),
			without(phaseAt(day2, 4, "upsert", 0, 10), endField),
			phaseAt(day2, 5, "delete", 0, 40), phaseAt(day2, 6, "delete", 100, 160),
		},
	}
}

// onlyExecution is the row of a step of beta that ran once.
func onlyExecution(step string, ms float64) stepLoad {
	return stepLoad{Pipeline: new("beta"), Step: step, Runs: 1, Executions: 1, Latency: latencyOf(1, 1, ms, ms, ms, ms, ms)}
}

// knownSteps are the rows of the runs of day 1 and of day 2: by pipeline name (null last), most executions, step.
func knownSteps() (first, second, unnamed []stepLoad) {
	first = []stepLoad{
		{Pipeline: new("alpha"), Step: "load", Runs: 2, Executions: 3, Latency: latencyOf(3, 3, 100, 233.333, 400, 380, 396)},
		{Pipeline: new("alpha"), Step: "extract", Runs: 2, Executions: 2, Latency: latencyOf(2, 2, 300, 650, 1000, 965, 993)},
	}
	upsert := onlyExecution("upsert", 0)
	upsert.Latency = nil
	second = []stepLoad{
		{Pipeline: new("beta"), Step: "delete", Runs: 1, Executions: 2, Latency: latencyOf(2, 2, 40, 50, 60, 59, 59.8)},
		onlyExecution("chunk", 20), onlyExecution("embed", 30), onlyExecution("parse", 10), upsert,
	}
	unnamed = []stepLoad{{Step: "extract", Runs: 1, Executions: 1, Latency: latencyOf(1, 1, 50, 50, 50, 50, 50)}}
	return first, second, unnamed
}

func (m metricsSuite) runFigures(t *testing.T, a dataAccount) {
	got := m.pipelines(t, a, harness.Window)
	assertFullWindow(t, got.Window)
	assertFigure(t, "runs", got.Runs.Total, "available")
	assertSame(t, "runs", got.Runs.Total.Value, 4)
	harness.Equal(t, "runs started outside", got.Runs.StartedOutside, 0)
	assertFigure(t, "failed", got.Runs.Failed, "available")
	assertSame(t, "failed", got.Runs.Failed.Value, ratioFigure{Numerator: 1, Denominator: 4, Ratio: 0.25})
	assertSame(t, "days", got.Runs.Days, []runsDay{
		{Day: metricDay1, Runs: 3, Failed: new(1)}, {Day: metricDay2, Runs: 1, Failed: new(0)},
	})
}

func (m metricsSuite) stepFigures(t *testing.T, a dataAccount) {
	got := m.pipelines(t, a, harness.Window)
	// Twelve executions, the upsert with no duration.
	assertFigure(t, "steps", got.Steps, "partial", 11, 12)
	first, second, unnamed := knownSteps()
	assertSame(t, "steps", got.Steps.Value, append(append(first, second...), unnamed...))
	harness.Equal(t, "moreSteps", got.MoreSteps, 0)
}

// assertNoSteps fails unless the failed runs and the steps are unavailable, and no day is listed.
func assertNoSteps(t *testing.T, got pipelineMetrics) {
	t.Helper()
	assertFigure(t, "failed", got.Runs.Failed, "unavailable")
	assertFigure(t, "steps", got.Steps, "unavailable")
	harness.Equal(t, "days and more steps", [2]int{len(got.Runs.Days), got.MoreSteps}, [2]int{})
}

// namedOutside reads the steps of day 2, with no name of their own, of three runs named by spans received outside that
// day. p1 and p2 start in it: the span that names p1 is received the day before, the one of p2 the day after. p0 started
// the day before, so it is not a run of day 2: it is only counted as started outside, and its step is in no row.
func (m metricsSuite) namedOutside(t *testing.T) {
	job := func(trace int, day, run, name string) harness.OTLPSpan {
		return spanAt(trace, 1, 0, day, "job "+name, 0, 5000,
			harness.Attribute("ctxflow.pipeline.id", run), harness.Attribute("ctxflow.pipeline.name", name))
	}
	a := m.account(t, "metrics-pipelines-named-outside", []harness.OTLPSpan{
		job(1, metricDay2, "p1", "early"),
		harness.StepSpan(stepOf(1, 2, metricDay2, "load", "p1", "", 0, 100)),
		harness.StepSpan(stepOf(2, 1, metricDay2, "load", "p2", "", 0, 100)),
		harness.StepSpan(stepOf(2, 2, metricDay3, "store", "p2", "late", 0, 100)),
		job(3, metricDay1, "p0", "before"),
		harness.StepSpan(stepOf(3, 2, metricDay2, "load", "p0", "", 0, 100)),
	})
	harness.AlignReceived(t, a.tenant.EnvironmentID)
	// A producer with a clock ahead: the job of p1 says it started on day 2 and is received on day 1.
	harness.Exec(t, `update span set received_at = $2 where environment_id = $1 and name = 'job early'`,
		a.tenant.EnvironmentID, harness.ParseTime(t, metricDay1+"T12:00:00.000Z"))
	window := "from=" + metricDay2 + "T00:00:00Z&to=" + metricDay3 + "T00:00:00Z"
	got := m.pipelines(t, a, window)
	assertFigure(t, "runs", got.Runs.Total, "available")
	assertSame(t, "runs", got.Runs.Total.Value, 2)
	harness.Equal(t, "runs started outside", got.Runs.StartedOutside, 1)
	latency := latencyOf(1, 1, 100, 100, 100, 100, 100)
	assertSame(t, "steps", got.Steps.Value, []stepLoad{
		{Pipeline: new("early"), Step: "load", Runs: 1, Executions: 1, Latency: latency},
		{Pipeline: new("late"), Step: "load", Runs: 1, Executions: 1, Latency: latency},
	})
	m.runsAgree(t, a, window)
}

// manyRuns is n runs of one step each, started on the day, as the traces from the label first.
func manyRuns(first, n int, day string, failed bool) []harness.OTLPSpan {
	spans := make([]harness.OTLPSpan, n)
	for i := range n {
		step := stepOf(first+i, 1, day, "load", "run-"+strconv.Itoa(first+i), "bulk", i, i+10)
		step.Failed = failed
		spans[i] = harness.StepSpan(step)
	}
	return spans
}

// cutFailedRuns reads 605 failed runs, more than the 500 that are read, newest start first: the 300 of March 12 and 200
// of the 300 of March 11. Only the days after that one are fully covered: they give their failed runs, zero included,
// and the older ones give null. The runs stay complete.
func (m metricsSuite) cutFailedRuns(t *testing.T) {
	var spans []harness.OTLPSpan
	for _, runs := range []struct {
		n      int
		day    string
		failed bool
	}{
		{2, "2026-03-09", false},
		{5, metricDay1, true},
		{300, metricDay2, true},
		{300, metricDay3, true},
		{1, metricDay3, false},
		{2, "2026-03-13", false},
	} {
		spans = append(spans, manyRuns(len(spans)+1, runs.n, runs.day, runs.failed)...)
	}
	a := m.account(t, "metrics-pipelines-cut", spans)
	harness.AlignReceived(t, a.tenant.EnvironmentID)
	got := m.pipelines(t, a, marchWindow)
	assertFigure(t, "runs", got.Runs.Total, "available")
	assertSame(t, "runs", got.Runs.Total.Value, 610)
	assertSame(t, "days", got.Runs.Days, []runsDay{
		{Day: "2026-03-09", Runs: 2},
		{Day: metricDay1, Runs: 5},
		{Day: metricDay2, Runs: 300},
		{Day: metricDay3, Runs: 301, Failed: new(300)},
		{Day: "2026-03-13", Runs: 2, Failed: new(0)},
	})
	m.runsAgree(t, a, marchWindow)
}

// stepNamed is a step of 10 ms of the run of the trace, dated on day 1.
func stepNamed(trace, span int, step, pipeline string) harness.OTLPSpan {
	return harness.StepSpan(stepOf(trace, span, metricDay1, step, "run-"+strconv.Itoa(trace), pipeline, 0, 10))
}

// manySteps reads 106 rows: 60 steps of alpha, 45 of beta (the last by name ran twice, so it is its first) and one of a
// run with no name that ran three times. The 100 listed are by pipeline (null last), most executions, step.
func (m metricsSuite) manySteps(t *testing.T) {
	row := func(pipeline, step string, executions int) stepLoad {
		return stepLoad{
			Pipeline: new(pipeline), Step: step, Runs: 1, Executions: executions,
			Latency: latencyOf(executions, executions, 10, 10, 10, 10, 10),
		}
	}
	spans := []harness.OTLPSpan{
		stepNamed(2, 100, "z-twice", "beta"), stepNamed(2, 101, "z-twice", "beta"),
		stepNamed(3, 1, "thrice", ""), stepNamed(3, 2, "thrice", ""), stepNamed(3, 3, "thrice", ""),
	}
	var want []stepLoad
	for i := range 60 {
		step := "step-" + strconv.Itoa(100+i)
		spans = append(spans, stepNamed(1, i+1, step, "alpha"))
		want = append(want, row("alpha", step, 1))
	}
	want = append(want, row("beta", "z-twice", 2))
	for i := range 44 {
		step := "step-" + strconv.Itoa(100+i)
		spans = append(spans, stepNamed(2, i+1, step, "beta"))
		if len(want) < 100 {
			want = append(want, row("beta", step, 1))
		}
	}
	got := m.pipelines(t, m.account(t, "metrics-pipelines-steps", spans), harness.Window)
	assertFigure(t, "steps", got.Steps, "available")
	assertSame(t, "steps", got.Steps.Value, want)
	harness.Equal(t, "moreSteps", got.MoreSteps, 6)
}

func (m metricsSuite) pipelineFigures(t *testing.T) {
	a := m.account(t, "metrics-pipelines", knownRuns(metricDay1, metricDay2)...)
	harness.AlignReceived(t, a.tenant.EnvironmentID)
	day1 := "from=" + metricDay1 + "T00:00:00Z&to=" + metricDay2 + "T00:00:00Z"
	empty := "from=2020-01-01T00:00:00Z&to=2020-02-01T00:00:00Z"

	t.Run("runs, failed runs and days", func(t *testing.T) { m.runFigures(t, a) })
	t.Run("a row per pipeline and step, with retries, phases and names taken from the run", func(t *testing.T) {
		m.stepFigures(t, a)
	})
	t.Run("a run is named by a span received outside the range", m.namedOutside)
	t.Run("more than 500 failed runs: the days not fully covered have none", m.cutFailedRuns)
	t.Run("more than 100 steps: the first 100 and how many more", m.manySteps)
	t.Run("the range selects the steps and the runs", func(t *testing.T) {
		got := m.pipelines(t, a, day1)
		assertSame(t, "runs", got.Runs.Total.Value, 3)
		assertFigure(t, "steps", got.Steps, "available")
		first, _, unnamed := knownSteps()
		assertSame(t, "steps", got.Steps.Value, append(first, unnamed...))
	})
	t.Run("runs, failed and per day are the ones of health", func(t *testing.T) {
		for _, window := range []string{marchWindow, day1, empty} {
			m.runsAgree(t, a, window)
		}
		// The same runs received now, the ones of the first day started yesterday.
		now := time.Now().UTC()
		date := func(offset int) string { return now.AddDate(0, 0, offset).Format(time.DateOnly) }
		b := m.account(t, "metrics-pipelines-now", knownRuns(date(-1), date(0))...)
		m.runsAgree(t, b, "from="+date(-1)+"T00:00:00Z&to="+date(2)+"T00:00:00Z")
	})
	t.Run("a range with no run is zero runs, and no rate or step", func(t *testing.T) {
		got := m.pipelines(t, a, empty)
		assertFigure(t, "runs", got.Runs.Total, "available")
		assertSame(t, "runs", got.Runs.Total.Value, 0)
		assertNoSteps(t, got)
	})
	t.Run("no run span ever received is unavailable, as in health", func(t *testing.T) {
		b := m.account(t, "metrics-pipelines-none", []harness.OTLPSpan{agentTurnAt(1, metricDay1, 0, 1000)})
		got := m.pipelines(t, b, harness.Window)
		assertFigure(t, "runs", got.Runs.Total, "unavailable")
		assertNoSteps(t, got)
		m.runsAgree(t, b, marchWindow)
	})
}

func TestMetricsIngestAndPipelines(t *testing.T) {
	t.Parallel()
	m := metricsSuite{s: harness.StartServer(t)}
	t.Run("ingest", m.ingestFigures)
	t.Run("pipelines", m.pipelineFigures)
}
