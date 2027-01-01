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

// endEpisode closes the open episode of a rule that stops watching what opened it, with the notice it may have.
func endEpisode(ctx context.Context, tx db.TenantTx, notices Notices, r AlertRule, reason string, now time.Time) error {
	open, err := findOpenEpisode(ctx, tx, OpenEpisodeParams{TenantID: r.TenantID, ProjectID: r.ProjectID, RuleID: r.ID})
	if err != nil || open == nil {
		return err
	}
	open.EndedAt, open.EndReason = &now, &reason
	if err := changeEpisode(ctx, tx, *open); err != nil {
		return err
	}
	return resolveNotice(ctx, tx, notices, r)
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
		err = resolveNotice(ctx, tx, notices, r)
	}
	if event := s.event(r, now); err == nil && event != "" {
		err = queueDeliveries(ctx, tx, firing{rule: r, episode: e, baseURL: baseURL, at: now}, event)
	}
	return err
}

// queueDeliveries writes one pending delivery for each channel of the rule, in the transaction of the episode.
func queueDeliveries(ctx context.Context, tx db.TenantTx, f firing, event string) error {
	r := f.rule
	channels, err := holdRuleChannels(ctx, tx, r)
	if err != nil || len(channels) == 0 {
		return err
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

// holdRuleChannels is the channels of the rule, which cannot be deleted until the transaction ends: one deleted at the
// same time is left out, and does not fail the deliveries of the others.
func holdRuleChannels(ctx context.Context, tx db.TenantTx, r AlertRule) ([]string, error) {
	ids, err := queryRuleChannels(ctx, tx, RuleChannelsParams{TenantID: r.TenantID, ProjectID: r.ProjectID, RuleID: r.ID})
	if err != nil || len(ids) == 0 {
		return nil, err
	}
	return keepChannels(ctx, tx, HoldChannelsParams{TenantID: r.TenantID, ProjectID: r.ProjectID, Ids: ids})
}
