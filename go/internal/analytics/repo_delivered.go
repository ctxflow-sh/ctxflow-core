package analytics

import (
	"context"
	"fmt"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/db"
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

// deliveredRow is one row of the delivered read: a part of the figures, a span or its parent, or an item of a call.
type deliveredRow struct {
	part                 string
	body                 []byte
	traceID              *string
	turnSpan, spanID     string
	parentSpanID         *string
	seq                  int64
	startedAt, endedAt   *time.Time
	toolKind             *string
	failed               bool
	received, rank       *int32
	itemRef, kind        *string
	textHash             *string
	dropped              *bool
	sourceID, sourceName *string
	// The columns that label a span, and whether it was received in the window; only on a span row.
	turnKind, stepName, llmOperation *string
	inRange                          bool
}

// stepMargin is how long around the window the step spans of its traces are looked for: a step ends, and so arrives,
// after the calls inside it. A trace whose steps arrive outside this margin is not seen as divided by them: the chunks
// and the turns of its steps with no agent can be missing.
const stepMargin = 24 * time.Hour

// readDelivered reads the delivered context of [from, to), one row at a time. The planner cannot count the rows of the
// CTEs, so nested loops are off, and it sorts the item rows of the window.
func readDelivered(ctx context.Context, tx db.TenantTx, env db.Environment, from, to time.Time, row func(deliveredRow) error) error {
	var r deliveredRow
	each := db.Each(tx, func(scan func(dest ...any) error) error {
		r = deliveredRow{}
		if err := scan(&r.part, &r.body, &r.traceID, &r.turnSpan, &r.spanID, &r.parentSpanID, &r.seq, &r.startedAt, &r.endedAt,
			&r.toolKind, &r.failed, &r.received, &r.rank, &r.itemRef, &r.kind, &r.textHash, &r.dropped, &r.sourceID, &r.sourceName,
			&r.turnKind, &r.stepName, &r.llmOperation, &r.inRange); err != nil {
			return err
		}
		return row(r)
	})
	workMem, err := tx.Current(ctx, db.WorkMem(64))
	if err != nil {
		return err
	}
	if err := tx.SetLocal(ctx, db.WorkMem(64)); err != nil {
		return err
	}
	err = withoutNestedLoops(ctx, tx, func() error {
		_, err := New(each).DeliveredWindow(ctx, DeliveredWindowParams{
			ReceivedFloor: env.ReceivedFrom(),
			TenantID:      env.TenantID, ProjectID: env.ProjectID, EnvironmentID: env.EnvironmentID,
			RangeFrom: env.RaiseToFloor(from), RangeTo: to,
			StepsFrom: env.RaiseToFloor(from.Add(-stepMargin)), StepsTo: to.Add(stepMargin),
		})
		return err
	})
	if err != nil {
		return fmt.Errorf("delivered: %w", err)
	}
	return tx.SetLocal(ctx, workMem)
}
