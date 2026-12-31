// Package alerts holds the alert rules of a project: a rule watches one metric of one environment, a periodic kind
// evaluates the due ones, and an episode lasts from the breach to the resolution. A rule that fires writes a
// notification of the environment, and its resolution ends it.
package alerts
