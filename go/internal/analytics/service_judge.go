package analytics

import (
	"context"
	"encoding/json"
	"slices"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/evals"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/db"
)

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
	out := make(map[evals.TurnKey]evals.TurnMaterial, len(keys))
	for _, key := range keys {
		view, ok := turnOfKey(traces, key)
		if !ok {
			continue
		}
		material, ok, err := turnMaterial(ctx, tx, env, view)
		if err != nil {
			return nil, err
		}
		if ok {
			out[key] = material
		}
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
		case callKindOf(c) == "rerank" || callKindOf(c) == "retrieval":
			retrievals = append(retrievals, c)
		case isToolCallSpan(c) && callKindOf(c) == "tool":
			tools = append(tools, c)
		}
	}
	return retrievals, tools
}

// receivedCalls is the retrievals whose evidence the model received. A rerank replaces the retrievals before it that
// it took items from: it returned an item they returned. A retrieval it took nothing from stays, as nothing says the
// model did not get it. calls is in the order of the turn.
func receivedCalls(calls []*DetailSpan, items map[string][]ItemRow) []*DetailSpan {
	reranked := map[string]bool{}
	replaced := map[string]bool{}
	for _, c := range slices.Backward(calls) {
		if callKindOf(c) == "rerank" {
			for _, it := range items[c.SpanID] {
				reranked[it.ItemRef] = true
			}
			continue
		}
		replaced[c.SpanID] = slices.ContainsFunc(items[c.SpanID], func(it ItemRow) bool { return reranked[it.ItemRef] })
	}
	return slices.DeleteFunc(slices.Clone(calls), func(c *DetailSpan) bool { return replaced[c.SpanID] })
}

// evidenceOf is what one retrieval gives the context: its items, or for a call with none, the output it recorded. A
// retrieval that recorded neither is evidence that is missing.
func evidenceOf(c *DetailSpan, items []ItemRow, text ToolCallText) (out []evals.Chunk, cut bool) {
	if len(items) > 0 {
		return chunksOf(items, text)
	}
	if callKindOf(c) == "rerank" && text.Output.State == "not_received" && text.Error.State == "not_received" {
		return nil, false
	}
	return []evals.Chunk{{Source: quoted(callNameOf(c)), Part: toolUseOf("", text).Output}}, false
}

// quoted is a name written by the application: quoted, it cannot break out of its line.
func quoted(name string) string {
	out, err := json.Marshal(name)
	if err != nil {
		return `""`
	}
	return string(out)
}

// turnMaterial is the material of one turn; ok is false when its project is gone.
func turnMaterial(ctx context.Context, tx db.TenantTx, env db.Environment, view TurnView) (evals.TurnMaterial, bool, error) {
	text, ok, err := readTurnText(ctx, tx, env, view)
	if err != nil || !ok {
		return evals.TurnMaterial{}, false, err
	}
	calls := callsOfTurn(view.Trace, view.SpanID)
	calls = calls[:min(len(calls), maxTextCalls)]
	retrievals, tools := judgedCalls(calls)
	// One more than the text shows tells whether a call returned more.
	items, err := loadItems(ctx, tx, env, retrievals, maxItemsPerCall+1)
	if err != nil {
		return evals.TurnMaterial{}, false, err
	}
	byCall := map[string]ToolCallText{}
	for _, c := range text.ToolCalls {
		byCall[c.ToolCallID] = c
	}
	out := evals.TurnMaterial{
		Question: partOf(text.Prompt), Answer: partOf(text.Answer),
		ContextCut: text.ToolCallsTruncated, ToolsCut: text.ToolCallsTruncated,
	}
	for _, c := range receivedCalls(retrievals, items) {
		chunks, cut := evidenceOf(c, items[c.SpanID], byCall[c.SpanID])
		out.Context = append(out.Context, chunks...)
		out.ContextCut = out.ContextCut || cut
	}
	for _, c := range tools {
		out.Tools = append(out.Tools, toolUseOf(callNameOf(c), byCall[c.SpanID]))
	}
	return out, true, nil
}

// chunksOf is the items of a call with their text and source; cut is true when the call returned more than is read.
func chunksOf(items []ItemRow, text ToolCallText) (out []evals.Chunk, cut bool) {
	if len(items) > maxItemsPerCall {
		return nil, true
	}
	content := map[int]TextValue{}
	for _, it := range text.Items {
		content[it.Rank] = it.Content
	}
	for _, it := range items {
		source := it.Declared[declaredSourceID]
		if source == "" {
			source = it.ItemRef
		}
		value, ok := content[it.Rank]
		if !ok {
			value = TextValue{State: "not_received"}
		}
		out = append(out, evals.Chunk{Source: quoted(source), Part: partOf(value)})
	}
	return out, false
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
