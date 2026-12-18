package testbuild

import (
	"context"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/license"
)

// Entitler gives the entitlements of an organization; the license service implements it.
type Entitler interface {
	Entitlements(ctx context.Context, tenantID string) (license.Entitlements, error)
}
