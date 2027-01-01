package alerts

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/google/uuid"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/notifications"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/db"
)

// Notices writes and ends the notice of a rule; the notifications module implements it.
type Notices interface {
	Record(ctx context.Context, tx db.Handle, n notifications.Notice) (string, error)
	Resolve(ctx context.Context, tx db.Handle, kind string, scope notifications.Scope, dedupKey string) error
}

func noticeScope(r AlertRule) notifications.Scope {
	return notifications.Scope{TenantID: r.TenantID, ProjectID: r.ProjectID, EnvironmentID: r.EnvironmentID}
}

// writeNotice records the notice of a rule that fires with value. The key of the notice is the rule, so a repeat and a
// new breach soon after the resolution count on the same one.
func writeNotice(ctx context.Context, tx db.TenantTx, notices Notices, r AlertRule, value float64) error {
	project, environment, err := environmentNames(ctx, tx, r.TenantID, r.ProjectID, r.EnvironmentID)
	if err != nil {
		return err
	}
	metric, _ := findMetric(r.Metric)
	body := fmt.Sprintf("%s (%s) is %s, %s %s, over the last %s in %s / %s.", metric.Label, r.Stat, figure(value),
		r.Comparator, figure(r.Threshold), windowText(r.WindowSeconds), project, environment)
	if r.Metric == metricIngestSilence {
		body = fmt.Sprintf("Nothing was received for %s minutes (%s %s) in %s / %s.",
			figure(value), r.Comparator, figure(r.Threshold), project, environment)
	}
	_, err = notices.Record(ctx, tx, notifications.Notice{
		Kind: notifications.KindAlertFired, Scope: noticeScope(r), Severity: notifications.Severity(r.Severity), DedupKey: r.ID,
		Title: "Alert: " + r.Name, Body: body,
		Link:        fmt.Sprintf("/projects/%s/environments/%s", r.ProjectID, r.EnvironmentID),
		ActionLabel: "Open environment", Params: map[string]string{"ruleId": r.ID},
	})
	return err
}

func resolveNotice(ctx context.Context, tx db.TenantTx, notices Notices, r AlertRule) error {
	return notices.Resolve(ctx, tx, notifications.KindAlertFired, noticeScope(r), r.ID)
}

// endEpisode closes the open episode of a rule that stops watching what opened it, with the notice it may have. r is
// the rule as it was: the channels that were told of the breach are told that it is over, unless the rule is silenced,
// and what was not sent of it no longer is.
func endEpisode(ctx context.Context, tx db.TenantTx, notices Notices, r AlertRule, reason, baseURL string, now time.Time) error {
	open, err := findOpenEpisode(ctx, tx, OpenEpisodeParams{TenantID: r.TenantID, ProjectID: r.ProjectID, RuleID: r.ID})
	if err != nil || open == nil {
		return err
	}
	open.EndedAt, open.EndReason = &now, &reason
	if err := changeEpisode(ctx, tx, *open); err != nil {
		return err
	}
	if err := closeMessages(ctx, tx, r, open.ID); err != nil {
		return err
	}
	if !silenced(r.SilencedUntil, now) {
		told, err := keepToldChannels(ctx, tx, HoldToldChannelsParams{
			TenantID: r.TenantID, ProjectID: r.ProjectID, EpisodeID: open.ID, Sending: reasonSending,
		})
		if err != nil {
			return err
		}
		if err := queueDeliveries(ctx, tx, firing{rule: r, episode: *open, baseURL: baseURL, at: now}, eventResolved, told); err != nil {
			return err
		}
	}
	return resolveNotice(ctx, tx, notices, r)
}

// closeMessages closes what was not sent of the breach of an episode that ended.
func closeMessages(ctx context.Context, tx db.TenantTx, r AlertRule, episodeID string) error {
	return closeBreachMessages(ctx, tx, SupersedeDeliveriesParams{
		TenantID: r.TenantID, ProjectID: r.ProjectID, EpisodeID: episodeID, Sending: reasonSending,
	})
}

// applyStep writes what an evaluation changed: the episode and its notice, in the transaction of the rule.
func applyStep(ctx context.Context, tx db.TenantTx, notices Notices, r AlertRule, s step, baseURL string, now time.Time) error {
	if s.episode == nil {
		return nil
	}
	e := *s.episode
	if s.started {
		e.ID = uuid.NewString()
		if err := addEpisode(ctx, tx, InsertEpisodeParams{
			ID: e.ID, TenantID: r.TenantID, ProjectID: r.ProjectID, EnvironmentID: r.EnvironmentID, RuleID: r.ID,
			StartedAt: e.StartedAt, FirstValue: e.FirstValue, LastValue: e.LastValue, WorstValue: e.WorstValue,
			Silenced: e.Silenced, LastSentAt: e.LastSentAt,
		}); err != nil {
			return err
		}
	} else if err := changeEpisode(ctx, tx, e); err != nil {
		return err
	}
	var err error
	switch {
	case s.notify:
		err = writeNotice(ctx, tx, notices, r, e.LastValue)
	case s.resolve:
		if err = closeMessages(ctx, tx, r, e.ID); err == nil {
			err = resolveNotice(ctx, tx, notices, r)
		}
	}
	if event := s.event(r, now); err == nil && event != "" {
		var channels []string
		channels, err = keepRuleChannels(ctx, tx, HoldRuleChannelsParams{TenantID: r.TenantID, ProjectID: r.ProjectID, RuleID: r.ID})
		if err == nil {
			err = queueDeliveries(ctx, tx, firing{rule: r, episode: e, baseURL: baseURL, at: now}, event, channels)
		}
	}
	return err
}

// queueDeliveries writes one pending delivery for each of the channels, in the transaction of the episode.
func queueDeliveries(ctx context.Context, tx db.TenantTx, f firing, event string, channels []string) (err error) {
	r := f.rule
	if len(channels) == 0 {
		return nil
	}
	if f.project, f.environment, err = environmentNames(ctx, tx, r.TenantID, r.ProjectID, r.EnvironmentID); err != nil {
		return err
	}
	for _, channel := range channels {
		id := uuid.NewString()
		payload, err := json.Marshal(f.message(id, event))
		if err != nil {
			return fmt.Errorf("encode alert message: %w", err)
		}
		if err := addDelivery(ctx, tx, InsertDeliveryParams{
			ID: id, TenantID: r.TenantID, ProjectID: r.ProjectID, EpisodeID: &f.episode.ID, ChannelID: channel,
			Event: event, Payload: payload, Status: deliveryPending,
		}); err != nil {
			return err
		}
	}
	return nil
}
