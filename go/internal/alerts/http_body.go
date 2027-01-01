package alerts

import "github.com/ctxflow-sh/ctxflow-core/go/internal/platform/wire"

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
}

func toPreview(p Preview) PreviewBody {
	out := PreviewBody{Value: p.Value, Measured: p.Measured, WouldFire: p.WouldFire}
	if p.Reason != "" {
		out.Reason = &p.Reason
	}
	return out
}

// EpisodeBody is one episode of a rule, from the breach to the resolution.
type EpisodeBody struct {
	ID            string  `json:"id"`
	RuleID        string  `json:"ruleId"`
	RuleName      string  `json:"ruleName"`
	EnvironmentID string  `json:"environmentId"`
	StartedAt     string  `json:"startedAt" format:"date-time"`
	EndedAt       *string `json:"endedAt" format:"date-time" nullable:"true"`
	// EndReason is why the episode ended; null while it is open.
	EndReason  *string `json:"endReason" enum:"resolved,disabled,edited" nullable:"true"`
	FirstValue float64 `json:"firstValue"`
	LastValue  float64 `json:"lastValue"`
	WorstValue float64 `json:"worstValue"`
	// Silenced says that the rule was silenced when the episode started.
	Silenced bool `json:"silenced"`
}

func toEpisode(r ListEpisodesRow) EpisodeBody {
	e := r.AlertEpisode
	return EpisodeBody{
		ID: e.ID, RuleID: e.RuleID, RuleName: r.RuleName, EnvironmentID: e.EnvironmentID, StartedAt: wire.ISO(e.StartedAt),
		EndedAt: wire.ISOPtr(e.EndedAt), EndReason: e.EndReason, FirstValue: e.FirstValue, LastValue: e.LastValue,
		WorstValue: e.WorstValue, Silenced: e.Silenced,
	}
}

// EpisodePageBody is a page of episodes.
type EpisodePageBody struct {
	Items      []EpisodeBody `json:"items" nullable:"false"`
	NextCursor *string       `json:"nextCursor" nullable:"true"`
}
