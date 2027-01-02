//go:build !testbuild

package testbuild

import "github.com/ctxflow-sh/ctxflow-core/go/internal/platform/api"

// Register adds nothing in a default build.
func Register(*api.API, Hooks) {}

// TXTSeam is the resolver the server asks, and what sets its answers in the test build (nothing here).
func TXTSeam(system TXTResolver) (TXTResolver, func(name string, values []string)) {
	return system, nil
}

// SlackOrigin is empty in a default build: Slack is always Slack.
func SlackOrigin() string { return "" }
