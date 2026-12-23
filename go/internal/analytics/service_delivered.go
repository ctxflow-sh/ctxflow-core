package analytics

import (
	"cmp"
	"context"
	"slices"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/db"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/slicesx"
)

// deliveredTurnBatch is how many turns are read at once, so that the rows held in memory stay bounded.
const deliveredTurnBatch = 500

// loadDelivered reads the items delivered in [from, to): the totals and the documents delivered most.
func loadDelivered(ctx context.Context, tx db.TenantTx, env db.Environment, from, to time.Time) (deliveredTotals, []deliveredDoc, error) {
	window, err := loadDeliveredWindow(ctx, tx, env, from, to)
	if err != nil {
		return deliveredTotals{}, nil, err
	}
	// Row ids follow the arrival of the spans, so that each batch reads rows that are stored together.
	slices.SortFunc(window.ruled, func(a, b ruledTurn) int { return cmp.Compare(slices.Min(a.Calls), slices.Min(b.Calls)) })
	sum := newDeliveredSum()
	for turns := range slices.Chunk(window.ruled, deliveredTurnBatch) {
		if err := addRuledTurns(ctx, tx, env, turns, sum); err != nil {
			return window.totals, nil, err
		}
	}
	return window.totals, slicesx.NonNil(sum.addTo(&window.totals, window.docs)), nil
}

// addRuledTurns counts these turns one at a time.
func addRuledTurns(ctx context.Context, tx db.TenantTx, env db.Environment, ruled []ruledTurn, sum *deliveredSum) error {
	var ids []int64
	for _, t := range ruled {
		ids = append(ids, t.Calls...)
	}
	rows, err := loadDeliveredCalls(ctx, tx, env, ids)
	if err != nil {
		return err
	}
	items, err := loadDeliveredItems(ctx, tx, env, ids)
	if err != nil {
		return err
	}
	turns := slicesx.Map(ruled, func(t ruledTurn) callsOfRuledTurn {
		return callsOfRuledTurn{turnSpan: t.TurnSpan, calls: slicesx.Map(t.Calls, func(id int64) DeliveredCallsRow { return rows[id] })}
	})
	parents, err := parentsOfCalls(ctx, tx, env, turns)
	if err != nil {
		return err
	}
	for _, t := range turns {
		var turn deliveredTurn
		for _, c := range t.calls {
			turn.add(c, items[c.ID], parents)
		}
		sum.count(turn)
	}
	return nil
}

// parentsOfCalls are the parent of every call, and of every other span of the traces where the chain goes further.
func parentsOfCalls(ctx context.Context, tx db.TenantTx, env db.Environment, turns []callsOfRuledTurn) (map[spanAt]*string, error) {
	out := map[spanAt]*string{}
	if traces := chainedTraces(turns); len(traces) > 0 {
		var err error
		if out, err = loadDeliveredParents(ctx, tx, env, traces); err != nil {
			return nil, err
		}
	}
	for _, t := range turns {
		for _, c := range t.calls {
			out[spanAt{c.TraceID, c.SpanID}] = c.ParentSpanID
		}
	}
	return out, nil
}
