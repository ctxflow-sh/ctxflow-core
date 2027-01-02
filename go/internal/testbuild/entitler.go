package testbuild

import (
	"context"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/license"
)

// Entitler gives the entitlements of an organization; the license service implements it.
type Entitler interface {
	Entitlements(ctx context.Context, tenantID string) (license.Entitlements, error)
}

// TXTResolver reads the TXT records of a DNS name.
type TXTResolver interface {
	LookupTXT(ctx context.Context, name string) ([]string, error)
}
