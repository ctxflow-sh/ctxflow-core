package alerts

import (
	"github.com/ctxflow-sh/ctxflow-core/go/internal/audit"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/wire"
)

func ruleEvent(action audit.Action, r Rule) audit.Event {
	return audit.Event{Action: action, ProjectID: r.ProjectID, EnvironmentID: r.EnvironmentID, TargetID: r.ID, TargetLabel: r.Name}
}

// ruleFields is what the audit trail holds of a rule.
func ruleFields(r Rule) audit.AlertRuleFields {
	return audit.AlertRuleFields{
		Name: r.Name, Metric: r.Metric, Stat: r.Stat, Filter: r.Filter, Comparator: r.Comparator, Threshold: r.Threshold,
		WindowSeconds: r.WindowSeconds, MinSamples: r.MinSamples, Severity: r.Severity, RepeatSeconds: r.RepeatSeconds,
		Enabled: r.Enabled, SilencedUntil: wire.ISOPtr(r.SilencedUntil), ChannelIDs: r.ChannelIDs,
	}
}

func channelEvent(action audit.Action, c Channel) audit.Event {
	return audit.Event{Action: action, ProjectID: c.ProjectID, TargetID: c.ID, TargetLabel: c.Name}
}

// channelFields is what the audit trail holds of a channel: never its URL or signing secret.
func channelFields(c Channel) audit.AlertChannelFields {
	return audit.AlertChannelFields{Name: c.Name, Type: c.Type, Recipients: c.Recipients}
}
