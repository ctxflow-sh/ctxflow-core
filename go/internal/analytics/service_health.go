package analytics

import (
	"context"
	"sort"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/collation"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/db"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/tenant"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/wire"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/trace"
)

// Health of an environment: the four tiles, the secondary figures, the "Needs attention" rows and what is not
// measured, in one snapshot. It reuses the readers of the metrics, the omissions and the data views, so every figure
// has the same rules as the view it links to. A figure whose signals are missing is unavailable with the reason,
// never 0. Port of server/analytics/health.repo.ts.

// Health is the health of the environment over r: `from` inclusive, `to` exclusive.
func (s *Service) Health(ctx context.Context, c tenant.Context, environmentID string, r Range) (out HealthSummary, err error) {
	err = s.read(ctx, c, environmentID, func(ctx context.Context, tx db.TenantTx, env db.Environment) error {
		// Every statement below is a large aggregate or a probe: none gains from JIT compiling it.
		if err := tx.SetLocal(ctx, db.JIT(false)); err != nil {
			return err
		}
		out, err = readHealth(ctx, tx, env, c.Role, r)
		return err
	})
	return out, err
}

// Agents is the agents with a turn span received in the window [from, to), by id.
func (s *Service) Agents(ctx context.Context, c tenant.Context, environmentID string, r Range) (out []AgentRef, err error) {
	err = s.read(ctx, c, environmentID, func(ctx context.Context, tx db.TenantTx, env db.Environment) error {
		if err := tx.SetLocal(ctx, db.JIT(false)); err != nil {
			return err
		}
		out, err = loadAgents(ctx, tx, env, r.From, r.To)
		return err
	})
	return out, err
}

// healthWindow is what the turns and calls of the range say, from one pass over the window turn set.
type healthWindow struct {
	turns            int
	toolCalls        int
	otherCalls       int
	failedOtherCalls int
	noRetrieval      []noRetrievalTurns
	failedByTool     []failedTool
}

type noRetrievalTurns struct {
	agent *AgentRef
	turns int
}

type failedTool struct {
	Tool    string
	Calls   int
	TurnRef string
}

// tallyWindow sums the rows of the window statement by kind, and keeps the failed-tool rows and the traces of their turns.
func tallyWindow(rows []WindowFiguresRow) (w healthWindow, failed []WindowFiguresRow, traces []string) {
	for _, row := range rows {
		n := int(row.N)
		switch row.K {
		case "turns":
			w.turns = n
		case "tool_calls":
			w.toolCalls = n
		case "other_calls":
			w.otherCalls = n
		case "failed_other":
			w.failedOtherCalls = n
		case "no_retrieval":
			w.noRetrieval = append(w.noRetrieval, noRetrievalTurns{agent: agentOfRow(row), turns: n})
		case "failed_tool":
			failed = append(failed, row)
			if row.TraceTurn != nil && *row.TraceTurn && row.TraceID != nil {
				traces = append(traces, *row.TraceID)
			}
		}
	}
	return w, failed, traces
}

func agentOfRow(row WindowFiguresRow) *AgentRef {
	if row.Agent == nil {
		return nil
	}
	a := agentRefOf(*row.Agent, row.AgentService, row.AgentName)
	return &a
}

// failedToolsOf is the failed tools with the turn of their first failure; a trace turn is the trace's root span.
func failedToolsOf(failed []WindowFiguresRow, roots map[string]string) []failedTool {
	var out []failedTool
	for _, row := range failed {
		traceID, span := textOr(row.TraceID, ""), textOr(row.Span, "")
		if root, ok := roots[traceID]; ok {
			span = root
		}
		out = append(out, failedTool{Tool: textOr(row.Tool, ""), Calls: int(row.N), TurnRef: trace.TurnRefOf(traceID, span)})
	}
	return out
}

// readWindow reads every figure of health that reads the turns and calls of the range.
func readWindow(ctx context.Context, tx db.TenantTx, env db.Environment, r Range) (healthWindow, error) {
	rows, err := loadWindowFigures(ctx, tx, env, r.From, r.To)
	if err != nil {
		return healthWindow{}, err
	}
	w, failed, traces := tallyWindow(rows)
	sort.SliceStable(w.noRetrieval, func(i, j int) bool { return w.noRetrieval[i].turns > w.noRetrieval[j].turns })
	// The turn span of a trace turn is the trace's earliest parentless span, which need not be an activity span: it is
	// looked up for the one row of each tool, after the narrowing.
	roots, err := loadTraceRoots(ctx, tx, env, traces)
	if err != nil {
		return healthWindow{}, err
	}
	w.failedByTool = failedToolsOf(failed, roots)
	sort.SliceStable(w.failedByTool, func(i, j int) bool {
		a, b := w.failedByTool[i], w.failedByTool[j]
		if a.Calls != b.Calls {
			return a.Calls > b.Calls
		}
		return collation.Compare(a.Tool, b.Tool) < 0
	})
	return w, nil
}

// readTurns is the turns of the range and per UTC day for the sparkline (ending at `to`), and the newest activity of
// the environment.
func readTurns(ctx context.Context, tx db.TenantTx, env db.Environment, r Range, total int) ([]TurnsDay, *string, error) {
	last, err := loadLastActivity(ctx, tx, env)
	if err != nil {
		return nil, nil, err
	}
	days, first, end := turnDays(r.To)
	counts := map[string]int{}
	if total > 0 {
		if counts, err = loadTurnsByDay(ctx, tx, env, first, end); err != nil {
			return nil, nil, err
		}
	}
	byDay := make([]TurnsDay, len(days))
	for i, d := range days {
		byDay[i] = TurnsDay{Day: d, Turns: counts[d]}
	}
	return byDay, isoOf(last), nil
}

// metricFigure is a metric as a ratio figure (its status, reason and unlock kept).
func metricFigure(metrics []MetricResult, id string) Figure[Ratio] {
	for _, m := range metrics {
		if m.ID != id {
			continue
		}
		if m.Status == "unavailable" || m.Numerator == nil || m.Denominator == nil || *m.Denominator == 0 {
			var unlock *string
			if m.Status == "unavailable" {
				unlock = m.UnlockedBy
			}
			return unavailable[Ratio](textOr(m.Reason, "Nothing to count in this range"), unlock, nil)
		}
		value := ratioOf(*m.Numerator, *m.Denominator)
		if m.Status == "partial" {
			return partial(value, textOr(m.Reason, "Partly known"), m.UnlockedBy, nil)
		}
		return available(value)
	}
	return unavailable[Ratio](noteNothingToCount, nil, nil)
}

// freshnessFigure is the freshness of the context by turn: the turns of the range that got an item of a version
// already replaced when it was read, over the turns with an item of known state, and per day. It reads the stale context
// aggregate the stale tile already evaluated, not the chain rule.
func freshnessFigure(agg *StaleContextAggregate, stale Figure[Ratio], days []string) Figure[FreshnessTrend] {
	if agg == nil || !agg.HasTurnCounts {
		reason := "The freshness of the context is not measured here"
		if stale.Reason != nil {
			reason = *stale.Reason
		}
		return unavailable[FreshnessTrend](reason, stale.UnlockedBy, stale.DocsPath)
	}
	if agg.TurnsKnown == 0 {
		return unavailable[FreshnessTrend]("No turn in this range received an item whose version could be compared with its source", stale.UnlockedBy, stale.DocsPath)
	}
	byDay := map[string]StaleContextTurnDay{}
	for _, d := range agg.TurnDays {
		byDay[d.Day] = d
	}
	out := FreshnessTrend{Turns: ratioOf(agg.TurnsStale, agg.TurnsKnown), ByDay: []FreshnessDay{}}
	for _, day := range days {
		d := byDay[day]
		out.ByDay = append(out.ByDay, FreshnessDay{Day: day, Known: d.Known, Stale: d.Stale})
	}
	return available(out)
}

// attentionRows are the "Needs attention" rows in rank order, before the cap.
func attentionRows(failed []failedTool, staleDocs []StaleSource, titles map[string]string, noRetrieval []noRetrievalTurns, sources []SourceRow, signals []SignalCapability) []AttentionItem {
	var items []AttentionItem
	for _, f := range failed {
		items = append(items, AttentionItem{Kind: "failed_tool", Tool: f.Tool, Calls: f.Calls, TurnRef: f.TurnRef})
	}
	for _, d := range staleDocs {
		var title *string
		if t, ok := titles[d.SourceID]; ok {
			title = &t
		}
		items = append(items, AttentionItem{Kind: "stale_document", DocumentRef: d.SourceID, SourceTitle: title, Deleted: d.Deleted, Turns: d.Turns})
	}
	for _, r := range noRetrieval {
		if r.agent != nil {
			items = append(items, AttentionItem{Kind: "no_retrieval", Agent: *r.agent, Turns: r.turns})
		}
	}
	for _, s := range sources {
		if s.DeletedIndexed.Value != nil && *s.DeletedIndexed.Value && s.LiveChunks.Value != nil {
			items = append(items, AttentionItem{Kind: "deleted_still_indexed", DocumentRef: s.SourceID, SourceTitle: s.SourceTitle, Chunks: *s.LiveChunks.Value})
		}
	}
	for _, s := range signals {
		if s.State == "stopped" && s.StoppedDaysAgo != nil {
			items = append(items, AttentionItem{Kind: "stopped_signal", Signal: s.Signal, Name: s.Name, DaysAgo: *s.StoppedDaysAgo})
		}
	}
	sortAttention(items)
	return items
}

// readHealthStaleContext is the stale context aggregate of the range when its signals are present, else nil.
func readHealthStaleContext(ctx context.Context, tx db.TenantTx, env db.Environment, r Range, known bool) (*StaleContextAggregate, error) {
	if !known {
		return nil, nil
	}
	agg, err := staleContextAggregate(ctx, tx, env, StaleContextScope{From: &r.From, To: &r.To}, StaleContextOptions{StaleSources: intp(maxAttention), TurnCounts: true})
	if err != nil {
		return nil, err
	}
	return &agg, nil
}

// readHealthSources is the first sources of the range when the source signals are present.
func readHealthSources(ctx context.Context, tx db.TenantTx, env db.Environment, r Range, known bool) ([]SourceRow, error) {
	if !known {
		return nil, nil
	}
	page, err := readSources(ctx, tx, env, r, Page{Limit: maxAttention}, nil)
	if err != nil {
		return nil, err
	}
	return page.Items, nil
}

// readHealth is the health of the environment over the snapshot of tx.
func readHealth(ctx context.Context, tx db.TenantTx, env db.Environment, role string, r Range) (HealthSummary, error) {
	arms, err := loadSignalArms(ctx, tx, env)
	if err != nil {
		return HealthSummary{}, err
	}
	present := arms.present()
	hasRetrieval, err := loadAnyRetrieval(ctx, tx, env)
	if err != nil {
		return HealthSummary{}, err
	}
	noRetrievalWhy := unavailableWhy([]Signal{SignalAgentTurns, SignalTools}, true, present, hasRetrieval)
	failedWhy := unavailableWhy([]Signal{SignalTools}, false, present, hasRetrieval)
	retrievalFailedWhy := unavailableWhy([]Signal{SignalAgentTurns}, false, present, hasRetrieval)
	sourcesKnown := present[SignalSourceReads] && present[SignalIndexWrites]

	// Stale context is read once: the tile and the stale rows come from the same slice.
	staleContext, err := readHealthStaleContext(ctx, tx, env, r, unavailableWhy([]Signal{SignalRetrievalIDs, SignalSourceReads}, false, present, hasRetrieval) == nil)
	if err != nil {
		return HealthSummary{}, err
	}
	never, err := neverRetrievedIn(ctx, tx, env, r, "documents", nil, 1)
	if err != nil {
		return HealthSummary{}, err
	}
	docPresent, err := documentSignalsOf(ctx, tx, env)
	if err != nil {
		return HealthSummary{}, err
	}
	pipelineWins, err := loadPipelineWins(ctx, tx, env)
	if err != nil {
		return HealthSummary{}, err
	}
	indexLag := mapFigure(lagFigure(docPresent, pipelineWins), func(v LagStats) IndexLagSummary {
		return IndexLagSummary{MedianSeconds: v.MedianSeconds, P95Seconds: v.P95Seconds}
	})
	caps, err := readCapabilitySignals(ctx, tx, env, arms)
	if err != nil {
		return HealthSummary{}, err
	}
	sources, err := readHealthSources(ctx, tx, env, r, sourcesKnown)
	if err != nil {
		return HealthSummary{}, err
	}
	delivered, err := deliveredIn(ctx, tx, env, r)
	if err != nil {
		return HealthSummary{}, err
	}
	days := seriesDays(r.From, r.To)
	data, err := readHealthData(ctx, tx, env, role, r, days)
	if err != nil {
		return HealthSummary{}, err
	}
	metrics, err := environmentMetricsIn(ctx, tx, env, MetricsQuery{Range: r}, staleContext, []string{metricStaleContext})
	if err != nil {
		return HealthSummary{}, err
	}
	w, err := readWindow(ctx, tx, env, r)
	if err != nil {
		return HealthSummary{}, err
	}
	byDay, lastTurn, err := readTurns(ctx, tx, env, r, w.turns)
	if err != nil {
		return HealthSummary{}, err
	}
	return assembleHealth(ctx, tx, env, healthInputs{
		r: r, present: present, whyNoRetrieval: noRetrievalWhy, whyFailed: failedWhy, whyRetrievalFailed: retrievalFailedWhy,
		staleContext: staleContext, metrics: metrics, never: never, indexLag: indexLag, signals: caps, sources: sources, delivered: delivered,
		data: data, window: w, turnsByDay: byDay, lastTurn: lastTurn, days: days,
	})
}

// healthInputs is everything the figures of health are built from.
type healthInputs struct {
	r                                             Range
	present                                       map[Signal]bool
	whyNoRetrieval, whyFailed, whyRetrievalFailed *unavailability
	staleContext                                  *StaleContextAggregate
	metrics                                       []MetricResult
	never                                         NeverRetrieved
	indexLag                                      Figure[IndexLagSummary]
	signals                                       []SignalCapability
	sources                                       []SourceRow
	delivered                                     Delivered
	data                                          HealthData
	window                                        healthWindow
	turnsByDay                                    []TurnsDay
	lastTurn                                      *string
	days                                          []string
}

func intp(n int) *int { return &n }

// assembleHealth builds the response from the readings.
func assembleHealth(ctx context.Context, tx db.TenantTx, env db.Environment, in healthInputs) (HealthSummary, error) {
	w := in.window
	calls, retrievalCalls, retrievalFailed := 0, 0, 0
	if in.whyFailed == nil {
		calls = w.toolCalls
	}
	if in.whyRetrievalFailed == nil {
		retrievalCalls, retrievalFailed = w.otherCalls, w.failedOtherCalls
	}
	var noRetrieval []noRetrievalTurns
	if in.whyNoRetrieval == nil {
		noRetrieval = w.noRetrieval
	}
	var failed []failedTool
	if in.whyFailed == nil {
		failed = w.failedByTool
	}
	stale := metricFigure(in.metrics, metricStaleContext)
	noRetrievalTurnsTotal, failedCalls := 0, 0
	for _, n := range noRetrieval {
		noRetrievalTurnsTotal += n.turns
	}
	for _, f := range failed {
		failedCalls += f.Calls
	}
	tiles := HealthTiles{
		Stale:            stale,
		MissingRetrieval: whyOr(in.whyNoRetrieval, func() Figure[Ratio] { return ratioFigure(noRetrievalTurnsTotal, w.turns, noteNoTurnsInRange) }),
		NeverRetrieved:   mapFigure(in.never.Result, func(v NeverRetrievedContent) Ratio { return v.Total }),
		FailedTools:      whyOr(in.whyFailed, func() Figure[Ratio] { return ratioFigure(failedCalls, calls, noteNoToolCalls) }),
	}
	failedRetrievals := whyOr(in.whyRetrievalFailed, func() Figure[Ratio] { return ratioFigure(retrievalFailed, retrievalCalls, noteNoRetrievalCalls) })
	contextDelivered := contextDeliveredFigure(in.delivered.Result)

	var staleDocs []StaleSource
	staleTotal := 0
	if in.staleContext != nil {
		staleDocs, staleTotal = in.staleContext.StaleSources, in.staleContext.StaleSourcesTotal
	}
	ids := make([]string, len(staleDocs))
	for i, d := range staleDocs {
		ids[i] = d.SourceID
	}
	titles, err := loadSourceTitles(ctx, tx, env, ids)
	if err != nil {
		return HealthSummary{}, err
	}
	attention := attentionRows(failed, staleDocs, titles, noRetrieval, in.sources, in.signals)
	shown := attention[:min(len(attention), maxAttention)]
	if shown == nil {
		shown = []AttentionItem{}
	}
	out := HealthSummary{
		EnvironmentID: env.EnvironmentID, From: wire.ISO(in.r.From), To: wire.ISO(in.r.To), Turns: w.turns, LastTurnAt: in.lastTurn,
		Tiles: tiles, TurnsByDay: in.turnsByDay, FailedRetrievals: failedRetrievals, ContextDelivered: contextDelivered, IndexLag: in.indexLag,
		DataReceived: activeCollected(in.signals), Attention: shown,
		// Stale documents are read up to the cap: the ones past it are counted, not listed.
		MoreAttention: max(0, len(attention)-maxAttention) + (staleTotal - len(staleDocs)),
		NotMeasured: notMeasuredOf(map[string]bool{
			figStale: tiles.Stale.Status == "unavailable", figMissingRetrieval: tiles.MissingRetrieval.Status == "unavailable",
			figNeverRetrieved: tiles.NeverRetrieved.Status == "unavailable", figFailedTools: tiles.FailedTools.Status == "unavailable",
			figFailedRetrievals: failedRetrievals.Status == "unavailable", figContextDelivered: contextDelivered.Status == "unavailable",
			figIndexLag: in.indexLag.Status == "unavailable",
		}, in.present),
		Data: in.data,
	}
	out.Data.Ingest.LastReceived = lastEventBySide(in.signals)
	out.Data.Freshness = freshnessFigure(in.staleContext, stale, in.days)
	return out, nil
}

// whyOr is the unavailable figure of a reason, or the figure the build gives when there is none.
func whyOr(w *unavailability, build func() Figure[Ratio]) Figure[Ratio] {
	if w != nil {
		return unavailable[Ratio](w.reason, w.unlockedBy, nil)
	}
	return build()
}

// readCapabilitySignals is every signal as the capabilities read gives them, with no ignored attributes and no derived rows.
// The arms are the ones of the same snapshot, already probed by the caller.
func readCapabilitySignals(ctx context.Context, tx db.TenantTx, env db.Environment, arms signalArms) ([]SignalCapability, error) {
	times, err := loadSignalTimes(ctx, tx, env, arms)
	if err != nil {
		return nil, err
	}
	seen := map[Signal]seenOf{}
	for sig, t := range times {
		seen[sig] = seenOf{t.First, t.Last}
	}
	return buildSignals(seen), nil
}

var _ = time.Second
