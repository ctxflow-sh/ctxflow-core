package alerts

import (
	"fmt"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/wire"
)

// The types of a message, by the event of its delivery.
var messageTypes = map[string]string{
	eventFiring: "alert.firing", eventRepeat: "alert.firing", eventResolved: "alert.resolved", eventTest: "alert.test",
}

// Message is what a delivery tells: the body of a webhook, and the source of the Slack and email texts. It holds ids of
// resources and figures, never data of end users.
type Message struct {
	Type         string       `json:"type"`
	ID           string       `json:"id"`
	OccurredAt   string       `json:"occurredAt"`
	Alert        MessageAlert `json:"alert"`
	Organization MessageRef   `json:"organization"`
	Project      MessageRef   `json:"project"`
	// Environment is null in a test message: a channel belongs to a project.
	Environment *MessageRef `json:"environment"`
	URL         string      `json:"url"`
}

// MessageAlert is the rule and the episode of a message; every field is null in a test message.
type MessageAlert struct {
	RuleID     *string  `json:"ruleId"`
	Name       *string  `json:"name"`
	Metric     *string  `json:"metric"`
	Stat       *string  `json:"stat"`
	Comparator *string  `json:"comparator"`
	Threshold  *float64 `json:"threshold"`
	Unit       *string  `json:"unit"`
	Window     *string  `json:"window"`
	Value      *float64 `json:"value"`
	Severity   *string  `json:"severity"`
	EpisodeID  *string  `json:"episodeId"`
	StartedAt  *string  `json:"startedAt"`
	ResolvedAt *string  `json:"resolvedAt"`
}

// MessageRef names a resource; an organization has only its id.
type MessageRef struct {
	ID   string `json:"id"`
	Name string `json:"name,omitempty"`
}

// alertPath is the path of the page of the alert of a rule in the app.
func alertPath(r AlertRule) string {
	return fmt.Sprintf("/projects/%s/alerts?rule=%s&environment=%s", r.ProjectID, r.ID, r.EnvironmentID)
}

// firing is what the evaluator knows when it writes the deliveries of an episode.
type firing struct {
	rule                 AlertRule
	episode              AlertEpisode
	project, environment string
	baseURL              string
	at                   time.Time
}

// message is the message of the delivery id for the event.
func (f firing) message(id, event string) Message {
	r, e := f.rule, f.episode
	metric, _ := findMetric(r.Metric)
	return Message{
		Type: messageTypes[event], ID: id, OccurredAt: wire.ISO(f.at),
		Alert: MessageAlert{
			RuleID: &r.ID, Name: &r.Name, Metric: &r.Metric, Stat: &r.Stat, Comparator: &r.Comparator,
			Threshold: &r.Threshold, Unit: &metric.Unit, Window: new(windowText(r.WindowSeconds)), Value: &e.LastValue,
			Severity: &r.Severity, EpisodeID: &e.ID, StartedAt: new(wire.ISO(e.StartedAt)), ResolvedAt: wire.ISOPtr(e.EndedAt),
		},
		Organization: MessageRef{ID: r.TenantID},
		Project:      MessageRef{ID: r.ProjectID, Name: f.project},
		Environment:  &MessageRef{ID: r.EnvironmentID, Name: f.environment},
		URL:          f.baseURL + alertPath(r),
	}
}
