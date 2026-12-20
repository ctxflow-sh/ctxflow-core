package apikeys

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/db"
)

// resolveByHash resolves a stored hash to its key, or nil when it is unknown or revoked.
func resolveByHash(ctx context.Context, tx db.Unscoped, hash string) (*Key, error) {
	row, err := New(db.Q(tx)).ResolveAPIKey(ctx, hash)
	if errors.Is(err, db.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("resolve api key: %w", err)
	}
	return &Key{KeyID: row.KeyID, TenantID: row.TenantID, ProjectID: row.ProjectID, EnvironmentID: row.EnvironmentID}, nil
}

// recordRejection records a rejection through the SECURITY DEFINER function.
func recordRejection(ctx context.Context, tx db.Unscoped, hash, prefix string) error {
	if err := New(db.Q(tx)).RecordAPIKeyRejection(ctx, RecordAPIKeyRejectionParams{Hash: hash, Prefix: prefix}); err != nil {
		return fmt.Errorf("record api key rejection: %w", err)
	}
	return nil
}

// touch sets last_used_at of a key, at most once per minute, but at once after a rejection.
func touch(ctx context.Context, tx db.TenantTx, keyID string) error {
	if err := New(db.Q(tx)).TouchAPIKey(ctx, keyID); err != nil {
		return fmt.Errorf("touch api key: %w", err)
	}
	return nil
}

// readKeyTarget is the project name, environment name and slug of the key's environment, and the time of the newest
// event of its chain (nil for an empty chain).
func readKeyTarget(ctx context.Context, tx db.TenantTx, key Key) (project, environment, slug string, last *time.Time, err error) {
	q := New(db.Q(tx))
	target, err := q.GetKeyTarget(ctx, GetKeyTargetParams{TenantID: key.TenantID, ProjectID: key.ProjectID, EnvironmentID: key.EnvironmentID})
	if err != nil {
		return "", "", "", nil, fmt.Errorf("whoami: key without environment: %w", err)
	}
	at, err := q.GetLastEventAt(ctx, GetLastEventAtParams{TenantID: key.TenantID, ProjectID: key.ProjectID, EnvironmentID: key.EnvironmentID})
	switch {
	case errors.Is(err, db.ErrNoRows):
		return target.Project, target.Environment, target.Slug, nil, nil
	case err != nil:
		return "", "", "", nil, fmt.Errorf("whoami: last event: %w", err)
	}
	return target.Project, target.Environment, target.Slug, &at, nil
}
