package environments

import (
	"context"
	"time"

	"github.com/google/uuid"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/audit"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/license"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/limits"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/apierr"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/db"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/names"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/tenant"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/wire"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/purge"
)

// maxNameLength is the longest environment name, in characters.
const maxNameLength = 40

// Entitler gives the entitlements (the limits) of a tenant.
type Entitler interface {
	Entitlements(ctx context.Context, tenantID string) (license.Entitlements, error)
}

// Purger is the soft delete of environments.
type Purger interface {
	MarkDeleted(ctx context.Context, scope purge.Scope, t purge.Target, requestedBy string) (purge.MarkedDeleted, error)
	Restore(ctx context.Context, scope purge.Scope, t purge.Target, cancelledBy string) error
	PurgeNow(ctx context.Context, scope purge.Scope, t purge.Target, expeditedBy string) error
	PendingImpact(ctx context.Context, scope purge.Scope, t purge.Target) (purge.Impact, error)
	DeleteImpact(ctx context.Context, c tenant.Context, scope purge.Scope, t purge.Target) (purge.Impact, error)
}

// Service holds the use cases of the environments module.
type Service struct {
	pool   *db.Pool
	ent    Entitler
	purger Purger
	trail  audit.Source
	// ledgerRetentionDays is the default ledger retention of a new environment; nil keeps the ledger forever.
	ledgerRetentionDays *int
	now                 func() time.Time
}

// NewService returns a Service that works on pool. ledgerRetentionDays is the default ledger retention of the
// environments it creates (nil: forever).
func NewService(pool *db.Pool, ent Entitler, purger Purger, trail audit.Source, ledgerRetentionDays *int) *Service {
	return &Service{pool: pool, ent: ent, purger: purger, trail: trail, ledgerRetentionDays: ledgerRetentionDays, now: time.Now}
}

// List returns the ingest status of every environment of a project; NOT_FOUND when the project is not the tenant's.
func (s *Service) List(ctx context.Context, c tenant.Context, projectID string) (out []StatusRow, err error) {
	o := c.InProject(projectID)
	o.Snapshot = true
	now := s.now()
	err = db.WithTenant(ctx, s.pool, c.TenantID, o, func(ctx context.Context, tx db.TenantTx) error {
		if err := assertProjectLive(ctx, tx, c.TenantID, projectID, false); err != nil {
			return err
		}
		out, err = readStatuses(ctx, tx, c.TenantID, projectID, nil, c.Role, now)
		return err
	})
	return out, err
}

// Status returns the ingest status of one environment; NOT_FOUND when the tenant has none with that id.
func (s *Service) Status(ctx context.Context, c tenant.Context, environmentID string) (out StatusRow, err error) {
	now := s.now()
	err = db.WithEnvironment(ctx, s.pool, c.TenantID, c.ProjectID, environmentID, db.EnvironmentOptions{Snapshot: true},
		func(ctx context.Context, tx db.TenantTx, env db.Environment) error {
			rows, err := readStatuses(ctx, tx, env.TenantID, env.ProjectID, &env.EnvironmentID, c.Role, now)
			if err != nil {
				return err
			}
			for _, r := range rows {
				if r.ID == env.EnvironmentID {
					out = r
					return nil
				}
			}
			return apierr.NewNotFound("Environment not found")
		})
	return out, err
}

// Create makes an environment in a live project (the project row is locked FOR SHARE, so a concurrent delete cannot
// miss it). Its ledger retention is the default, capped by the plan.
func (s *Service) Create(ctx context.Context, c tenant.Context, projectID, name string) (out Environment, err error) {
	name, err = names.Trim(name, maxNameLength)
	if err != nil {
		return Environment{}, err
	}
	slug, err := names.Slug(name)
	if err != nil {
		return Environment{}, err
	}
	ent, err := s.ent.Entitlements(ctx, c.TenantID)
	if err != nil {
		return Environment{}, err
	}
	err = audit.InTenant(ctx, s.trail, s.pool, c.TenantID, audit.ActorOf(c), c.InProject(projectID), func(ctx context.Context, tx db.TenantTx, rec audit.Recorder) error {
		if err := assertProjectLive(ctx, tx, c.TenantID, projectID, true); err != nil {
			return err
		}
		out, err = insert(ctx, tx, InsertEnvironmentParams{
			ID: uuid.NewString(), TenantID: c.TenantID, ProjectID: projectID, Name: name, Slug: slug,
			LedgerRetentionDays: wire.Int32Ptr(limits.Effective(ent.Limits).CapNullable(limits.RetentionMaxDays, s.ledgerRetentionDays)),
		})
		if err != nil {
			return err
		}
		e := environmentEvent(audit.EnvironmentCreated, out)
		e.After = fieldsOf(out)
		return rec.Record(ctx, tx, e)
	})
	return out, err
}

// Rename renames an environment; NOT_FOUND when the project has none with that id. The slug does not change.
func (s *Service) Rename(ctx context.Context, c tenant.Context, projectID, environmentID, name string) (out Environment, err error) {
	name, err = names.Trim(name, maxNameLength)
	if err != nil {
		return Environment{}, err
	}
	err = s.onEnvironment(ctx, c, projectID, environmentID, func(ctx context.Context, tx db.TenantTx, rec audit.Recorder, before Environment) (err error) {
		out, err = rename(ctx, tx, RenameEnvironmentParams{TenantID: c.TenantID, ProjectID: projectID, ID: environmentID, Name: name})
		if err != nil {
			return err
		}
		e := environmentEvent(audit.EnvironmentRenamed, out)
		e.Before, e.After = fieldsOf(before), fieldsOf(out)
		return rec.Record(ctx, tx, e)
	})
	return out, err
}

// Settings returns the ledger retention of an environment (nil: forever); NOT_FOUND when there is none.
func (s *Service) Settings(ctx context.Context, c tenant.Context, projectID, environmentID string) (days *int32, err error) {
	err = db.WithTenant(ctx, s.pool, c.TenantID, c.InProject(projectID), func(ctx context.Context, tx db.TenantTx) error {
		days, err = readSettings(ctx, tx, c.TenantID, projectID, environmentID)
		return err
	})
	return days, err
}

// UpdateSettings sets the ledger retention of an environment (nil: forever). NOT_FOUND for a missing environment comes
// before the plan ceiling check; a retention already stored above a lowered limit stays until it is changed.
func (s *Service) UpdateSettings(ctx context.Context, c tenant.Context, projectID, environmentID string, days *int) (out *int32, err error) {
	ent, err := s.ent.Entitlements(ctx, c.TenantID)
	if err != nil {
		return nil, err
	}
	err = s.onEnvironment(ctx, c, projectID, environmentID, func(ctx context.Context, tx db.TenantTx, rec audit.Recorder, before Environment) (err error) {
		if err := limits.Effective(ent.Limits).CheckCeilingOrForever(limits.RetentionMaxDays, days); err != nil {
			return err
		}
		if out, err = updateSettings(ctx, tx, c.TenantID, projectID, environmentID, days); err != nil {
			return err
		}
		after := before
		after.LedgerRetentionDays = out
		e := environmentEvent(audit.EnvironmentSettingsUpdated, after)
		e.Before, e.After = fieldsOf(before), fieldsOf(after)
		return rec.Record(ctx, tx, e)
	})
	return out, err
}

// onEnvironment runs change on an environment of the project, locked, with the recorder of the organization.
func (s *Service) onEnvironment(ctx context.Context, c tenant.Context, projectID, environmentID string,
	change func(ctx context.Context, tx db.TenantTx, rec audit.Recorder, before Environment) error,
) error {
	return audit.InTenant(ctx, s.trail, s.pool, c.TenantID, audit.ActorOf(c), c.InProject(projectID), func(ctx context.Context, tx db.TenantTx, rec audit.Recorder) error {
		before, err := hold(ctx, tx, c.TenantID, projectID, environmentID)
		if err != nil {
			return err
		}
		return change(ctx, tx, rec, before)
	})
}

// fieldsOf is what the audit trail holds of an environment.
func fieldsOf(e Environment) audit.EnvironmentFields {
	return audit.EnvironmentFields{Name: e.Name, LedgerRetentionDays: e.LedgerRetentionDays}
}

func environmentEvent(action audit.Action, e Environment) audit.Event {
	return audit.Event{Action: action, ProjectID: e.ProjectID, EnvironmentID: e.ID, TargetID: e.ID, TargetLabel: e.Name}
}

func target(c tenant.Context, projectID, environmentID string) purge.Target {
	return purge.Target{TenantID: c.TenantID, ProjectID: projectID, EnvironmentID: environmentID}
}

// Delete puts the environment in its grace period: it disappears at once and its keys stop working.
func (s *Service) Delete(ctx context.Context, c tenant.Context, projectID, environmentID string) (purge.MarkedDeleted, error) {
	return s.purger.MarkDeleted(ctx, purge.ScopeEnvironment, target(c, projectID, environmentID), c.AuditRef())
}

// DeleteImpact is what deleting the environment would remove, in one consistent snapshot.
func (s *Service) DeleteImpact(ctx context.Context, c tenant.Context, projectID, environmentID string) (purge.Impact, error) {
	return s.purger.DeleteImpact(ctx, c, purge.ScopeEnvironment, target(c, projectID, environmentID))
}

// PendingImpact is what "delete now" removes for an environment pending deletion.
func (s *Service) PendingImpact(ctx context.Context, c tenant.Context, projectID, environmentID string) (purge.Impact, error) {
	return s.purger.PendingImpact(ctx, purge.ScopeEnvironment, target(c, projectID, environmentID))
}

// PurgeNow deletes a pending environment now; irreversible.
func (s *Service) PurgeNow(ctx context.Context, c tenant.Context, projectID, environmentID string) error {
	return s.purger.PurgeNow(ctx, purge.ScopeEnvironment, target(c, projectID, environmentID), c.AuditRef())
}

// Restore brings back an environment in its grace period.
func (s *Service) Restore(ctx context.Context, c tenant.Context, projectID, environmentID string) error {
	return s.purger.Restore(ctx, purge.ScopeEnvironment, target(c, projectID, environmentID), c.AuditRef())
}
