package analytics

import (
	"context"
	"fmt"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/db"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/slicesx"
)

// deliveredTotals are the totals of the items delivered in a window.
type deliveredTotals struct {
	Turns   int   `json:"turns"`
	Chunks  int   `json:"chunks"`
	Buckets []int `json:"buckets"`
}

// deliveredDoc is a document with the chunks delivered from it.
type deliveredDoc struct {
	SourceID  string  `json:"source_id"`
	Title     *string `json:"title"`
	Delivered int     `json:"delivered"`
	Turns     int     `json:"turns"`
}

// ruledTurn is a turn that the delivery rule counts, with the span row ids of its calls. TurnSpan is "" for the turn of
// a whole trace.
type ruledTurn struct {
	TurnSpan string  `json:"turn_span"`
	Calls    []int64 `json:"calls"`
}

// windowDelivery is the figures of the turns that need no rule, and the turns that do.
type windowDelivery struct {
	totals deliveredTotals
	docs   []deliveredDoc
	ruled  []ruledTurn
}

// loadDeliveredWindow reads the delivered figures of [from, to).
func loadDeliveredWindow(ctx context.Context, tx db.TenantTx, env db.Environment, from, to time.Time) (windowDelivery, error) {
	var out windowDelivery
	rows, err := New(db.Q(tx)).DeliveredWindow(ctx, DeliveredWindowParams{
		ReceivedFloor: env.ReceivedFrom(),
		TenantID:      env.TenantID, ProjectID: env.ProjectID, EnvironmentID: env.EnvironmentID,
		RangeFrom: env.RaiseToFloor(from), RangeTo: to,
	})
	if err != nil {
		return out, fmt.Errorf("delivered window: %w", err)
	}
	parts := slicesx.Map(rows, func(r DeliveredWindowRow) partRow { return partRow(r) })
	if out.totals, out.docs, err = splitParts[deliveredTotals, deliveredDoc]("delivered", "doc", parts); err != nil {
		return out, err
	}
	_, out.ruled, err = splitParts[deliveredTotals, ruledTurn]("delivered", "turn", parts)
	return out, err
}

// loadDeliveredCalls reads these calls, by span row id.
func loadDeliveredCalls(ctx context.Context, tx db.TenantTx, env db.Environment, ids []int64) (map[int64]DeliveredCallsRow, error) {
	rows, err := New(db.Q(tx)).DeliveredCalls(ctx, DeliveredCallsParams{
		ReceivedFloor: env.ReceivedFrom(),
		TenantID:      env.TenantID, ProjectID: env.ProjectID, EnvironmentID: env.EnvironmentID, SpanIds: ids,
	})
	if err != nil {
		return nil, fmt.Errorf("delivered calls: %w", err)
	}
	out := make(map[int64]DeliveredCallsRow, len(rows))
	for _, r := range rows {
		out[r.ID] = r
	}
	return out, nil
}

// loadDeliveredItems reads the item rows of these calls, by span row id.
func loadDeliveredItems(ctx context.Context, tx db.TenantTx, env db.Environment, ids []int64) (map[int64][]DeliveredItemsRow, error) {
	rows, err := New(db.Q(tx)).DeliveredItems(ctx, DeliveredItemsParams{
		TenantID: env.TenantID, ProjectID: env.ProjectID, EnvironmentID: env.EnvironmentID,
		SpanIds: ids,
	})
	if err != nil {
		return nil, fmt.Errorf("delivered items: %w", err)
	}
	out := make(map[int64][]DeliveredItemsRow, len(ids))
	for _, r := range rows {
		out[r.SpanID] = append(out[r.SpanID], r)
	}
	return out, nil
}

// loadDeliveredParents reads the parent of every span of these traces.
func loadDeliveredParents(ctx context.Context, tx db.TenantTx, env db.Environment, traces []string) (map[spanAt]*string, error) {
	rows, err := New(db.Q(tx)).DeliveredParents(ctx, DeliveredParentsParams{
		ReceivedFloor: env.ReceivedFrom(),
		TenantID:      env.TenantID, ProjectID: env.ProjectID, EnvironmentID: env.EnvironmentID, TraceIds: traces,
	})
	if err != nil {
		return nil, fmt.Errorf("delivered parents: %w", err)
	}
	out := make(map[spanAt]*string, len(rows))
	for _, r := range rows {
		out[spanAt{r.TraceID, r.SpanID}] = r.ParentSpanID
	}
	return out, nil
}
