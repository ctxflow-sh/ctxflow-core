package alerts

import (
	"slices"
	"strings"
)

// The types of a channel.
const (
	channelEmail   = "email"
	channelSlack   = "slack"
	channelWebhook = "webhook"
)

// The states of the stored secrets of a channel.
const (
	secretOK           = "ok"
	secretNeedsRenewal = "needs_new_secret"
)

// The fixed caps of the channels.
const (
	maxChannels     = 20
	maxRecipients   = 10
	maxRuleChannels = 5
)

// shownURLCharacters is how much of the end of a URL the hint of a channel shows.
const shownURLCharacters = 4

// slackOrigin is where every Slack incoming webhook is.
const slackOrigin = "https://hooks.slack.com"

// isSlackURL is whether target is an incoming webhook of origin.
func isSlackURL(origin, target string) bool {
	path, ok := strings.CutPrefix(target, origin+"/services/")
	return ok && path != "" && !strings.ContainsAny(path, " \t\r\n#")
}

// urlHint is what of the URL of a channel may be shown: its host and its last characters.
func urlHint(host, target string) string {
	runes := []rune(target)
	return host + " …" + string(runes[max(0, len(runes)-shownURLCharacters):])
}

// distinct is the ids with no repeats, never nil.
func distinct(ids []string) []string {
	out := append([]string{}, ids...)
	slices.Sort(out)
	return slices.Compact(out)
}

// isHTTPS says whether the URL is an https one.
func isHTTPS(target string) bool {
	return strings.HasPrefix(strings.ToLower(target), "https://")
}
