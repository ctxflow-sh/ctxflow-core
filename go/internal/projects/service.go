package projects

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

// Entitler gives the entitlements (the limits) of a tenant.
type Entitler interface {
	Entitlements(ctx context.Context, tenantID string) (license.Entitlements, error)
}

// Purger is the soft delete of projects and their environments.
type Purger interface {
	MarkDeleted(ctx context.Context, scope purge.Scope, t purge.Target, requestedBy string) (purge.MarkedDeleted, error)
	Restore(ctx context.Context, scope purge.Scope, t purge.Target, cancelledBy string) error
	PurgeNow(ctx context.Context, scope purge.Scope, t purge.Target, expeditedBy string) error
	ListPending(ctx context.Context, scope purge.Scope, tenantID, projectID string) ([]purge.Pending, error)
	PendingImpact(ctx context.Context, scope purge.Scope, t purge.Target) (purge.Impact, error)
	DeleteImpact(ctx context.Context, c tenant.Context, scope purge.Scope, t purge.Target) (purge.Impact, error)
}

// ScoreFields gives a new project its default score fields, in the transaction that creates it.
type ScoreFields interface {
	CreateDefaultFields(ctx context.Context, tx db.TenantTx, tenantID, projectID string) error
}

// Service holds the use cases of the projects module.
type Service struct {
	pool   *db.Pool
	ent    Entitler
	purger Purger
	fields ScoreFields
	trail  audit.Source
	// ledgerRetentionDays is the default ledger retention of a new environment; nil keeps the ledger forever.
	ledgerRetentionDays *int
	now                 func() time.Time
}

// NewService returns a Service that works on pool. ledgerRetentionDays is the default ledger retention of the
// environments it creates (nil: forever).
func NewService(pool *db.Pool, ent Entitler, purger Purger, fields ScoreFields, trail audit.Source, ledgerRetentionDays *int) *Service {
	return &Service{pool: pool, ent: ent, purger: purger, fields: fields, trail: trail, ledgerRetentionDays: ledgerRetentionDays, now: time.Now}
}

// options is the transaction of a caller: read-only, and limited to the caller's project when it has one.
func options(c tenant.Context) db.Options {
	return db.Options{Snapshot: true, LimitProjectID: c.ProjectID}
}

// List returns the projects of the caller's tenant, newest first; a caller limited to one project gets only it.
func (s *Service) List(ctx context.Context, c tenant.Context) (out []Project, err error) {
	err = db.WithTenant(ctx, s.pool, c.TenantID, options(c), func(ctx context.Context, tx db.TenantTx) error {
		out, err = list(ctx, tx, c.TenantID, c.ProjectID)
		return err
	})
	return out, err
}

// Get returns one project of the caller's tenant, or a NOT_FOUND domain error. A caller limited to one project gets
// NOT_FOUND for any other, the same answer as for a project that does not exist.
func (s *Service) Get(ctx context.Context, c tenant.Context, projectID string) (out Project, err error) {
	if !c.CanSee(projectID) {
		return Project{}, apierr.NewNotFound(notFoundMessage)
	}
	o := c.InProject(projectID)
	o.Snapshot = true
	err = db.WithTenant(ctx, s.pool, c.TenantID, o, func(ctx context.Context, tx db.TenantTx) error {
		out, err = find(ctx, tx, c.TenantID, projectID)
		return err
	})
	return out, err
}

// Create makes a project with its default environments and score fields, in one transaction. Existing projects stay when the limit is
// lowered; only a new one is refused. Concurrent creations are serialized so that they cannot all read the same count.
func (s *Service) Create(ctx context.Context, c tenant.Context, name, kind string) (out Project, err error) {
	// A key limited to a project cannot make another one.
	if c.ProjectID != "" {
		return Project{}, apierr.NewForbidden("")
	}
	name, err = names.Trim(name, maxNameLength)
	if err != nil {
		return Project{}, err
	}
	slug, err := names.Slug(name)
	if err != nil {
		return Project{}, err
	}
	ent, err := s.ent.Entitlements(ctx, c.TenantID)
	if err != nil {
		return Project{}, err
	}
	rec, err := s.trail.For(ctx, c.TenantID, audit.ActorOf(c))
	if err != nil {
		return Project{}, err
	}
	err = db.WithTenant(ctx, s.pool, c.TenantID, db.Options{}, func(ctx context.Context, tx db.TenantTx) error {
		out, err = s.createIn(ctx, tx, c.TenantID, limits.Effective(ent.Limits), newProject{name: name, slug: slug, kind: kind})
		if err != nil {
			return err
		}
		return rec.Record(ctx, tx, projectEvent(audit.ProjectCreated, out, nil, new(fieldsOf(out))))
	})
	return out, err
}

// newProject is what a creation needs once the name is checked.
type newProject struct{ name, slug, kind string }

func (s *Service) createIn(ctx context.Context, tx db.TenantTx, tenantID string, effective limits.Effective, p newProject) (Project, error) {
	deleted, err := organizationDeleted(ctx, tx, tenantID)
	if err != nil {
		return Project{}, err
	}
	if deleted {
		return Project{}, apierr.NewForbidden("This organization was deleted")
	}
	if _, limited := effective[string(limits.ProjectsMax)]; limited {
		if err := serializeByLimit(ctx, tx, string(limits.ProjectsMax), tenantID); err != nil {
			return Project{}, err
		}
	}
	used, err := countProjects(ctx, tx, tenantID)
	if err != nil {
		return Project{}, err
	}
	if err := effective.Check(limits.ProjectsMax, int64(used)); err != nil {
		return Project{}, err
	}
	inserted, err := insert(ctx, tx, InsertProjectParams{
		ID: uuid.NewString(), TenantID: tenantID, Name: p.name, Slug: p.slug, Kind: p.kind,
		TextRetentionDays: wire.Int32(effective.Cap(limits.RetentionMaxDays, defaultTextRetentionDays)),
	})
	if err != nil {
		return Project{}, err
	}
	retention := effective.CapNullable(limits.RetentionMaxDays, s.ledgerRetentionDays)
	if err := insertEnvironments(ctx, tx, tenantID, inserted.ID, retention, environmentsOf(s.now()), uuid.NewString); err != nil {
		return Project{}, err
	}
	if err := s.fields.CreateDefaultFields(ctx, tx, tenantID, inserted.ID); err != nil {
		return Project{}, err
	}
	return inserted, nil
}

// Rename renames a project. The slug is its stable identifier and does not change; the name is not unique.
func (s *Service) Rename(ctx context.Context, c tenant.Context, projectID, name string) (out Project, err error) {
	name, err = names.Trim(name, maxNameLength)
	if err != nil {
		return Project{}, err
	}
	rec, err := s.trail.For(ctx, c.TenantID, audit.ActorOf(c))
	if err != nil {
		return Project{}, err
	}
	err = db.WithTenant(ctx, s.pool, c.TenantID, c.InProject(projectID), func(ctx context.Context, tx db.TenantTx) error {
		before, err := hold(ctx, tx, c.TenantID, projectID)
		if err != nil {
			return err
		}
		if out, err = rename(ctx, tx, c.TenantID, projectID, name); err != nil {
			return err
		}
		return rec.Record(ctx, tx, projectEvent(audit.ProjectRenamed, out, new(fieldsOf(before)), new(fieldsOf(out))))
	})
	return out, err
}

// SettingsPatch is the text settings to change; a nil field stays as it is.
type SettingsPatch struct {
	StoreText         *bool
	TextRetentionDays *int
}

// UpdateSettings changes the text settings of a project. A retention above the plan ceiling is refused, after the
// check that the project exists.
func (s *Service) UpdateSettings(ctx context.Context, c tenant.Context, projectID string, patch SettingsPatch) (out UpdateProjectSettingsRow, err error) {
	if patch.StoreText == nil && patch.TextRetentionDays == nil {
		return out, apierr.NewValidation([]apierr.ValidationIssue{{Path: []any{}, Message: nothingToChange}})
	}
	ent, err := s.ent.Entitlements(ctx, c.TenantID)
	if err != nil {
		return out, err
	}
	rec, err := s.trail.For(ctx, c.TenantID, audit.ActorOf(c))
	if err != nil {
		return out, err
	}
	err = db.WithTenant(ctx, s.pool, c.TenantID, c.InProject(projectID), func(ctx context.Context, tx db.TenantTx) error {
		// 404 for a missing project comes before the limit check.
		before, err := hold(ctx, tx, c.TenantID, projectID)
		if err != nil {
			return err
		}
		if patch.TextRetentionDays != nil {
			if err := limits.Effective(ent.Limits).CheckCeilingOrForever(limits.RetentionMaxDays, patch.TextRetentionDays); err != nil {
				return err
			}
		}
		if out, err = updateSettings(ctx, tx, c.TenantID, projectID, patch); err != nil {
			return err
		}
		after := before
		after.StoreText, after.TextRetentionDays = out.StoreText, out.TextRetentionDays
		return rec.Record(ctx, tx, projectEvent(audit.ProjectSettingsUpdated, after, new(fieldsOf(before)), new(fieldsOf(after))))
	})
	return out, err
}

// fieldsOf is what the audit trail holds of a project.
func fieldsOf(p Project) audit.ProjectFields {
	return audit.ProjectFields{Name: p.Name, Kind: p.Kind, StoreText: p.StoreText, TextRetentionDays: p.TextRetentionDays}
}

func projectEvent(action audit.Action, p Project, before, after *audit.ProjectFields) audit.Event {
	e := audit.Event{Action: action, ProjectID: p.ID, TargetID: p.ID, TargetLabel: p.Name}
	if before != nil {
		e.Before = *before
	}
	if after != nil {
		e.After = *after
	}
	return e
}

// Delete puts the project in its grace period: it disappears at once, its keys stop working.
func (s *Service) Delete(ctx context.Context, c tenant.Context, projectID string) (purge.MarkedDeleted, error) {
	return s.purger.MarkDeleted(ctx, purge.ScopeProject, purge.Target{TenantID: c.TenantID, ProjectID: projectID}, c.AuditRef())
}

// PurgeNow deletes a project in its grace period now; irreversible.
func (s *Service) PurgeNow(ctx context.Context, c tenant.Context, projectID string) error {
	return s.purger.PurgeNow(ctx, purge.ScopeProject, purge.Target{TenantID: c.TenantID, ProjectID: projectID}, c.AuditRef())
}

// Restore brings back a project in its grace period.
func (s *Service) Restore(ctx context.Context, c tenant.Context, projectID string) error {
	return s.purger.Restore(ctx, purge.ScopeProject, purge.Target{TenantID: c.TenantID, ProjectID: projectID}, c.AuditRef())
}

// DeleteImpact is what deleting the project takes with it.
func (s *Service) DeleteImpact(ctx context.Context, c tenant.Context, projectID string) (purge.Impact, error) {
	return s.purger.DeleteImpact(ctx, c, purge.ScopeProject, purge.Target{TenantID: c.TenantID, ProjectID: projectID})
}

// PendingImpact is what restoring or purging the project of the grace period involves.
func (s *Service) PendingImpact(ctx context.Context, c tenant.Context, projectID string) (purge.Impact, error) {
	return s.purger.PendingImpact(ctx, purge.ScopeProject, purge.Target{TenantID: c.TenantID, ProjectID: projectID})
}

// DeletedEnvironments lists the environments of a project in their grace period.
func (s *Service) DeletedEnvironments(ctx context.Context, c tenant.Context, projectID string) ([]purge.Pending, error) {
	return s.purger.ListPending(ctx, purge.ScopeEnvironment, c.TenantID, projectID)
}
