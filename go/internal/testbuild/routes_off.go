//go:build !testbuild

package testbuild

import "github.com/ctxflow-sh/ctxflow-core/go/internal/platform/api"

// Register adds nothing in a default build.
func Register(*api.API, Hooks) {}

// SlackOrigin is empty in a default build: Slack is always Slack.
func SlackOrigin() string { return "" }
