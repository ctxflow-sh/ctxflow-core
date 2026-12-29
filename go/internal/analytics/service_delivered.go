package analytics

import (
	"context"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/db"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/slicesx"
)

// loadDelivered reads the items delivered in [from, to): the totals and the documents delivered most.
func loadDelivered(ctx context.Context, tx db.TenantTx, env db.Environment, from, to time.Time) (deliveredTotals, []deliveredDoc, error) {
	read := newDeliveredRead()
	if err := readDelivered(ctx, tx, env, from, to, read.take); err != nil {
		return deliveredTotals{}, nil, err
	}
	totals, docs := read.figures()
	return totals, slicesx.NonNil(docs), nil
}
