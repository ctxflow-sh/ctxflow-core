package alerts

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/limits"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/db"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/runs"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/wire"
)

// DeliverKind is the periodic kind that sends the due deliveries of every organization.
const DeliverKind = "alerts.deliver"

const (
	deliverInterval = time.Minute
	// deliverLimit is the most deliveries of one pass.
	deliverLimit = 100
	// deliverBudget is how long a pass starts new sends for.
	deliverBudget = 40 * time.Second
	// senders is how many deliveries are sent at once, so that a slow receiver does not hold the others.
	senders = 5
	// lease is how long a delivery is not due again while it is sent. An interrupted send is due after it.
	lease = 2 * time.Minute
	// recordTimeout limits the write of the outcome of a send, which happens also when the process is stopping.
	recordTimeout = 5 * time.Second
)

// DeliverResult is what one pass did.
type DeliverResult struct {
	Due     int `json:"due"`
	Sent    int `json:"sent"`
	Retried int `json:"retried"`
	Failed  int `json:"failed"`
}

// Deliverer sends the due deliveries.
type Deliverer struct {
	pool   *db.Pool
	sender sender
	meter  Meter
	log    *slog.Logger
	now    func() time.Time
}

// NewDeliverer returns a Deliverer that works on pool.
func NewDeliverer(pool *db.Pool, channels Channels, log *slog.Logger) *Deliverer {
	return &Deliverer{
		pool: pool, sender: sender{cfg: channels.Config, mailer: channels.Mailer, log: log}, meter: channels.Meter,
		log: log, now: time.Now,
	}
}

// RegisterDelivery registers the periodic kind that runs d. It needs the secret of the server, so a process without it
// does not register it, and leaves its steps to the others.
func RegisterDelivery(r *runs.Runner, d *Deliverer) error {
	return registerPass(r, runs.Kind[struct{}, struct{}, DeliverResult]{Name: DeliverKind, Interval: deliverInterval, OwnQueue: true},
		func(ctx context.Context, tx db.Unscoped) ([]DueDeliveriesRow, error) {
			return queryDueDeliveries(ctx, tx, deliverLimit)
		}, d.pass)
}

// pass sends the due deliveries, each one in transactions of its own. One that does not start within the budget stays
// due.
func (d *Deliverer) pass(ctx context.Context, due []DueDeliveriesRow) (DeliverResult, error) {
	start := d.now()
	var sent, retried, failed atomic.Int64
	queue := make(chan DueDeliveriesRow)
	var wg sync.WaitGroup
	for range min(senders, len(due)) {
		wg.Go(func() {
			for row := range queue {
				if d.now().Sub(start) > deliverBudget || ctx.Err() != nil {
					continue
				}
				switch status, err := d.deliver(ctx, row); {
				case err != nil:
					d.log.Error("alert delivery not sent", "delivery", row.ID, "err", err)
				case status == deliverySent:
					sent.Add(1)
				case status == deliveryPending:
					retried.Add(1)
				case status == deliveryFailed:
					failed.Add(1)
				}
			}
		})
	}
	for _, row := range due {
		queue <- row
	}
	close(queue)
	wg.Wait()
	return DeliverResult{Due: len(due), Sent: int(sent.Load()), Retried: int(retried.Load()), Failed: int(failed.Load())}, ctx.Err()
}

func (d *Deliverer) inProject(ctx context.Context, tenantID, projectID string, fn func(context.Context, db.TenantTx) error) error {
	return db.WithTenant(ctx, d.pool, tenantID, db.Options{ProjectID: projectID}, fn)
}

// claim leases a delivery that is still due, to be sent. One that is superseded is closed here instead, so that it
// holds back no newer one; closed says so. Neither when it is not due, another sender has it, or it waits for an older
// one that is being sent.
func (d *Deliverer) claim(ctx context.Context, row DueDeliveriesRow) (out AlertDelivery, leased, closed bool, err error) {
	err = d.inProject(ctx, row.TenantID, row.ProjectID, func(ctx context.Context, tx db.TenantTx) error {
		held, found, err := holdDueDelivery(ctx, tx, LockDueDeliveryParams{TenantID: row.TenantID, ProjectID: row.ProjectID, ID: row.ID})
		if err != nil || !found {
			return err
		}
		order, err := readDeliveryOrder(ctx, tx, DeliveryOrderParams{
			TenantID: row.TenantID, ProjectID: row.ProjectID, ID: row.ID, Sending: reasonSending,
		})
		switch {
		case err != nil:
			return err
		case order.Superseded:
			closed = true
			return storeDelivery(ctx, tx, SaveDeliveryParams{
				Status: deliveryFailed, LastReason: cmp.Or(row.Gone, reasonSuperseded), Attempts: held.Attempts,
				NextAttemptAt: held.NextAttemptAt, LastStatus: held.LastStatus,
				TenantID: row.TenantID, ProjectID: row.ProjectID, ID: row.ID,
			})
		case order.Waiting:
			return nil
		}
		out, leased = held, true
		return setLease(ctx, tx, LeaseDeliveryParams{
			LeaseSeconds: lease.Seconds(), Sending: reasonSending, TenantID: row.TenantID, ProjectID: row.ProjectID, ID: row.ID,
		})
	})
	return out, leased, closed, err
}

// destination is the channel of a delivery as it is now, with the addresses of an email one. It is read right before
// sending, so that a secret that was rotated signs nothing more. False when the channel is gone, with its deliveries.
func (d *Deliverer) destination(ctx context.Context, row DueDeliveriesRow, channelID string) (channel AlertChannel, emails []string, ok bool, err error) {
	err = d.inProject(ctx, row.TenantID, row.ProjectID, func(ctx context.Context, tx db.TenantTx) error {
		channels, err := queryChannels(ctx, tx, ListChannelsParams{TenantID: row.TenantID, ProjectID: row.ProjectID, ID: channelID})
		if err != nil || len(channels) == 0 {
			return err
		}
		channel, ok = channels[0], true
		emails, err = recipientEmails(ctx, tx, channel)
		return err
	})
	return channel, emails, ok, err
}

// deliver makes the next attempt of a delivery and returns where it stands, "" when there was none to make.
func (d *Deliverer) deliver(ctx context.Context, row DueDeliveriesRow) (string, error) {
	delivery, leased, closed, err := d.claim(ctx, row)
	switch {
	case err != nil:
		return "", err
	case closed:
		return deliveryFailed, nil
	case !leased:
		return "", nil
	}
	unsent := func(reason string) (string, error) {
		return deliveryFailed, d.record(ctx, delivery, attempt{reason: reason}, deliveryFailed, int(delivery.Attempts), d.now())
	}
	if row.Gone != "" {
		return unsent(row.Gone)
	}
	// The daily limit counts a delivery once, at its first attempt.
	if delivery.Attempts == 0 {
		taken, err := d.meter.ConsumeDaily(ctx, row.TenantID, limits.AlertDeliveriesPerDay, d.now())
		if err != nil {
			return "", err
		}
		if !taken {
			return unsent(reasonDailyLimit)
		}
	}
	var message Message
	if err := json.Unmarshal(delivery.Payload, &message); err != nil {
		return "", fmt.Errorf("decode the message: %w", err)
	}
	channel, emails, ok, err := d.destination(ctx, row, delivery.ChannelID)
	if err != nil || !ok {
		return "", err
	}
	tried := d.sender.send(ctx, channel, emails, message)
	if !tried.sent && ctx.Err() != nil { // interrupted, not failed: due again after the lease, with no attempt counted
		return "", nil
	}
	made := int(delivery.Attempts) + 1
	status, next := settle(tried, made, d.now())
	return status, d.record(ctx, delivery, tried, status, made, next)
}

func (d *Deliverer) record(ctx context.Context, row AlertDelivery, tried attempt, status string, made int, next time.Time) error {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), recordTimeout)
	defer cancel()
	var sentAt *time.Time
	if status == deliverySent {
		sentAt = new(d.now())
	}
	return d.inProject(ctx, row.TenantID, row.ProjectID, func(ctx context.Context, tx db.TenantTx) error {
		return storeDelivery(ctx, tx, SaveDeliveryParams{
			Status: status, Attempts: wire.Int32(made), NextAttemptAt: next, LastStatus: statusOf(tried),
			LastReason: tried.reason, SentAt: sentAt, TenantID: row.TenantID, ProjectID: row.ProjectID, ID: row.ID,
		})
	})
}
