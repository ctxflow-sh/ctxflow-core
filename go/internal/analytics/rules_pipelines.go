package analytics

import (
	"cmp"
	"encoding/base64"
	"encoding/json"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/trace"
)

// The pipeline runs: what the run spans of a run say
// about it, its status under the retry rule, the groups of the list and the keyset of its pages.

const (
	maxRunPageSize    = 50
	runStepNamesShown = 3
	maxRunChildren    = 50
	maxStepNotThrough = 50
	maxRunGroups      = 100
	maxFacetValues    = 300
	maxGroupRuns      = 2000
	runsPerRead       = 200
	maxListRounds     = 8
	maxLabeledTraces  = 500
)

// SpanLink is the pair of hashed refs that opens a received span in the trace explorer.
type SpanLink = trace.SpanLink

func spanLinkOf(environmentID, traceID, spanID string, ledgerSeq int64) SpanLink {
	return trace.SpanLinkOf(environmentID, traceID, spanID, ledgerSeq)
}

// PipelineRunSummary is one run of the list.
type PipelineRunSummary struct {
	Ref           string   `json:"ref"`
	Name          *string  `json:"name" nullable:"true"`
	ParentRef     *string  `json:"parentRef" nullable:"true"`
	ParentName    *string  `json:"parentName" nullable:"true"`
	StartedAt     string   `json:"startedAt" pattern:"^(\\d{4}-\\d{2}-\\d{2}T\\d{2}:\\d{2}:\\d{2}(\\.\\d+)?Z)?$"`
	EndedAt       *string  `json:"endedAt" nullable:"true" format:"date-time"`
	Open          bool     `json:"open"`
	Status        string   `json:"status" enum:"ok,failed"`
	StepCount     int      `json:"stepCount"`
	FailedSteps   int      `json:"failedSteps"`
	RetriedSteps  int      `json:"retriedSteps"`
	TraceCount    int      `json:"traceCount"`
	StepNames     []string `json:"stepNames"`
	StepNameCount int      `json:"stepNameCount"`
	NotThrough    int      `json:"notThrough"`
}

// PipelineRunPage is a page of runs.
type PipelineRunPage struct {
	Items        []PipelineRunSummary `json:"items"`
	NextCursor   *string              `json:"nextCursor" nullable:"true" minLength:"1"`
	Instrumented bool                 `json:"instrumented"`
}

// PipelineRunGroup is one group of the grouped list.
type PipelineRunGroup struct {
	Key            string `json:"key"`
	Label          string `json:"label"`
	Runs           int    `json:"runs"`
	FailedRuns     int    `json:"failedRuns"`
	NotThroughRuns int    `json:"notThroughRuns"`
	LastStartedAt  string `json:"lastStartedAt"`
}

// PipelineGroupPage is the grouped list.
type PipelineGroupPage struct {
	Groups          []PipelineRunGroup `json:"groups"`
	GroupsTruncated bool               `json:"groupsTruncated"`
	Instrumented    bool               `json:"instrumented"`
}

// PipelineFacets are the values the filter pickers offer.
type PipelineFacets struct {
	Names         []string `json:"names"`
	Workers       []string `json:"workers"`
	Steps         []string `json:"steps"`
	ArtifactKinds []string `json:"artifactKinds"`
	Truncated     bool     `json:"truncated"`
}

// NotThroughInput is an input of a failed step that no later attempt took.
type NotThroughInput struct {
	Kind         string  `json:"kind"`
	Ref          string  `json:"ref"`
	VersionLabel *string `json:"versionLabel" nullable:"true"`
	VersionKey   string  `json:"versionKey"`
}

// StepTurn is a turn of an agent that ran inside a step.
type StepTurn struct {
	Ref       string  `json:"ref"`
	Seq       *int    `json:"seq" nullable:"true"`
	AgentName *string `json:"agentName" nullable:"true"`
}

// StepView is one step of a run with its facts.
type StepView struct {
	Name            string            `json:"name"`
	Status          string            `json:"status" enum:"ok,failed"`
	Superseded      bool              `json:"superseded"`
	Attempt         *int              `json:"attempt" nullable:"true"`
	StartedAt       string            `json:"startedAt" pattern:"^(\\d{4}-\\d{2}-\\d{2}T\\d{2}:\\d{2}:\\d{2}(\\.\\d+)?Z)?$"`
	EndedAt         *string           `json:"endedAt" nullable:"true"`
	ServiceName     *string           `json:"serviceName" nullable:"true"`
	RunRef          *string           `json:"runRef" nullable:"true"`
	TraceID         string            `json:"traceId"`
	SpanID          string            `json:"spanId"`
	Declared        map[string]string `json:"declared"`
	Span            SpanLink          `json:"span"`
	ParentSpanRef   *string           `json:"parentSpanRef" nullable:"true"`
	Inputs          []artifactCount   `json:"inputs"`
	Outputs         []artifactCount   `json:"outputs"`
	Discarded       int               `json:"discarded"`
	Turns           []StepTurn        `json:"turns"`
	Calls           []OperationView   `json:"calls"`
	CallsTruncated  bool              `json:"callsTruncated"`
	NotThrough      []NotThroughInput `json:"notThrough"`
	NotThroughCount int               `json:"notThroughCount"`
}

// PipelineRunError is an error raised in a run outside any step.
type PipelineRunError struct {
	Type    *string  `json:"type" nullable:"true"`
	Message *string  `json:"message" nullable:"true"`
	Time    *string  `json:"time" nullable:"true"`
	Span    SpanLink `json:"span"`
}

// PipelineRunDetail is a run with its child runs and its steps.
type PipelineRunDetail struct {
	PipelineRunSummary
	RunErrors      []PipelineRunError   `json:"runErrors"`
	Children       []PipelineRunSummary `json:"children"`
	Steps          []StepView           `json:"steps"`
	StepsTruncated bool                 `json:"stepsTruncated"`
}

// PipelineRunGraph is the step graph of a run.
type PipelineRunGraph struct {
	Nodes     []RunGraphNode `json:"nodes"`
	Edges     []RunGraphEdge `json:"edges"`
	Truncated bool           `json:"truncated"`
}

// RunItemsPage is a page of the items of a run and its kinds.
type RunItemsPage struct {
	Items      []RunItem       `json:"items"`
	NextCursor *string         `json:"nextCursor" nullable:"true" minLength:"1"`
	Kinds      []artifactCount `json:"kinds"`
	Truncated  bool            `json:"truncated"`
}

// RunPathExecutionView is a step execution on the path of an item.
type RunPathExecutionView struct {
	Node    string   `json:"node"`
	TraceID string   `json:"traceId"`
	SpanID  string   `json:"spanId"`
	Span    SpanLink `json:"span"`
}

// RunItemPath is the lineage of one item inside a run.
type RunItemPath struct {
	Nodes      []string               `json:"nodes"`
	Edges      []string               `json:"edges"`
	Items      []RunItem              `json:"items"`
	Executions []RunPathExecutionView `json:"executions"`
	Ends       []RunPathEnd           `json:"ends"`
	Truncated  bool                   `json:"truncated"`
}

// runFacts is what the run spans of one run say about it, before the lineage rules.
type runFacts struct {
	Ref        string
	Name       *string
	ParentRef  *string
	StartedISO *string
	EndedISO   *string
	Open       bool
	TraceCount int
	Steps      []stepRow
	// Units are the steps and lineage spans (`ingest.*`, `data.write`): what decides the status of the run.
	Units []stepRow
	// StepLineage and UnitLineage are Steps and Units as the lineage rules read them; the service fills them.
	StepLineage, UnitLineage []lineageStep
}

func smallest(values []*string) *string {
	var out *string
	for _, v := range values {
		if v != nil && (out == nil || *v < *out) {
			out = v
		}
	}
	return out
}

// runSpanSummary is what the run spans of one run add up to.
type runSpanSummary struct {
	steps, units   []stepRow
	traces         map[string]bool
	first, last    *stepRow
	names, parents []*string
}

func (c *runSpanSummary) add(r *stepRow) {
	c.traces[r.TraceID] = true
	c.names = append(c.names, r.PipelineName)
	c.parents = append(c.parents, r.PipelineParentRef)
	if r.IsStep {
		c.steps = append(c.steps, *r)
	}
	if r.IsStep || r.StepKind != nil {
		c.units = append(c.units, *r)
	}
	if r.StartedText != nil && (c.first == nil || *r.StartedText < *c.first.StartedText) {
		c.first = r
	}
	if r.EndedText != nil && (c.last == nil || *r.EndedText > *c.last.EndedText) {
		c.last = r
	}
}

// runTiming is where a span stands in the order of a run.
type runTiming struct {
	start  string
	depth  int
	seq    int64
	end    string
	spanID string
}

// compareTimings is the order of a run: by start; with the same start a step comes before the steps inside it, then
// the one the ledger received first (a client exports a span when it ends), then end and span id. The time texts
// compare byte by byte: they drop the trailing zeros of the fraction, and a locale collation puts a whole second after
// its own fractions.
func compareTimings(a, b runTiming) int {
	return cmp.Or(cmp.Compare(a.start, b.start), cmp.Compare(a.depth, b.depth), cmp.Compare(a.seq, b.seq),
		cmp.Compare(a.end, b.end), cmp.Compare(a.spanID, b.spanID))
}

func (r stepRow) timing() runTiming {
	return runTiming{textOr(r.StartedText, noTime), r.Depth, r.Seq, textOr(r.EndedText, noTime), r.SpanID}
}

// stepParentSpans are the parent span id of each step, by `trace/span` of the step.
func stepParentSpans(steps []stepRow) map[string]*string {
	out := make(map[string]*string, len(steps))
	for _, s := range steps {
		out[s.TraceID+"/"+s.SpanID] = s.ParentSpanID
	}
	return out
}

// stepDepth counts the steps above row, from a step to its parent span while that one is a step too. The bound ends
// the walk of a parent cycle.
func stepDepth(row stepRow, parents map[string]*string) int {
	depth := 0
	for id := row.ParentSpanID; id != nil && depth < maxParentHops; depth++ {
		above, ok := parents[row.TraceID+"/"+*id]
		if !ok {
			break
		}
		id = above
	}
	return depth
}

// sortByStart puts the rows in the order of a run; their depth has to be filled.
func sortByStart(steps []stepRow) {
	slices.SortStableFunc(steps, func(a, b stepRow) int { return compareTimings(a.timing(), b.timing()) })
}

// sortSteps fills the depth of the steps of a run and puts them in its order.
func sortSteps(steps []stepRow) {
	parents := stepParentSpans(steps)
	for i := range steps {
		steps[i].Depth = stepDepth(steps[i], parents)
	}
	sortByStart(steps)
}

func factsOfRun(ref string, runSpans []stepRow) *runFacts {
	c := &runSpanSummary{traces: map[string]bool{}}
	for i := range runSpans {
		c.add(&runSpans[i])
	}
	sortSteps(c.steps)
	f := &runFacts{Ref: ref, Name: smallest(c.names), TraceCount: len(c.traces), Steps: c.steps, Units: c.units}
	if p := smallest(c.parents); p != nil && *p != ref {
		f.ParentRef = p
	}
	if c.first != nil {
		f.StartedISO = c.first.StartedISO
	}
	if c.last != nil {
		f.EndedISO = c.last.EndedISO
	}
	for _, s := range c.steps {
		if s.EndedText == nil {
			f.Open = true
		}
	}
	return f
}

// factsOf groups the run span rows by `pipeline_ref`.
func factsOf(rows []stepRow) map[string]*runFacts {
	by := map[string][]stepRow{}
	for _, r := range rows {
		if r.PipelineRef != nil {
			by[*r.PipelineRef] = append(by[*r.PipelineRef], r)
		}
	}
	out := make(map[string]*runFacts, len(by))
	for ref, runSpans := range by {
		out[ref] = factsOfRun(ref, runSpans)
	}
	return out
}

// runRow is a run with the figures the lineage rules give it.
type runRow struct {
	runFacts
	ParentName    *string
	Status        string
	FailedSteps   int
	RetriedSteps  int
	RunErrors     []runError
	NotThrough    int
	StepNames     []string
	StepNameCount int
	Workers       []string
	Lineage       []lineageStep
	Superseded    map[int64]bool
	NotThroughBy  map[int64][]notThrough
}

// lineageOutcome is what the lineage rules decide over the steps of the runs read.
type lineageOutcome struct {
	Superseded   map[int64]bool
	NotThroughBy map[int64][]notThrough
}

// decideLineage applies the retry and omission rules over the steps and lineage spans of the runs.
func decideLineage(facts map[string]*runFacts, artifacts map[int64]*stepArtifacts) lineageOutcome {
	var allSteps, allUnits []lineageStep
	for _, f := range facts {
		allSteps = append(allSteps, f.StepLineage...)
		allUnits = append(allUnits, f.UnitLineage...)
	}
	sup := supersededSteps(allUnits, artifacts)
	return lineageOutcome{Superseded: sup, NotThroughBy: notThroughOf(allSteps, artifacts, sup)}
}

// failureCounts are the failed units, failed steps, retried steps and distinct inputs not through of a run.
func failureCounts(f *runFacts, lo lineageOutcome) (failedUnits, failedSteps, retried, notThrough int) {
	for _, l := range f.UnitLineage {
		if l.Failed && !lo.Superseded[l.RowID] {
			failedUnits++
		}
	}
	nt := map[string]bool{}
	for _, l := range f.StepLineage {
		if l.Failed && lo.Superseded[l.RowID] {
			retried++
		} else if l.Failed {
			failedSteps++
		}
		for _, n := range lo.NotThroughBy[l.RowID] {
			nt[n.itemKey()] = true
		}
	}
	return failedUnits, failedSteps, retried, len(nt)
}

// namesAndWorkers are the distinct step names and workers of the steps, in order of appearance.
func namesAndWorkers(steps []stepRow) (names, workers []string) {
	names, workers = []string{}, []string{}
	seenName, seenWorker := map[string]bool{}, map[string]bool{}
	for _, s := range steps {
		if !seenName[s.StepName] {
			seenName[s.StepName] = true
			names = append(names, s.StepName)
		}
		w := textOr(s.ServiceName, "")
		if !seenWorker[w] {
			seenWorker[w] = true
			workers = append(workers, w)
		}
	}
	return names, workers
}

func buildRunRow(f *runFacts, lo lineageOutcome, errs []runError, parentName *string) *runRow {
	failedUnits, failedSteps, retried, notThrough := failureCounts(f, lo)
	names, workers := namesAndWorkers(f.Steps)
	status := "ok"
	if failedUnits > 0 || len(errs) > 0 {
		status = "failed"
	}
	shown := names
	if len(shown) > runStepNamesShown {
		shown = shown[:runStepNamesShown]
	}
	return &runRow{
		runFacts: *f, ParentName: parentName, Status: status, FailedSteps: failedSteps, RetriedSteps: retried,
		RunErrors: errs, NotThrough: notThrough, StepNames: shown, StepNameCount: len(names), Workers: workers, Lineage: f.StepLineage,
		Superseded: lo.Superseded, NotThroughBy: lo.NotThroughBy,
	}
}

func (r *runRow) summary() PipelineRunSummary {
	return PipelineRunSummary{
		Ref: r.Ref, Name: r.Name, ParentRef: r.ParentRef, ParentName: r.ParentName,
		StartedAt: textOr(r.StartedISO, ""), EndedAt: r.EndedISO, Open: r.Open, Status: r.Status, StepCount: len(r.Steps),
		FailedSteps: r.FailedSteps, RetriedSteps: r.RetriedSteps, TraceCount: r.TraceCount, StepNames: r.StepNames,
		StepNameCount: r.StepNameCount, NotThrough: r.NotThrough,
	}
}

// runCursor is the keyset position of a page of runs: the order time and the ref of the last one.
type runCursor struct {
	At  time.Time
	Ref string
	// Text is the order time as the page query printed it.
	Text string
}

var cursorWallTime = regexp.MustCompile(`^\d{4}-\d{2}-\d{2} \d{2}:\d{2}:\d{2}(\.\d{1,6})?[+-]\d{2}$`)

// decodeRunCursor reads a cursor; ok is false on anything but a position we emit.
func decodeRunCursor(cursor string) (runCursor, bool) {
	parts := decodeCursor(cursor)
	if len(parts) < 2 {
		return runCursor{}, false
	}
	text, textOK := parts[0].(string)
	ref, refOK := parts[1].(string)
	if !textOK || !refOK || ref == "" || len(ref) > 400 || !validCursorTime(text) || !cursorWallTime.MatchString(text) {
		return runCursor{}, false
	}
	at, err := time.Parse("2006-01-02 15:04:05.999999-07", text)
	if err != nil {
		return runCursor{}, false
	}
	return runCursor{At: at, Ref: ref, Text: text}, true
}

func encodeRunCursor(text, ref string) *string {
	b, err := json.Marshal([]string{text, ref})
	if err != nil {
		return nil
	}
	s := base64.RawURLEncoding.EncodeToString(b)
	return &s
}

// likeOf: `%` and `_` of user text are plain characters in a `like` pattern.
func likeOf(text string) string {
	var b strings.Builder
	b.WriteByte('%')
	for _, r := range text {
		if r == '\\' || r == '%' || r == '_' {
			b.WriteByte('\\')
		}
		b.WriteRune(r)
	}
	b.WriteByte('%')
	return b.String()
}

var dayKey = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}$`)

// validDay is the day `YYYY-MM-DD` of a group key; ok is false for anything else.
func validDay(key string) (time.Time, bool) {
	if !dayKey.MatchString(key) {
		return time.Time{}, false
	}
	t, err := time.Parse("2006-01-02", key)
	return t, err == nil && t.Format("2006-01-02") == key
}

// zoneOf is the IANA zone of the viewer (UTC when absent); ok is false for an unknown name or a UTC offset.
func zoneOf(name string) (*time.Location, bool) {
	if name == "" {
		return time.UTC, true
	}
	if name[0] == '+' || name[0] == '-' {
		return nil, false
	}
	loc, err := time.LoadLocation(name)
	return loc, err == nil
}

// dayBounds are the first instants of the calendar day `day` and of the next one in the zone.
func dayBounds(day time.Time, loc *time.Location) (from, to time.Time) {
	y, m, d := day.Date()
	return time.Date(y, m, d, 0, 0, 0, 0, loc), time.Date(y, m, d+1, 0, 0, 0, 0, loc)
}

var statusLabels = map[string]string{"failed": "Failed", "notThrough": "Inputs not through", "ok": "Ok"}

// groupLabel is the words of a group by its key.
func groupLabel(groupBy, key string) string {
	if groupBy == "status" {
		if l, ok := statusLabels[key]; ok {
			return l
		}
		return key
	}
	if key != "" {
		return key
	}
	switch groupBy {
	case "name":
		return "Unnamed"
	case "worker":
		return "No service name"
	}
	return key
}

// groupKeys are the group keys a run falls in.
func groupKeys(r *runRow, groupBy string, loc *time.Location) []string {
	switch groupBy {
	case "name":
		return []string{textOr(r.Name, "")}
	case "day":
		if r.StartedISO == nil {
			return []string{""}
		}
		t, err := time.Parse(time.RFC3339Nano, *r.StartedISO)
		if err != nil {
			return []string{""}
		}
		return []string{t.In(loc).Format("2006-01-02")}
	case "worker":
		return r.Workers
	}
	if r.NotThrough > 0 {
		return []string{r.Status, "notThrough"}
	}
	return []string{r.Status}
}

// exactFilter is what the page query cannot decide from the run spans alone.
type exactFilter struct {
	Status     string
	NotThrough bool
}

func (e exactFilter) passes(r *runRow) bool {
	return (e.Status == "" || r.Status == e.Status) && (!e.NotThrough || r.NotThrough > 0)
}
