package alerts

import (
	"context"
	"errors"
	"fmt"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/apierr"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/db"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/lookup"
)

const (
	channelNotFound  = "Alert channel not found"
	channelNameTaken = "The project has an alert channel with this name"
)

// queryChannels returns the channels of a project, oldest first.
func queryChannels(ctx context.Context, tx db.TenantTx, p ListChannelsParams) ([]AlertChannel, error) {
	return db.Queried(ctx, "list alert channels", New(db.Q(tx)).ListChannels, p)
}

func queryLastDeliveries(ctx context.Context, tx db.TenantTx, p LastDeliveriesParams) ([]AlertDelivery, error) {
	return db.Queried(ctx, "read last deliveries", New(db.Q(tx)).LastDeliveries, p)
}

// holdChannel holds one channel of the project until the transaction ends, or is NOT_FOUND.
func holdChannel(ctx context.Context, tx db.TenantTx, p LockChannelParams) (AlertChannel, error) {
	row, err := New(db.Q(tx)).LockChannel(ctx, p)
	if errors.Is(err, db.ErrNoRows) {
		return row, apierr.NewNotFound(channelNotFound)
	}
	return row, db.Wrap(err, "get alert channel")
}

// keepChannels is the channels of the project among p.Ids, which cannot be deleted until the transaction ends.
func keepChannels(ctx context.Context, tx db.TenantTx, p HoldChannelsParams) ([]string, error) {
	return db.Queried(ctx, "hold alert channels", New(db.Q(tx)).HoldChannels, p)
}

func tallyChannels(ctx context.Context, tx db.TenantTx, p CountChannelsParams) (int64, error) {
	return db.Queried(ctx, "count alert channels", New(db.Q(tx)).CountChannels, p)
}

// addChannel inserts a channel; a name the project has is a CONFLICT.
func addChannel(ctx context.Context, tx db.TenantTx, p InsertChannelParams) (AlertChannel, error) {
	row, err := New(db.Q(tx)).InsertChannel(ctx, p)
	return row, channelWriteError(err, "insert alert channel")
}

func changeChannel(ctx context.Context, tx db.TenantTx, p UpdateChannelParams) error {
	return channelWriteError(New(db.Q(tx)).UpdateChannel(ctx, p), "update alert channel")
}

func channelWriteError(err error, what string) error {
	if err == nil {
		return nil
	}
	if constraint, ok := db.UniqueViolation(err); ok && constraint == "alert_channel_name_uq" {
		return apierr.NewConflict(channelNameTaken)
	}
	return fmt.Errorf("%s: %w", what, err)
}

func dropChannel(ctx context.Context, tx db.TenantTx, p DeleteChannelParams) error {
	n, err := New(db.Q(tx)).DeleteChannel(ctx, p)
	return lookup.Affected(n, err, "delete alert channel", apierr.NewNotFound(channelNotFound))
}

// queryVerifiedMembers is the members among the users that can get email.
func queryVerifiedMembers(ctx context.Context, tx db.TenantTx, p VerifiedMembersParams) ([]VerifiedMembersRow, error) {
	return db.Queried(ctx, "read recipients", New(db.Q(tx)).VerifiedMembers, p)
}

func readProjectName(ctx context.Context, tx db.TenantTx, p ProjectNameParams) (string, error) {
	return db.Queried(ctx, "read project name", New(db.Q(tx)).ProjectName, p)
}

// keepRuleChannels is the channels of a rule, which cannot be deleted until the transaction ends: one deleted at the
// same time is left out, and does not fail the deliveries of the others.
func keepRuleChannels(ctx context.Context, tx db.TenantTx, p HoldRuleChannelsParams) ([]string, error) {
	return db.Queried(ctx, "hold rule channels", New(db.Q(tx)).HoldRuleChannels, p)
}

// replaceRuleChannels makes ids the channels of the rule.
func replaceRuleChannels(ctx context.Context, tx db.TenantTx, p AddRuleChannelsParams) error {
	q := New(db.Q(tx))
	if err := q.ClearRuleChannels(ctx, ClearRuleChannelsParams{TenantID: p.TenantID, ProjectID: p.ProjectID, RuleID: p.RuleID}); err != nil {
		return db.Wrap(err, "clear rule channels")
	}
	return db.Wrap(q.AddRuleChannels(ctx, p), "add rule channels")
}

func addDelivery(ctx context.Context, tx db.TenantTx, p InsertDeliveryParams) error {
	return db.Wrap(New(db.Q(tx)).InsertDelivery(ctx, p), "insert delivery")
}

// queryDueDeliveries is the deliveries of every organization that are due, oldest due first.
func queryDueDeliveries(ctx context.Context, tx db.Unscoped, limit int32) ([]DueDeliveriesRow, error) {
	return db.Queried(ctx, "read due deliveries", New(db.Q(tx)).DueDeliveries, limit)
}

// holdDueDelivery holds a delivery to send; false when it is no longer due or another sender has it.
func holdDueDelivery(ctx context.Context, tx db.TenantTx, p LockDueDeliveryParams) (AlertDelivery, bool, error) {
	row, err := New(db.Q(tx)).LockDueDelivery(ctx, p)
	return lookup.Found(row, err, "lock due delivery")
}

// readDeliveryOrder is whether the order of the messages of the episode lets a delivery be sent now.
func readDeliveryOrder(ctx context.Context, tx db.TenantTx, p DeliveryOrderParams) (DeliveryOrderRow, error) {
	return db.Queried(ctx, "read delivery order", New(db.Q(tx)).DeliveryOrder, p)
}

// closeBreachMessages closes the unsent breach messages of an episode that ended.
func closeBreachMessages(ctx context.Context, tx db.TenantTx, p SupersedeDeliveriesParams) error {
	return db.Wrap(New(db.Q(tx)).SupersedeDeliveries(ctx, p), "supersede deliveries")
}

// keepToldChannels is the channels that were told of the breach of an episode.
func keepToldChannels(ctx context.Context, tx db.TenantTx, p HoldToldChannelsParams) ([]string, error) {
	return db.Queried(ctx, "hold told channels", New(db.Q(tx)).HoldToldChannels, p)
}

func setLease(ctx context.Context, tx db.TenantTx, p LeaseDeliveryParams) error {
	return db.Wrap(New(db.Q(tx)).LeaseDelivery(ctx, p), "lease delivery")
}

func storeDelivery(ctx context.Context, tx db.TenantTx, p SaveDeliveryParams) error {
	return db.Wrap(New(db.Q(tx)).SaveDelivery(ctx, p), "save delivery")
}
