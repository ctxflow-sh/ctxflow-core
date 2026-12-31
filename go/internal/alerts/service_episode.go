package alerts

import (
	"context"
	"fmt"
	"strconv"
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

// windowText is a window as a notice writes it: whole hours as "6h", the others as "15m".
func windowText(seconds int32) string {
	if seconds%3600 == 0 {
		return strconv.Itoa(int(seconds/3600)) + "h"
	}
	return strconv.Itoa(int(seconds/60)) + "m"
}

// figure is a value as a notice writes it, to two decimals at most.
func figure(value float64) string {
	rounded, err := strconv.ParseFloat(strconv.FormatFloat(value, 'f', 2, 64), 64)
	if err != nil {
		rounded = value
	}
	return strconv.FormatFloat(rounded, 'f', -1, 64)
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
func applyStep(ctx context.Context, tx db.TenantTx, notices Notices, r AlertRule, s step) error {
	if s.episode == nil {
		return nil
	}
	e := *s.episode
	if s.started {
		if err := addEpisode(ctx, tx, InsertEpisodeParams{
			ID: uuid.NewString(), TenantID: r.TenantID, ProjectID: r.ProjectID, EnvironmentID: r.EnvironmentID, RuleID: r.ID,
			StartedAt: e.StartedAt, FirstValue: e.FirstValue, LastValue: e.LastValue, WorstValue: e.WorstValue,
			Silenced: e.Silenced, LastSentAt: e.LastSentAt,
		}); err != nil {
			return err
		}
	} else if err := changeEpisode(ctx, tx, e); err != nil {
		return err
	}
	switch {
	case s.notify:
		return writeNotice(ctx, tx, notices, r, e.LastValue)
	case s.resolve:
		return resolveNotice(ctx, tx, notices, r)
	}
	return nil
}
