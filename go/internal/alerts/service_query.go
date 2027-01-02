package alerts

import (
	"context"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/db"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/pagecursor"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/projectscope"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/slicesx"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/tenant"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/wire"
)

// Why a preview has no verdict, or one a caller should not trust.
const (
	ReasonNoData      = "no_data"
	ReasonFewSamples  = "below_min_samples"
	ReasonNothingEver = "nothing_received"
)

// Preview is what a condition gives now. Value is nil when it cannot be measured; Reason says why the rule would not
// judge it.
type Preview struct {
	Value               *float64
	Measured, WouldFire bool
	Reason              string
	// Period is the size of the buckets of Series; zero, with no series, when none was asked for.
	Period time.Duration
	Series []Point
}

// Preview evaluates a condition over its window now, with its series when one is asked for, and writes nothing.
func (s *Service) Preview(ctx context.Context, c tenant.Context, projectID, environmentID string, spec Spec, series SeriesRequest) (Preview, error) {
	spec.Name, spec.Severity = "preview", "warning"
	spec, err := spec.check()
	if err != nil {
		return Preview{}, err
	}
	plan, err := series.plan(spec.WindowSeconds)
	if err != nil {
		return Preview{}, err
	}
	if err := s.requireEnvironment(ctx, c, projectID, environmentID); err != nil {
		return Preview{}, err
	}
	metric, _ := findMetric(spec.Metric)
	window := time.Duration(spec.WindowSeconds) * time.Second
	now := s.now()
	caller := tenant.Context{TenantID: c.TenantID, ProjectID: projectID}
	read, err := readFamily(ctx, s.readers, metric.Family, caller, environmentID, window, now.Truncate(time.Minute))
	if err != nil {
		return Preview{}, err
	}
	condition := Condition{
		Metric: spec.Metric, Stat: spec.Stat, Comparator: spec.Comparator, Threshold: spec.Threshold, Window: window,
		MinSamples: *spec.MinSamples,
	}
	out := previewNow(condition, read, now)
	if plan != nil {
		q := readRequest{caller: caller, environmentID: environmentID}
		out.Period = plan.period
		out.Series, err = readSeries(ctx, s.readers, metric.Family, q, condition, *plan, now.Truncate(time.Minute))
	}
	return out, err
}

// previewNow is the verdict of a condition over the reading of its window.
func previewNow(c Condition, read reading, now time.Time) Preview {
	// A rule counts the silence of an environment that never sent anything from its creation.
	if c.Metric == metricIngestSilence && read.lastReceived == nil {
		return Preview{Reason: ReasonNothingEver}
	}
	return previewOf(judge(c, read, now, now))
}

// requireEnvironment is NOT_FOUND unless the environment is one of a project the caller sees.
func (s *Service) requireEnvironment(ctx context.Context, c tenant.Context, projectID, environmentID string) error {
	return projectscope.Run(ctx, s.pool, c, projectID, true, func(ctx context.Context, tx db.TenantTx) error {
		_, _, err := environmentNames(ctx, tx, c.TenantID, projectID, environmentID)
		return err
	})
}

func previewOf(v verdict) Preview {
	switch {
	case v.few:
		return Preview{Value: v.value, Measured: true, Reason: ReasonFewSamples}
	case v.outcome == OutcomeNoData:
		return Preview{Reason: ReasonNoData}
	}
	return Preview{Value: v.value, Measured: true, WouldFire: v.outcome == OutcomeBreach}
}

// EpisodeFilter narrows the episodes of a project; an empty field is every one.
type EpisodeFilter struct{ EnvironmentID, RuleID string }

// episodePosition is the place of an episode in the list: open ones first, then by start and id.
type episodePosition struct {
	Open bool      `json:"o"`
	At   time.Time `json:"t"`
	ID   string    `json:"i"`
}

// Episode is an episode of a rule with the last delivery to each channel.
type Episode struct {
	ListEpisodesRow
	Deliveries []EpisodeDeliveriesRow
}

// Episodes is a page of the episodes of a project: the open ones first, then the newest.
func (s *Service) Episodes(ctx context.Context, c tenant.Context, projectID string, f EpisodeFilter, page pagecursor.Request) (out pagecursor.Page[Episode], err error) {
	after, err := pagecursor.Decode(page.Cursor, episodePosition{}, func(p episodePosition) bool { return p.ID != "" })
	if err != nil {
		return out, err
	}
	err = projectscope.Run(ctx, s.pool, c, projectID, true, func(ctx context.Context, tx db.TenantTx) error {
		rows, err := episodesAfter(ctx, tx, ListEpisodesParams{
			TenantID: c.TenantID, ProjectID: projectID, EnvironmentID: f.EnvironmentID, RuleID: f.RuleID,
			RowLimit: wire.Int32(page.Limit + 1),
		}, after)
		if err != nil {
			return err
		}
		cut := pagecursor.Cut(rows, page.Limit, func(r ListEpisodesRow) string {
			e := r.AlertEpisode
			return pagecursor.Encode(episodePosition{Open: e.EndedAt == nil, At: e.StartedAt, ID: e.ID})
		})
		out.Next = cut.Next
		out.Items, err = withDeliveries(ctx, tx, c.TenantID, projectID, cut.Items)
		return err
	})
	return out, err
}

// withDeliveries reads the deliveries of the episodes of a page, all at once.
func withDeliveries(ctx context.Context, tx db.TenantTx, tenantID, projectID string, rows []ListEpisodesRow) ([]Episode, error) {
	ids := slicesx.Map(rows, func(r ListEpisodesRow) string { return r.AlertEpisode.ID })
	found, err := queryEpisodeDeliveries(ctx, tx, EpisodeDeliveriesParams{TenantID: tenantID, ProjectID: projectID, EpisodeIds: ids})
	if err != nil {
		return nil, err
	}
	byEpisode := map[string][]EpisodeDeliveriesRow{}
	for _, d := range found {
		byEpisode[d.EpisodeID] = append(byEpisode[d.EpisodeID], d)
	}
	return slicesx.Map(rows, func(r ListEpisodesRow) Episode {
		return Episode{ListEpisodesRow: r, Deliveries: byEpisode[r.AlertEpisode.ID]}
	}), nil
}

// episodesAfter reads up to p.RowLimit episodes after a position: the open ones, then the closed ones.
func episodesAfter(ctx context.Context, tx db.TenantTx, p ListEpisodesParams, after episodePosition) ([]ListEpisodesRow, error) {
	var out []ListEpisodesRow
	started := after.ID != ""
	for _, open := range []bool{true, false} {
		full := len(out) == int(p.RowLimit)
		if full || (started && !after.Open && open) {
			continue
		}
		part := p
		part.Open, part.RowLimit = 0, p.RowLimit-wire.Int32(len(out))
		if open {
			part.Open = 1
		}
		part.AfterAt = endOfTime
		if started && after.Open == open {
			part.AfterAt, part.AfterID = after.At, after.ID
		}
		rows, err := queryEpisodes(ctx, tx, part)
		if err != nil {
			return nil, err
		}
		out = append(out, rows...)
	}
	return out, nil
}
