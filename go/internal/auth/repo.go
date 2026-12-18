package auth

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/db"
)

// errGone says that the row a lookup was after does not exist.
var errGone = errors.New("auth: no such row")

func found[T any](v T, err error, what string) (T, error) {
	if errors.Is(err, db.ErrNoRows) {
		return v, errGone
	}
	if err != nil {
		return v, fmt.Errorf("%s: %w", what, err)
	}
	return v, nil
}

func sessionByToken(ctx context.Context, tx db.Unscoped, token string) (FindSessionRow, error) {
	row, err := New(db.Q(tx)).FindSession(ctx, token)
	return found(row, err, "find session")
}

func renewSessionRow(ctx context.Context, tx db.Unscoped, token string, expiresAt, now time.Time) (bool, error) {
	n, err := New(db.Q(tx)).RenewSession(ctx, RenewSessionParams{ExpiresAt: expiresAt, UpdatedAt: now, Token: token})
	if err != nil {
		return false, fmt.Errorf("renew session: %w", err)
	}
	return n > 0, nil
}

func dropSession(ctx context.Context, tx db.Unscoped, token string) error {
	if err := New(db.Q(tx)).DeleteSession(ctx, token); err != nil {
		return fmt.Errorf("delete session: %w", err)
	}
	return nil
}

func resetActiveOrganization(ctx context.Context, tx db.Unscoped, sessionID, organizationID string) error {
	err := New(db.Q(tx)).ClearActiveOrganization(ctx, ClearActiveOrganizationParams{SessionID: sessionID, OrganizationID: &organizationID})
	if err != nil {
		return fmt.Errorf("clear active organization: %w", err)
	}
	return nil
}

func membershipOf(ctx context.Context, tx db.Unscoped, userID, organizationID string) (FindMembershipRow, error) {
	row, err := New(db.Q(tx)).FindMembership(ctx, FindMembershipParams{UserID: userID, OrganizationID: organizationID})
	return found(row, err, "find membership")
}

// organizationDeleted tells whether the organization is marked deleted; errGone when there is none.
func organizationDeleted(ctx context.Context, tx db.Unscoped, id string) (bool, error) {
	deleted, err := New(db.Q(tx)).FindOrganizationState(ctx, id)
	return found(deleted, err, "find organization")
}

func findKey(ctx context.Context, tx db.Unscoped, keyHash string) (FindKeyByHashRow, error) {
	row, err := New(db.Q(tx)).FindKeyByHash(ctx, keyHash)
	return found(row, err, "find key")
}

func dropKey(ctx context.Context, tx db.Unscoped, id string) error {
	if err := New(db.Q(tx)).DeleteKey(ctx, id); err != nil {
		return fmt.Errorf("delete key: %w", err)
	}
	return nil
}

// countKeyRequest counts one request of the key and records its use; false when the limit is reached.
func countKeyRequest(ctx context.Context, tx db.Unscoped, id string, window time.Duration, maxRequests int) (bool, error) {
	if err := New(db.Q(tx)).TouchKey(ctx, id); err != nil {
		return false, fmt.Errorf("touch key: %w", err)
	}
	n, err := New(db.Q(tx)).ConsumeKeyRate(ctx, ConsumeKeyRateParams{ID: id, WindowSeconds: window.Seconds(), MaxRequests: float64(maxRequests)})
	if err != nil {
		return false, fmt.Errorf("consume key rate: %w", err)
	}
	return n > 0, nil
}

// projectExists tells whether the tenant has the project.
func hasProject(ctx context.Context, tx db.TenantTx, tenantID, projectID string) (bool, error) {
	_, err := New(db.Q(tx)).ProjectExists(ctx, ProjectExistsParams{TenantID: tenantID, ID: projectID})
	if errors.Is(err, db.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("find project: %w", err)
	}
	return true, nil
}

// hasKey is nil when the key row exists, and errGone when it does not.
func hasKey(ctx context.Context, tx db.Unscoped, id string) (string, error) {
	got, err := New(db.Q(tx)).KeyExists(ctx, id)
	return found(got, err, "find key")
}
