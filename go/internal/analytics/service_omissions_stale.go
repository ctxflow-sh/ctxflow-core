package analytics

import (
	"context"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/db"
)

// The `stale_context` omissions of some turns: the retrieved items whose source was deleted or changed when they were
// retrieved. The verdicts come from the lineage engine through the seam of lineage_iface.go.

// evaluateFunc judges retrieved items (evaluateItems; a test double in a throwaway test).
type evaluateFunc func(ctx context.Context, tx db.TenantTx, env db.Environment, items []LineageItem) ([]EvaluatedItem, error)

// staleOmissionsOf is the `stale_context` omissions of the turns, by turn ref. The turns that need none are absent.
func staleOmissionsOf(ctx context.Context, tx db.TenantTx, env db.Environment, views []TurnView) (map[string][]Omission, error) {
	stale, err := staleItemsOf(ctx, tx, env, views, evaluateItems)
	if err != nil {
		return nil, err
	}
	out := make(map[string][]Omission, len(stale))
	for _, v := range views {
		for _, s := range stale[v.Ref] {
			out[v.Ref] = append(out[v.Ref], staleOmissionOf(v, s))
		}
	}
	return out, nil
}

// itemOwner is the turn and the call that an item of the judged list belongs to.
type itemOwner struct {
	ref        string
	callSpanID string
}

// staleItemsOf is the stale items of the turns by turn ref: one per chunk of a turn (the one that declares the most),
// judged at the start of its call. A synthesized turn with no client call has none. The items of all the turns are
// judged together, so the events are read once.
func staleItemsOf(ctx context.Context, tx db.TenantTx, env db.Environment, views []TurnView, evaluate evaluateFunc) (map[string][]staleItem, error) {
	out := map[string][]staleItem{}
	type turn struct {
		v     TurnView
		calls []*DetailSpan
	}
	var wanted []turn
	var all []*DetailSpan
	for _, v := range views {
		calls := callsOfTurn(v.Trace, v.SpanID)
		if v.Turn.Turn && !anyClientCall(calls) {
			continue
		}
		wanted = append(wanted, turn{v, calls})
		all = append(all, calls...)
	}
	items, err := loadItems(ctx, tx, env, all, maxItemsPerCall)
	if err != nil {
		return nil, err
	}
	var subjects []LineageItem
	var owners []itemOwner
	for _, w := range wanted {
		for _, d := range bestCallPerItem(w.calls, items) {
			subjects = append(subjects, lineageItemOf(d, w.v.Turn.StartedAt))
			owners = append(owners, itemOwner{ref: w.v.Ref, callSpanID: d.call.SpanID})
		}
	}
	if len(subjects) == 0 {
		return out, nil
	}
	evaluated, err := evaluate(ctx, tx, env, subjects)
	if err != nil {
		return nil, err
	}
	for n, ev := range evaluated {
		if ev.Verdict.SourceState != "stale" {
			continue
		}
		o := owners[n]
		out[o.ref] = append(out[o.ref], staleItem{
			ItemRef: subjects[n].ItemRef, CallSpanID: o.callSpanID, ReasonCode: ev.Verdict.SourceReasonCode, Seqs: ev.Verdict.EvidenceSeqs,
		})
	}
	return out, nil
}

// anyClientCall is whether some call is a client side call.
func anyClientCall(calls []*DetailSpan) bool {
	for _, c := range calls {
		if isClientCall(c) {
			return true
		}
	}
	return false
}
