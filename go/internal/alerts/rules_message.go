package alerts

import (
	"fmt"
	"math"
	"strconv"
	"strings"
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

// detail is the value of a message against its threshold, and where.
func detail(m Message) string {
	a := m.Alert
	if a.Name == nil {
		return fmt.Sprintf("This is a test of an alert channel of the project %s.", m.Project.Name)
	}
	return fmt.Sprintf("%s (%s) is %s, with the rule %s %s, over the last %s in %s / %s.",
		*a.Metric, *a.Stat, figure(*a.Value), *a.Comparator, figure(*a.Threshold), *a.Window,
		m.Project.Name, m.Environment.Name)
}

// emailText is the subject and the plain text of the email of a message.
func emailText(m Message, channel string) (subject, text string) {
	return subjectPrefix + headline(m, channel), detail(m) + "\n\n" + m.URL + "\n"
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
func slackMessage(m Message, channel string) SlackMessage {
	title, body := slackEscapes.Replace(headline(m, channel)), slackEscapes.Replace(detail(m))
	return SlackMessage{
		Text: title,
		Blocks: []SlackBlock{{Type: "section", Text: SlackText{
			Type: "mrkdwn", Text: fmt.Sprintf("*%s*\n%s\n<%s|Open in ctxflow>", title, body, m.URL),
		}}},
	}
}

// comparatorWords is how a notice says on which side of the threshold a value is.
var comparatorWords = map[string]string{">": "above", ">=": "at or above", "<": "below", "<=": "at or below"}

// noticeBody is what the notice of a rule says when it fires with value.
func noticeBody(r AlertRule, value float64, project, environment string) string {
	metric, _ := findMetric(r.Metric)
	current, limit := withUnit(value, metric, r.Stat), withUnit(r.Threshold, metric, r.Stat)
	if r.Metric == metricIngestSilence {
		return fmt.Sprintf("Nothing was received for %s (%s %s) in %s / %s.",
			current, comparatorWords[r.Comparator], limit, project, environment)
	}
	return fmt.Sprintf("%s (%s) is %s, %s %s, over %s in %s / %s.", metric.Label, r.Stat, current,
		comparatorWords[r.Comparator], limit, lastWindow(r.WindowSeconds), project, environment)
}

// lastWindow is a window as a sentence says it: "the last 15 minutes", "the last hour", "the last 6 hours".
func lastWindow(seconds int32) string {
	switch {
	case seconds == 3600:
		return "the last hour"
	case seconds%3600 == 0:
		return fmt.Sprintf("the last %d hours", seconds/3600)
	}
	return fmt.Sprintf("the last %d minutes", seconds/60)
}

// withUnit is a value of a metric as a person reads it: milliseconds in seconds with one decimal, a ratio as a
// percentage, minutes, and a count with its thousands separated and its unit.
func withUnit(value float64, m Metric, stat string) string {
	switch {
	case stat == statRatio:
		return strings.TrimSuffix(strconv.FormatFloat(value*100, 'f', 1, 64), ".0") + "%"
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
