package alerts

import (
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"
)

const subjectPrefix = "[ctxflow] "

// headline is the subject of a message: what happened and to which rule, or to which channel for a test.
func headline(m Message, channel string) string {
	name := channel
	if m.Alert.Name != nil {
		name = *m.Alert.Name
	}
	switch m.Type {
	case messageTypes[eventFiring]:
		return "Alert firing: " + name
	case messageTypes[eventResolved]:
		return "Alert resolved: " + name
	}
	return "Test alert: " + name
}

// detail is the value of a message against its threshold, and where: the sentence of the notice for a rule that fires.
// A resolved one names the threshold of the rule instead, since its value is no longer past it.
func detail(m Message) (string, error) {
	a := m.Alert
	if a.Name == nil {
		return fmt.Sprintf("This is a test of an alert channel of the project %s.", m.Project.Name), nil
	}
	window, err := time.ParseDuration(*a.Window)
	if err != nil {
		return "", fmt.Errorf("window of the message: %w", err)
	}
	return sentence(reported{
		metric: *a.Metric, stat: *a.Stat, comparator: *a.Comparator, value: *a.Value, threshold: *a.Threshold,
		window: window, project: m.Project.Name, environment: m.Environment.Name,
		resolved: m.Type == messageTypes[eventResolved],
	}), nil
}

// reported is the value of a rule that a notice or a message tells.
type reported struct {
	metric, stat, comparator string
	value, threshold         float64
	window                   time.Duration
	project, environment     string
	resolved                 bool
}

// sentence says a value, on which side of the threshold it is (or the rule is, once resolved), over what and where.
func sentence(r reported) string {
	metric, _ := findMetric(r.metric)
	current, limit := withUnit(r.value, metric, r.stat), withUnit(r.threshold, metric, r.stat)
	side := comparatorWords[r.comparator] + " " + limit
	if r.resolved {
		side = "with the rule " + side
	}
	switch {
	case r.metric != metricIngestSilence:
		return fmt.Sprintf("%s (%s) is %s, %s, over %s in %s / %s.", metric.Label, r.stat, current, side,
			lastWindow(r.window), r.project, r.environment)
	case r.resolved:
		return fmt.Sprintf("The last span was received %s ago, %s, in %s / %s.", current, side, r.project, r.environment)
	}
	return fmt.Sprintf("Nothing was received for %s (%s) in %s / %s.", current, side, r.project, r.environment)
}

// emailText is the subject and the plain text of the email of a message.
func emailText(m Message, channel string) (subject, text string, err error) {
	body, err := detail(m)
	return subjectPrefix + headline(m, channel), body + "\n\n" + m.URL + "\n", err
}

// SlackMessage is the body a Slack incoming webhook takes.
type SlackMessage struct {
	Text   string       `json:"text"`
	Blocks []SlackBlock `json:"blocks"`
}

// SlackBlock is one section of a Slack message.
type SlackBlock struct {
	Type string    `json:"type"`
	Text SlackText `json:"text"`
}

// SlackText is a text of a Slack block.
type SlackText struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

// slackEscapes are the characters that Slack reads as control ones.
var slackEscapes = strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;")

// slackMessage is the Slack message of a message: the text is the notification, the block what the channel shows.
func slackMessage(m Message, channel string) (SlackMessage, error) {
	text, err := detail(m)
	title, body := slackEscapes.Replace(headline(m, channel)), slackEscapes.Replace(text)
	return SlackMessage{
		Text: title,
		Blocks: []SlackBlock{{Type: "section", Text: SlackText{
			Type: "mrkdwn", Text: fmt.Sprintf("*%s*\n%s\n<%s|Open in ctxflow>", title, body, m.URL),
		}}},
	}, err
}

// comparatorWords is how a notice says on which side of the threshold a value is.
var comparatorWords = map[string]string{">": "above", ">=": "at or above", "<": "below", "<=": "at or below"}

// noticeBody is what the notice of a rule says when it fires with value.
func noticeBody(r AlertRule, value float64, project, environment string) string {
	return sentence(reported{
		metric: r.Metric, stat: r.Stat, comparator: r.Comparator, value: value, threshold: r.Threshold,
		window: time.Duration(r.WindowSeconds) * time.Second, project: project, environment: environment,
	})
}

// lastWindow is a window as a sentence says it: "the last 15 minutes", "the last hour", "the last 6 hours".
func lastWindow(window time.Duration) string {
	switch {
	case window == time.Hour:
		return "the last hour"
	case window%time.Hour == 0:
		return fmt.Sprintf("the last %d hours", window/time.Hour)
	}
	return fmt.Sprintf("the last %d minutes", window/time.Minute)
}

// withUnit is a value of a metric as a person reads it: milliseconds in seconds with one decimal, a ratio as a
// whole percentage, minutes, and a count with its thousands separated and its unit.
func withUnit(value float64, m Metric, stat string) string {
	switch {
	case stat == statRatio:
		return strconv.FormatFloat(math.Round(value*100), 'f', 0, 64) + "%"
	case m.Unit == "ms":
		return strconv.FormatFloat(value/1000, 'f', 1, 64) + " s"
	case m.Unit == "minutes":
		return thousands(value) + " min"
	}
	number, unit := thousands(value), m.Unit
	if number == "1" {
		unit = strings.TrimSuffix(unit, "s")
	}
	return number + " " + unit
}

// thousands is a number to two decimals at most, with a comma between the thousands.
func thousands(value float64) string {
	whole, decimals, _ := strings.Cut(figure(math.Abs(value)), ".")
	for i := len(whole) - 3; i > 0; i -= 3 {
		whole = whole[:i] + "," + whole[i:]
	}
	if decimals != "" {
		whole += "." + decimals
	}
	if value < 0 {
		return "-" + whole
	}
	return whole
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
