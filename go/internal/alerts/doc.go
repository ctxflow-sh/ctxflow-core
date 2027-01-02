// Package alerts holds the alert rules of a project: a rule watches one metric of one environment, a periodic kind
// evaluates the due ones, and an episode lasts from the breach to the resolution. A rule that fires writes a
// notification of the environment, and its resolution ends it. A rule may also send to channels of its project (email,
// Slack, webhook): the evaluation writes the deliveries and another periodic kind sends them.
package alerts
