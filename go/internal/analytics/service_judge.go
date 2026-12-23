package analytics

import (
	"cmp"
	"context"
	"encoding/json"
	"maps"
	"slices"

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
	// An answer with no text for the person is judged as the empty one it is.
	case (v.State == "stored" || v.State == stateNoText) && v.Text != nil:
		return evals.Part{Text: *v.Text}
	case v.State == "expired":
		return evals.Part{Missing: evals.SkipTextExpired}
	case v.State == "not_received":
		return evals.Part{Missing: evals.SkipTextNotKept}
	}
	return evals.Part{Missing: evals.SkipTextCut}
}

// judgedCalls splits the calls of a turn into its retrievals and reranks, in order, and its tool calls.
func judgedCalls(calls []*DetailSpan) (retrievals, tools []*DetailSpan) {
	for _, c := range calls {
		switch {
		case callKindOf(c) == semconv.ToolKindRerank || callKindOf(c) == semconv.ToolKindRetrieval:
			retrievals = append(retrievals, c)
		case isToolCallSpan(c) && callKindOf(c) == semconv.ToolKindTool:
			tools = append(tools, c)
		}
	}
	return retrievals, tools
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

// saysOutputOnly is whether the output text of a retrieval or a rerank stands for what it gave the model: it did not
// fail, and it recorded no chunk. The output of a retrieval of records counts only when no step left one of them out.
func saysOutputOnly(d turnDelivery, c *DetailSpan) bool {
	rows := d.rows[c.SpanID]
	if callFailed(c) || isSelectionStep(c) && len(rows) > 0 {
		return false
	}
	return !slices.ContainsFunc(rows, func(r deliveryRow) bool {
		return r.Key.Kind == chunkKind || d.result.of(r.Key).State == deliveryDiscarded
	})
}

// outputOf is the output of a call whose output stands for its items; false when it has none and that is no gap: a rerank
// or a retrieval of records that recorded no text, or a retrieval beside delivered chunks of a turn with steps.
func outputOf(ctx turnContext, c *DetailSpan, text ToolCallText) (evals.Chunk, bool) {
	silent := text.Output.State == "not_received"
	if silent && (isSelectionStep(c) || ctx.delivery.returnedItems(c) || ctx.delivery.hasSteps() && len(ctx.items) > 0) {
		return evals.Chunk{}, false
	}
	return evals.Chunk{Source: quoted(callNameOf(c)), Part: partOf(text.Output)}, true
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
		retrievals, _ := judgedCalls(wants[i].calls)
		wants[i].context = deliveries[i].contextOf(judgedItems(deliveries[i], retrievals), contextLimits{maxItemsPerCall, maxItemRows})
	}
	scope := textScope{env: env, liveFrom: liveFrom}
	texts, err := scope.findTexts(ctx, tx, wants)
	if err != nil {
		return nil, err
	}
	fetched := map[int64]bool{}
	for _, f := range texts {
		maps.Copy(fetched, withinBudget(liveRows(f.rows())))
	}
	values, _, err := scope.values(ctx, tx, sortedIDs(fetched), nil, false)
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

// materialOf is the material of one turn from its texts.
func materialOf(w turnWant, f turnFound, items []shownItem, show shownTexts) evals.TurnMaterial {
	cut := len(w.every) > maxTextCalls
	out := evals.TurnMaterial{
		Question: partOf(show.question(f.prompt)), Answer: partOf(show.answer(f.answer)), ContextCut: cut || w.context.cut, ToolsCut: cut,
	}
	byCall := map[string]ToolCallText{}
	for _, c := range f.calls {
		byCall[c.id] = show.call(c)
	}
	retrievals, tools := judgedCalls(w.calls)
	// Without steps the chunks go in the order of the calls; an output that stands for one has its place among them.
	var chunks []placedChunk
	for _, item := range items {
		chunks = append(chunks, placedChunk{item.source.call, evals.Chunk{
			Source: quoted(cmp.Or(item.Declared[declaredSourceID], item.ItemRef)), Part: partOf(show.text(item.f)),
		}})
	}
	for _, c := range retrievals {
		if !saysOutputOnly(w.context.delivery, c) {
			continue
		}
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
		out.Tools = append(out.Tools, toolUseOf(callNameOf(c), byCall[c.SpanID]))
	}
	return out
}

// placedChunk is a chunk of the context with the call that gave it.
type placedChunk struct {
	call  *DetailSpan
	chunk evals.Chunk
}

// toolUseOf is one tool call: its input when one was recorded, and its result, or else its error.
func toolUseOf(name string, text ToolCallText) evals.ToolUse {
	out := evals.ToolUse{Name: name, Output: partOf(text.Output)}
	if text.Output.State == "not_received" && text.Error.State != "not_received" {
		out.Output = partOf(text.Error)
	}
	if text.Input.State != "not_received" {
		in := partOf(text.Input)
		out.Input = &in
	}
	return out
}
