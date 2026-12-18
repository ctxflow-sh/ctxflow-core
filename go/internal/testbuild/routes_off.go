//go:build !testbuild

package testbuild

import "github.com/ctxflow-sh/ctxflow-core/go/internal/platform/api"

// Register adds nothing in a default build.
func Register(*api.API, Entitler) {}
