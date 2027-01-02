package alerts

import (
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/slicesx"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/wire"
)

// RuleBody is an alert rule with its state.
type RuleBody struct {
	ID            string `json:"id"`
	EnvironmentID string `json:"environmentId"`
	Name          string `json:"name"`
	Metric        string `json:"metric"`
	Stat          string `json:"stat"`
	// Filter is empty: no filter is supported yet.
	Filter        map[string]string `json:"filter" nullable:"false"`
	Comparator    string            `json:"comparator" enum:">,>=,<,<="`
	Threshold     float64           `json:"threshold"`
	WindowSeconds int               `json:"windowSeconds"`
	MinSamples    int               `json:"minSamples"`
	Severity      string            `json:"severity" enum:"warning,critical"`
	RepeatEvery   string            `json:"repeatEvery" enum:"off,1h,4h,24h"`
	Enabled       bool              `json:"enabled"`
	Silenced      bool              `json:"silenced"`
	// SilencedUntil is when the silence ends; null when the rule is not silenced or is silenced until it is removed.
	SilencedUntil *string `json:"silencedUntil" format:"date-time" nullable:"true"`
	State         string  `json:"state" enum:"firing,silenced,disabled,no_data,slow,ok"`
	// LastValue is the value of the last evaluation; null when there was none or it could not be measured.
	LastValue       *float64 `json:"lastValue" nullable:"true"`
	LastEvaluatedAt *string  `json:"lastEvaluatedAt" format:"date-time" nullable:"true"`
	// OpenSince is when the open episode started; null when the rule is not firing.
	OpenSince *string `json:"openSince" format:"date-time" nullable:"true"`
	CreatedAt string  `json:"createdAt" format:"date-time"`
	UpdatedAt string  `json:"updatedAt" format:"date-time"`
	// ChannelIDs is the channels the rule sends to.
	ChannelIDs []string `json:"channelIds" nullable:"false"`
}

func toRule(r Rule) RuleBody {
	out := RuleBody{
		ID: r.ID, EnvironmentID: r.EnvironmentID, Name: r.Name, Metric: r.Metric, Stat: r.Stat, Filter: map[string]string{},
		Comparator: r.Comparator, Threshold: r.Threshold, WindowSeconds: int(r.WindowSeconds), MinSamples: int(r.MinSamples),
		ChannelIDs: append([]string{}, r.ChannelIDs...), Severity: r.Severity, RepeatEvery: repeatName(r.RepeatSeconds), Enabled: r.Enabled, Silenced: r.Silenced,
		State: r.State, LastValue: r.LastValue, LastEvaluatedAt: wire.ISOPtr(r.LastEvaluatedAt),
		OpenSince: wire.ISOPtr(r.OpenSince), CreatedAt: wire.ISO(r.CreatedAt), UpdatedAt: wire.ISO(r.UpdatedAt),
	}
	if r.Silenced && r.SilencedUntil.Before(silenceForever) {
		out.SilencedUntil = wire.ISOPtr(r.SilencedUntil)
	}
	return out
}

// MetricBody is one metric a rule can watch.
type MetricBody struct {
	ID     string   `json:"id"`
	Family string   `json:"family"`
	Unit   string   `json:"unit" doc:"Unit of the values; the stat ratio is a number from 0 up, with no unit."`
	Stats  []string `json:"stats" nullable:"false"`
	// UsesMinSamples says that avg, p95, p99, max or ratio of the metric need minSamples units.
	UsesMinSamples bool   `json:"usesMinSamples"`
	Label          string `json:"label"`
}

func toMetric(m Metric) MetricBody {
	return MetricBody{
		ID: m.ID, Family: m.Family, Unit: m.Unit, Stats: m.Stats, UsesMinSamples: m.UsesMinSamples(), Label: m.Label,
	}
}

// PreviewBody is what a condition gives now.
type PreviewBody struct {
	Value     *float64 `json:"value" nullable:"true"`
	Measured  bool     `json:"measured"`
	WouldFire bool     `json:"wouldFire"`
	// Reason is why the condition is not judged: null when it is.
	Reason *string `json:"reason" enum:"no_data,below_min_samples,nothing_received" nullable:"true"`
	// Period is the length in seconds of each point of the series; null when no range was asked for.
	Period *int        `json:"period" nullable:"true" doc:"Length in seconds of each point of the series; null without a range."`
	Series []PointBody `json:"series" nullable:"true" doc:"The value over the range, oldest first, one point per period up to the start of the current minute; null without a range. Points start at multiples of the period since 1970-01-01T00:00:00Z, so the first can start before the range and the last can be unfinished. Each is the stat of the rule over what was received in that period only, except for the time since the last received span. For that one a point is the minutes from the last span received up to the end of that period (or up to now, in the last one), the value the rule would judge then, so it grows past the period while nothing arrives; null before the first span. Rejected keys keep only their last rejection, so a key counts in that point alone."`
}

// PointBody is one point of a series.
type PointBody struct {
	At    string   `json:"at" format:"date-time" doc:"Start of the period."`
	Value *float64 `json:"value" nullable:"true" doc:"Null when the period has no data, or fewer units than minSamples for avg, p95, p99, max and ratio."`
}

func toPreview(p Preview) PreviewBody {
	out := PreviewBody{Value: p.Value, Measured: p.Measured, WouldFire: p.WouldFire}
	if p.Reason != "" {
		out.Reason = &p.Reason
	}
	if p.Period > 0 {
		out.Period = new(int(p.Period / time.Second))
		out.Series = slicesx.Map(p.Series, func(point Point) PointBody {
			return PointBody{At: wire.ISO(point.At), Value: point.Value}
		})
	}
	return out
}

// EpisodeBody is one episode of a rule, from the breach to the resolution.
type EpisodeBody struct {
	ID            string  `json:"id"`
	RuleID        string  `json:"ruleId"`
	RuleName      string  `json:"ruleName"`
	RuleMetric    string  `json:"ruleMetric" doc:"Current metric of the rule, which gives the unit of the values: an edited rule shows its current unit."`
	RuleStat      string  `json:"ruleStat" doc:"Current stat of the rule."`
	RuleSeverity  string  `json:"ruleSeverity" enum:"warning,critical" doc:"Current severity of the rule."`
	RuleDeleted   bool    `json:"ruleDeleted" doc:"The rule was deleted: its episodes stay and getAlertRule does not find it."`
	EnvironmentID string  `json:"environmentId"`
	StartedAt     string  `json:"startedAt" format:"date-time"`
	EndedAt       *string `json:"endedAt" format:"date-time" nullable:"true"`
	// EndReason is why the episode ended; null while it is open.
	EndReason  *string `json:"endReason" enum:"resolved,disabled,edited,deleted" nullable:"true"`
	FirstValue float64 `json:"firstValue"`
	LastValue  float64 `json:"lastValue"`
	WorstValue float64 `json:"worstValue"`
	// Silenced says that the rule was silenced when the episode started.
	Silenced bool `json:"silenced"`
	// Deliveries is the last message of the episode to each channel.
	Deliveries []DeliveryBody `json:"deliveries" nullable:"false" doc:"The last message of the episode to each channel; empty when none was queued, as for a silenced episode or a rule with no channel."`
}

// DeliveryBody is a message of an episode to a channel.
type DeliveryBody struct {
	ChannelID   string `json:"channelId"`
	ChannelName string `json:"channelName"`
	ChannelType string `json:"channelType" enum:"email,slack,webhook"`
	Event       string `json:"event" enum:"firing,repeat,resolved"`
	Status      string `json:"status" enum:"pending,sent,failed,superseded" doc:"pending also while it is tried again; superseded when it was not sent because the alert was closed by then."`
	Attempts    int    `json:"attempts"`
	HTTPStatus  *int   `json:"httpStatus" nullable:"true" doc:"HTTP status of the last attempt; null when there was none."`
	Reason      string `json:"reason" doc:"Why the last attempt did not send; empty when it did or none was made."`
	At          string `json:"at" format:"date-time" doc:"When it was sent, or queued when it was not."`
}

func toDelivery(d EpisodeDeliveriesRow) DeliveryBody {
	out := DeliveryBody{
		ChannelID: d.ChannelID, ChannelName: d.ChannelName, ChannelType: d.ChannelType, Event: d.Event,
		Status:   shownStatus(d.Status, d.LastReason),
		Attempts: int(d.Attempts), Reason: d.LastReason, At: wire.ISO(d.CreatedAt),
	}
	if d.LastStatus != nil {
		out.HTTPStatus = new(int(*d.LastStatus))
	}
	if d.SentAt != nil {
		out.At = wire.ISO(*d.SentAt)
	}
	return out
}

func toEpisode(r Episode) EpisodeBody {
	e := r.AlertEpisode
	return EpisodeBody{
		ID: e.ID, RuleID: e.RuleID, RuleName: r.RuleName, RuleMetric: r.RuleMetric, RuleStat: r.RuleStat,
		RuleSeverity: r.RuleSeverity, RuleDeleted: r.RuleDeleted, EnvironmentID: e.EnvironmentID, StartedAt: wire.ISO(e.StartedAt),
		EndedAt: wire.ISOPtr(e.EndedAt), EndReason: e.EndReason, FirstValue: e.FirstValue, LastValue: e.LastValue,
		WorstValue: e.WorstValue, Silenced: e.Silenced, Deliveries: slicesx.Map(r.Deliveries, toDelivery),
	}
}

// EpisodePageBody is a page of episodes.
type EpisodePageBody struct {
	Items      []EpisodeBody `json:"items" nullable:"false"`
	NextCursor *string       `json:"nextCursor" nullable:"true"`
}
