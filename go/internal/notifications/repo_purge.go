package notifications

import (
	"context"
	"fmt"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/db"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/wire"
)

// What is kept: the newest events of each organization, of the instance and of each user (their personal ones), and the
// receipts of conditions that changed in the last days.
const (
	organizationEventsKept = 500
	instanceEventsKept     = 200
	userEventsKept         = 100
	conditionReceiptDays   = 180
)

// purgeEvents deletes up to limit rows of what is past keeping and returns how many it deleted.
func purgeEvents(ctx context.Context, tx db.Unscoped, limit int) (int64, error) {
	n, err := New(db.Q(tx)).PurgeNotifications(ctx, PurgeNotificationsParams{
		RowLimit: wire.Int32(limit), TenantMax: organizationEventsKept, InstanceMax: instanceEventsKept,
		UserMax: userEventsKept, ReceiptDays: conditionReceiptDays,
	})
	if err != nil {
		return 0, fmt.Errorf("purge notifications: %w", err)
	}
	return n, nil
}
