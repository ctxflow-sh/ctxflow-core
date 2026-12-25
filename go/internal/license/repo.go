package license

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/db"
)

// The tables of the license are in their own Postgres schema; product tables never join them. The instance tables
// are not tenant tables: they run in db.WithoutTenant, each call in its own short transaction (a call to the hub
// must never sit in one), except storeInstanceCert, which is one transaction. The org cert is a tenant table.

func instanceOf(row LicensingInstance, databaseNow time.Time) InstanceRecord {
	return InstanceRecord{
		ID: row.ID, MaxSeenNow: row.MaxSeenNow, LastAttemptAt: row.LastAttemptAt, ClockSkewSeconds: row.ClockSkewSeconds,
		DatabaseNow: databaseNow,
	}
}

// touchInstance returns the instance row, created by the first caller (on conflict do nothing) so every replica reads
// the same id. The clock reading is raised to now in the same transaction, never lowered.
func touchInstance(ctx context.Context, tx db.Unscoped, newID string, now int64) (InstanceRecord, error) {
	q := New(db.Q(tx))
	if err := q.InsertInstance(ctx, newID); err != nil {
		return InstanceRecord{}, fmt.Errorf("insert instance: %w", err)
	}
	row, err := q.RaiseMaxSeenNow(ctx, now)
	if err != nil {
		return InstanceRecord{}, fmt.Errorf("raise clock reading: %w", err)
	}
	return instanceOf(row.LicensingInstance, row.DatabaseNow.Time), nil
}

// findInstance reads the instance row without writing; false before the first start created it.
func findInstance(ctx context.Context, tx db.Unscoped) (InstanceRecord, bool, error) {
	row, err := New(db.Q(tx)).GetInstance(ctx)
	if errors.Is(err, db.ErrNoRows) {
		return InstanceRecord{}, false, nil
	}
	if err != nil {
		return InstanceRecord{}, false, fmt.Errorf("read instance: %w", err)
	}
	return instanceOf(row.LicensingInstance, row.DatabaseNow.Time), true, nil
}

// findInstanceLicense reads the stored cert of the instance; false when there is none.
func findInstanceLicense(ctx context.Context, tx db.Unscoped) (CertRecord, bool, error) {
	row, err := New(db.Q(tx)).GetInstanceLicense(ctx)
	if errors.Is(err, db.ErrNoRows) {
		return CertRecord{}, false, nil
	}
	if err != nil {
		return CertRecord{}, false, fmt.Errorf("read instance license: %w", err)
	}
	return CertRecord{CertRaw: row.CertRaw, RenewalToken: row.RenewalToken, LastRenewedAt: row.LastRenewedAt}, true, nil
}

// recordAttempt records a failed call: the background sync waits an hour from now before it tries again.
func recordAttempt(ctx context.Context, tx db.Unscoped) error {
	if err := New(db.Q(tx)).MarkAttempt(ctx); err != nil {
		return fmt.Errorf("mark attempt: %w", err)
	}
	return nil
}

// takeLease takes the lease on the hub calls for 2 minutes; false when another node holds it. The
// lease is a row with a deadline, not an advisory lock. The instance row must exist.
func takeLease(ctx context.Context, tx db.Unscoped, owner string) (bool, error) {
	_, err := New(db.Q(tx)).AcquireLease(ctx, owner)
	if errors.Is(err, db.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("acquire lease: %w", err)
	}
	return true, nil
}

// dropLease releases the lease of owner; a no-op when it no longer holds it.
func dropLease(ctx context.Context, tx db.Unscoped, owner string) error {
	if err := New(db.Q(tx)).ReleaseLease(ctx, owner); err != nil {
		return fmt.Errorf("release lease: %w", err)
	}
	return nil
}

// grantWrite is what a cert from the hub adds to the write: the lease it is guarded by and the clock skew.
type grantWrite struct {
	leaseOwner  string
	skewSeconds *int32
}

// certWrite is a verified cert to store as the license of the instance.
type certWrite struct {
	raw       string
	licenseID string
	iat       int64
	// storedToken is the (sealed) renewal token of a grant.
	storedToken string
	grant       *grantWrite
	// replaces, when set, reports that the write would replace the stored license; it is then refused.
	replaces func(CertRecord) bool
}

// storeResult is the outcome of storeInstanceCert.
type storeResult int

const (
	stored storeResult = iota
	storedOlder
	storedLeaseLost
)

// errReplaceRefused rolls the instance cert write back: it would replace a license without a confirmation.
var errReplaceRefused = errors.New("license: replacement not confirmed")

// storeInstanceCert stores a verified cert as the license of the instance, in the transaction tx. The high-water iat
// of the license is raised first: older than it is refused, whatever was stored since. With a grant the renewal token
// is stored too, the renewal clock restarts, and the write is guarded by the lease owner.
func storeInstanceCert(ctx context.Context, tx db.Unscoped, in certWrite) (storeResult, error) {
	q := New(db.Q(tx))
	if in.grant != nil {
		held, err := q.HoldLease(ctx, HoldLeaseParams{SkewSeconds: in.grant.skewSeconds, Owner: in.grant.leaseOwner})
		if err != nil {
			return 0, fmt.Errorf("hold lease: %w", err)
		}
		if held == 0 {
			return storedLeaseLost, nil
		}
	}
	raised, err := q.RaiseIat(ctx, RaiseIatParams{LicenseID: in.licenseID, Iat: in.iat})
	if err != nil {
		return 0, fmt.Errorf("raise iat: %w", err)
	}
	if raised == 0 {
		return storedOlder, nil
	}
	if err := refuseReplacement(ctx, tx, in); err != nil {
		return 0, err
	}
	if in.grant == nil {
		err = q.StorePastedCert(ctx, StorePastedCertParams{CertRaw: in.raw, LicenseID: in.licenseID, Iat: in.iat})
	} else {
		token := in.storedToken
		err = q.StoreGrantedCert(ctx, StoreGrantedCertParams{CertRaw: in.raw, LicenseID: in.licenseID, Iat: in.iat, RenewalToken: &token})
	}
	if err != nil {
		return 0, fmt.Errorf("store cert: %w", err)
	}
	return stored, nil
}

// refuseReplacement returns errReplaceRefused when in may not replace the license the instance holds now.
func refuseReplacement(ctx context.Context, tx db.Unscoped, in certWrite) error {
	if in.replaces == nil {
		return nil
	}
	held, found, err := findInstanceLicense(ctx, tx)
	if err != nil {
		return err
	}
	if found && in.replaces(held) {
		return errReplaceRefused
	}
	return nil
}

// orgExists is true when the organization exists.
func orgExists(ctx context.Context, tx db.Unscoped, orgID string) (bool, error) {
	known, err := New(db.Q(tx)).OrganizationExists(ctx, orgID)
	if err != nil {
		return false, fmt.Errorf("check organization: %w", err)
	}
	return known, nil
}

// recordIat raises the high-water iat of a license inside the org write transaction; false when iat is older.
func recordIat(ctx context.Context, tx db.TenantTx, licenseID string, iat int64) (bool, error) {
	n, err := New(db.Q(tx)).RaiseIat(ctx, RaiseIatParams{LicenseID: licenseID, Iat: iat})
	if err != nil {
		return false, fmt.Errorf("raise iat: %w", err)
	}
	return n > 0, nil
}

// putOrgCert stores the org cert unless the org holds a newer one; false when refused.
func putOrgCert(ctx context.Context, tx db.TenantTx, orgID, raw, licenseID string, iat int64) (bool, error) {
	n, err := New(db.Q(tx)).UpsertOrgCert(ctx, UpsertOrgCertParams{OrgID: orgID, CertRaw: raw, LicenseID: licenseID, Iat: iat})
	if err != nil {
		return false, fmt.Errorf("store org cert: %w", err)
	}
	return n > 0, nil
}

// orgCertRaw is the stored cert text of an organization; false when it has none.
func orgCertRaw(ctx context.Context, tx db.TenantTx, orgID string) (string, bool, error) {
	raw, err := New(db.Q(tx)).GetOrgCert(ctx, orgID)
	if errors.Is(err, db.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, fmt.Errorf("read org cert: %w", err)
	}
	return raw, true, nil
}
