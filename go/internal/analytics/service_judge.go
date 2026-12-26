package analytics

import (
	"cmp"
	"context"
	"encoding/json"
	"maps"
	"slices"
	"strings"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/evals"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/db"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/semconv"
)

// chunkKind is the kind of an item that is a chunk of a document, not a record.
const chunkKind = "chunk"

// What of a turn a judge may read: the same texts the turn page shows.

var _ evals.TurnReader = (*Service)(nil)

// ReadTurns returns the material of the turns, in the transaction of the caller. A key with no turn is absent.
func (s *Service) ReadTurns(ctx context.Context, tx db.TenantTx, env db.Environment, keys []evals.TurnKey) (map[evals.TurnKey]evals.TurnMaterial, error) {
	ids := make([]string, len(keys))
	for i, k := range keys {
		ids[i] = k.TraceID
	}
	traces, err := loadDetailTraces(ctx, tx, env, ids)
	if err != nil {
		return nil, err
	}
	var found []evals.TurnKey
	var views []TurnView
	for _, key := range keys {
		if view, ok := turnOfKey(traces, key); ok {
			found, views = append(found, key), append(views, view)
		}
	}
	materials, err := turnMaterials(ctx, tx, env, views)
	if err != nil {
		return nil, err
	}
	out := make(map[evals.TurnKey]evals.TurnMaterial, len(keys))
	for i, material := range materials {
		out[found[i]] = material
	}
	return out, nil
}

// turnOfKey is the turn a key names: the one of its span, or the first of its trace.
func turnOfKey(traces map[string]*DetailTrace, key evals.TurnKey) (TurnView, bool) {
	t, ok := traces[key.TraceID]
	if !ok {
		return TurnView{}, false
	}
	for _, v := range turnViewsOf(t) {
		if key.SpanID == "" || v.SpanID == key.SpanID {
			return v, true
		}
	}
	return TurnView{}, false
}

// partOf is a shown text as a judge takes it: whole, or why it is missing.
func partOf(v TextValue) evals.Part {
	switch {
	case (v.State == "stored" || v.State == stateNoText) && v.Text != nil:
		return evals.Part{Text: *v.Text}
	case v.State == "expired":
		return evals.Part{Missing: evals.SkipTextExpired}
	case v.State == stateNotReceived:
		return evals.Part{Missing: evals.SkipTextNotKept}
	}
	return evals.Part{Missing: evals.SkipTextCut}
}

// judgedCalls splits the calls of a turn into its retrievals and its tool calls, each in order. A tool that read records
// is both: it is stored as a retrieval. A tool call is its span, then the other spans of the same call that read the
// records. A selection step is neither.
func judgedCalls(d turnDelivery, calls []*DetailSpan) (retrievals []*DetailSpan, tools [][]*DetailSpan) {
	keys := logicalKeys(calls)
	keyOf := func(c *DetailSpan) string { return cmp.Or(keys[c.SpanID], c.SpanID) }
	readers := map[string][]*DetailSpan{}
	plain := map[string]bool{}
	for _, c := range calls {
		switch {
		case callKindOf(c) == semconv.ToolKindTool:
			plain[keyOf(c)] = true
		case callKindOf(c) == semconv.ToolKindRetrieval && d.isRecordTool(c):
			readers[keyOf(c)] = append(readers[keyOf(c)], c)
		}
	}
	for _, c := range calls {
		switch key := keyOf(c); callKindOf(c) {
		case semconv.ToolKindTool:
			tools = append(tools, append([]*DetailSpan{c}, readers[key]...))
		case semconv.ToolKindRetrieval:
			retrievals = append(retrievals, c)
			if same := readers[key]; !plain[key] && len(same) > 0 && same[0] == c {
				tools = append(tools, same)
			}
		}
	}
	return retrievals, tools
}

// isRecordTool is whether a retrieval is a call of a named tool that returned something else than chunks: records, or
// nothing. The text of one that returned chunks also holds those that a step left out.
func (d turnDelivery) isRecordTool(c *DetailSpan) bool {
	rows := d.rows[c.SpanID]
	return isToolCallSpan(c) && (len(rows) == 0 || slices.ContainsFunc(rows, func(r deliveryRow) bool { return r.Key.Kind != chunkKind }))
}

// judgedItems are the chunks of a turn that reached the model through a retrieval or a selection step. A record has no
// text of its own: it is no chunk. What only a tool returned is in the result of the tool.
func judgedItems(d turnDelivery, retrievals []*DetailSpan) []sourcedItem {
	retrieved := map[itemKey]bool{}
	for _, s := range d.spans {
		if s.failedStep() || callKindOf(d.in.trace.ByID[s.SpanID]) == semconv.ToolKindTool {
			continue
		}
		for _, row := range s.Rows {
			if !row.Dropped {
				retrieved[d.result.canonical(row.Key)] = true
			}
		}
	}
	return slices.DeleteFunc(slices.Clone(d.received(retrievals)), func(item sourcedItem) bool {
		return item.Key.Kind != chunkKind || !retrieved[item.Key]
	})
}

// outputOf is the output text of a retrieval that stands for what it gave the model; false when there is none: it failed,
// it recorded chunks, a step received from it, as then the model got what the step passed on, or it is a part of a
// retrieval that recorded the chunks, or the other way round. A missing text is no gap when the retrieval recorded records, which have none, or beside the chunks that the steps of a turn delivered.
func outputOf(ctx turnContext, c *DetailSpan, text ToolCallText) (evals.Chunk, bool) {
	rows := ctx.delivery.rows[c.SpanID]
	if callFailed(c) || ctx.delivery.result.Taken[c.SpanID] || ctx.delivery.repeatsChunks(c) ||
		hasChunks(rows) {
		return evals.Chunk{}, false
	}
	if text.Output.State == stateNotReceived && (len(rows) > 0 || ctx.delivery.hasSteps() && len(ctx.items) > 0) {
		return evals.Chunk{}, false
	}
	return evals.Chunk{Source: quoted(shownCallName(c)), Part: partOf(text.Output)}, true
}

// quoted is a name written by the application: quoted, it cannot break out of its line.
func quoted(name string) string {
	out, err := json.Marshal(name)
	if err != nil {
		return `""`
	}
	return string(out)
}

// turnMaterials is the material of each turn, all read at once; none when their project is gone.
func turnMaterials(ctx context.Context, tx db.TenantTx, env db.Environment, views []TurnView) ([]evals.TurnMaterial, error) {
	if len(views) == 0 {
		return nil, nil
	}
	_, _, liveFrom, ok, err := loadTextSettings(ctx, tx, env)
	if err != nil || !ok {
		return nil, err
	}
	deliveries, err := loadDeliveries(ctx, tx, env, views)
	if err != nil {
		return nil, err
	}
	wants := make([]turnWant, len(views))
	for i, v := range views {
		wants[i] = wantOf(v, nil)
		retrievals, _ := judgedCalls(deliveries[i], wants[i].calls)
		wants[i].context = deliveries[i].contextOf(judgedItems(deliveries[i], retrievals), contextLimits{maxItemRows, maxItemRows})
	}
	scope := textScope{env: env, liveFrom: liveFrom}
	texts, err := scope.findTexts(ctx, tx, wants, maxResponseTextBytes)
	if err != nil {
		return nil, err
	}
	fetched, read := map[int64]bool{}, map[int64]string{}
	var rows []*textRow
	for _, f := range texts {
		live, ids := f.fetched()
		maps.Copy(read, f.read)
		rows = append(rows, live...)
		maps.Copy(fetched, ids)
	}
	values, err := scope.valuesBeyond(ctx, tx, rows, fetched, read)
	if err != nil {
		return nil, err
	}
	items, err := loadShownItems(ctx, tx, env, texts)
	if err != nil {
		return nil, err
	}
	out := make([]evals.TurnMaterial, len(views))
	for i, w := range wants {
		out[i] = materialOf(w, texts[i], items[i], shownTexts{values: values, fetched: fetched})
	}
	return out, nil
}

// messagePart is partOf for the question or the answer of a turn: one with no text has nothing to judge.
func messagePart(v TextValue) evals.Part {
	p := partOf(v)
	if p.Missing == "" && strings.TrimSpace(p.Text) == "" {
		return evals.Part{Missing: evals.SkipNoText}
	}
	return p
}

// materialOf is the material of one turn from its texts.
func materialOf(w turnWant, f turnFound, items []shownItem, show shownTexts) evals.TurnMaterial {
	cut := len(w.every) > maxTextCalls
	out := evals.TurnMaterial{
		Question: messagePart(show.question(f.prompt)), Answer: messagePart(show.answer(f.answer)), ContextCut: cut || w.context.cut, ToolsCut: cut,
	}
	byCall := map[string]ToolCallText{}
	for _, c := range f.calls {
		byCall[c.id] = show.call(c)
	}
	retrievals, tools := judgedCalls(w.context.delivery, w.calls)
	// Without steps the chunks go in the order of the calls; an output that stands for one has its place among them.
	var chunks []placedChunk
	first := w.context.delivery.firstCalls(retrievals)
	for i, item := range items {
		chunks = append(chunks, placedChunk{first[w.context.items[i].key].call, evals.Chunk{
			Source: quoted(cmp.Or(item.Declared[declaredSourceID], item.ItemRef)), Part: partOf(show.text(item.f)),
		}})
	}
	for _, c := range retrievals {
		if chunk, ok := outputOf(w.context, c, byCall[c.SpanID]); ok {
			chunks = append(chunks, placedChunk{c, chunk})
		}
	}
	if !w.context.delivery.hasSteps() {
		slices.SortStableFunc(chunks, func(a, b placedChunk) int { return compareCalls(a.call, b.call) })
	}
	for _, c := range chunks {
		out.Context = append(out.Context, c.chunk)
	}
	for _, c := range tools {
		texts := make([]ToolCallText, len(c))
		for i, span := range c {
			texts[i] = byCall[span.SpanID]
		}
		out.Tools = append(out.Tools, toolUseOf(callNameOf(c[0]), texts))
	}
	return out
}

// placedChunk is a chunk of the context with the call that gave it.
type placedChunk struct {
	call  *DetailSpan
	chunk evals.Chunk
}

// toolUseOf is one tool call from the texts of its spans: its input when one was recorded, and its result, or else its
// error.
func toolUseOf(name string, texts []ToolCallText) evals.ToolUse {
	inputs, results := make([]TextValue, len(texts)), make([]TextValue, len(texts))
	for i, text := range texts {
		inputs[i], results[i] = text.Input, text.Output
		if text.Output.State == stateNotReceived && text.Error.State != stateNotReceived {
			results[i] = text.Error
		}
	}
	out := evals.ToolUse{Name: quoted(name), Output: partOf(bestText(results))}
	if input := bestText(inputs); input.State != stateNotReceived {
		out.Input = new(partOf(input))
	}
	return out
}

// bestText is the first of these values that is whole, else the first that was received, else the first.
func bestText(values []TextValue) TextValue {
	at := slices.IndexFunc(values, func(v TextValue) bool { return partOf(v).Missing == "" })
	if at < 0 {
		at = max(0, slices.IndexFunc(values, func(v TextValue) bool { return v.State != stateNotReceived }))
	}
	return values[at]
}
