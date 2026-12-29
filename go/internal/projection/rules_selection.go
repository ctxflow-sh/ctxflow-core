package projection

import (
	"regexp"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/operationaccess"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/wire"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/semconv"
)

// A selection step (a rerank or a select tool call) receives items and passes on some of them. What it passed on are
// its `ctxflow.retrieval.item_*` items; what it received are the `ctxflow.selection.input_*` lists. The received items
// it did not pass on are rows of `span_document` marked dropped. Pure and per span.

// selectionColumns are the `selection_*` columns of `span`: all null unless the span is a selection step.
type selectionColumns struct {
	SelectionName   *string `json:"selection_name"`
	SelectionReason *string `json:"selection_reason"`
	// SelectionReceived is how many distinct items the step received; nil when it did not say, or said it incompletely.
	SelectionReceived *int32 `json:"selection_received"`
}

// isSelectionKind reports whether a tool kind is a selection step.
func isSelectionKind(kind *string) bool {
	return kind != nil && (*kind == semconv.ToolKindRerank || *kind == semconv.ToolKindSelect)
}

// selectionRecordSource is the data source whose records a select step handles; "" for every other span.
func selectionRecordSource(a *Attributes, kind *string) string {
	source := a.textValue(semconv.DataSource)
	if kind == nil || *kind != semconv.ToolKindSelect || operationaccess.JSTrim(source) == "" {
		return ""
	}
	return source
}

// receivedItems are the distinct items a selection step received (the first of a ref wins), in input order; said is
// false when the step gave neither ids nor hashes of them.
func receivedItems(a *Attributes, spanID, recordSource string) (items []documentRow, said bool) {
	lists := itemLists{recordSource: recordSource}
	ids, hasIDs := jsonList(a, semconv.SelectionInputIDs)
	hashes, hasHashes := jsonList(a, semconv.SelectionInputHashes)
	lists.ids, lists.hashes = ids, hashes
	lists.scores, _ = jsonList(a, semconv.SelectionInputScores)
	lists.metadata, _ = jsonList(a, semconv.SelectionInputMetadata)
	seen := map[string]struct{}{}
	for j := range lists.count() {
		item := lists.itemRow(spanID, j)
		if _, dup := seen[item.ItemRef]; dup {
			continue
		}
		seen[item.ItemRef] = struct{}{}
		items = append(items, item)
	}
	return items, hasIDs || hasHashes
}

// keptIsSaid reports whether the step said what it passed on, by ids or by text hashes. On a select step an empty list
// says that it kept nothing; on a rerank an empty or absent list says nothing.
func keptIsSaid(a *Attributes, kind string) bool {
	if kind != semconv.ToolKindSelect {
		return returnedLists(a, "").count() > 0
	}
	_, hasIDs := jsonList(a, semconv.RetrievalItemIDs)
	_, hasHashes := jsonList(a, semconv.RetrievalItemHashes)
	return hasIDs || hasHashes
}

// postprocessorSpan is the span name of a LlamaIndex postprocessor in OpenInference: its class and the method.
var postprocessorSpan = regexp.MustCompile(`^(.+)\._?a?postprocess_nodes$`)

// postprocessorOf is the class in the span name of a LlamaIndex postprocessor, the name that the ctxflow SDK gives to
// the same step; nil for any other span.
func postprocessorOf(spanName string) *string {
	if m := postprocessorSpan.FindStringSubmatch(spanName); m != nil {
		return new(boundName(m[1]))
	}
	return nil
}

// selectionNamesOf are the name and the reason of a selection step, with nothing on its items. They are all that is known
// of a step that sent its documents as one attribute each and lost some attributes: neither list can be trusted, as
// nothing says which documents are missing.
func selectionNamesOf(a *Attributes, spanName string) selectionColumns {
	c := selectionColumns{
		SelectionName: boundNameOf(a, semconv.SelectionName), SelectionReason: boundNameOf(a, semconv.SelectionReason),
	}
	if c.SelectionName == nil {
		c.SelectionName = postprocessorOf(spanName)
	}
	return c
}

// selectionOf are the selection columns of a selection step and its document rows: kept, followed by one dropped row
// per received item that is not kept, when the step said both sides and did not fail. A kept item that is not among
// the received ones means the received list is incomplete (a client drops attributes over its limit): the step is then
// taken as not having said what it received.
func selectionOf(a *Attributes, spanID, spanName, kind, status string, kept []documentRow) (selectionColumns, []documentRow) {
	c := selectionNamesOf(a, spanName)
	recordSource := selectionRecordSource(a, &kind)
	received, said := receivedItems(a, spanID, recordSource)
	if !said || !allReceived(a, kept, received) {
		return c, kept
	}
	c.SelectionReceived = new(wire.Int32(len(received)))
	if status == "error" || !keptIsSaid(a, kind) {
		return c, kept
	}
	taken := map[string]struct{}{}
	rank := 0
	for _, item := range kept {
		taken[item.ItemRef] = struct{}{}
		rank = max(rank, item.Rank+1)
	}
	for _, item := range received {
		if _, ok := taken[item.ItemRef]; ok {
			continue
		}
		item.Rank, item.Dropped = rank, true
		rank++
		kept = append(kept, item)
	}
	return c, kept
}

// allReceived reports whether every passed-on item (`ctxflow.retrieval.item_*`) is one of the received ones. An item
// with neither an id nor a text cannot be matched, so it never is.
func allReceived(a *Attributes, kept, received []documentRow) bool {
	refs := make(map[string]struct{}, len(received))
	for _, item := range received {
		if item.Identified || item.TextHash != nil {
			refs[item.ItemRef] = struct{}{}
		}
	}
	// The item rows lead the kept rows; the record rows of `ctxflow.data.record_ids` follow them.
	for _, item := range kept[:min(returnedLists(a, "").count(), len(kept))] {
		if _, ok := refs[item.ItemRef]; !ok {
			return false
		}
	}
	return true
}
