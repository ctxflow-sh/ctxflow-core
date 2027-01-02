package evals

import (
	"cmp"
	"context"
	"strings"

	"github.com/google/uuid"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/audit"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/license"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/limits"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/apierr"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/db"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/projectscope"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/scoring"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/tenant"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/textx"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/wire"
)

// Entitler gives the entitlements (the limits) of a tenant.
type Entitler interface {
	Entitlements(ctx context.Context, tenantID string) (license.Entitlements, error)
}

// Service holds the use cases of the evals module.
type Service struct {
	pool  *db.Pool
	ent   Entitler
	trail audit.Source
	turns TraceTurns
}

// TraceTurns reads the turns of traces, in the transaction of the caller. A trace with no span is absent.
type TraceTurns interface {
	TraceTurns(ctx context.Context, tx db.TenantTx, env db.Environment, traceIDs []string) (map[string]scoring.TraceTurn, error)
}

// WithTraceTurns sets who reads the turns of the listed scores; without it they are listed with their trace ids only.
func (s *Service) WithTraceTurns(turns TraceTurns) { s.turns = turns }

// NewService returns a Service that works on pool.
func NewService(pool *db.Pool, ent Entitler, trail audit.Source) *Service {
	return &Service{pool: pool, ent: ent, trail: trail}
}

// CreateDefaultFields gives a new project its default fields and the built-in evaluators, in the transaction that
// creates the project.
func (s *Service) CreateDefaultFields(ctx context.Context, tx db.TenantTx, tenantID, projectID string) error {
	if err := tx.InProject(ctx, projectID); err != nil {
		return err
	}
	fields := make(map[string]string, len(defaultFields))
	for i, f := range defaultFields {
		row, err := insert(ctx, tx, InsertScoreConfigParams{
			ID: uuid.NewString(), TenantID: tenantID, ProjectID: projectID, Name: f.name, ValueType: f.valueType,
			AppliesTo: f.appliesTo, Description: f.description, Position: wire.Int32(i), Annotatable: true,
		})
		if err != nil {
			return err
		}
		fields[f.name] = row.ID
	}
	return createBuiltInEvaluators(ctx, tx, tenantID, projectID, fields)
}

// inProject runs fn in a transaction on a live project of the caller; NOT_FOUND for any other project.
func (s *Service) inProject(ctx context.Context, c tenant.Context, projectID string, o db.Options, fn func(context.Context, db.TenantTx) error) error {
	if !textx.IsStorable(projectID) {
		return apierr.NewNotFound(projectNotFoundMessage)
	}
	o.ProjectID, o.LimitProjectID = projectID, c.ProjectID
	return db.WithTenant(ctx, s.pool, c.TenantID, o, func(ctx context.Context, tx db.TenantTx) error {
		if err := projectscope.Require(ctx, tx, c.TenantID, projectID); err != nil {
			return err
		}
		return fn(ctx, tx)
	})
}

// onField is inProject for a use case on one field: an id the database cannot hold is a field that does not exist.
func (s *Service) onField(ctx context.Context, c tenant.Context, projectID, configID string, fn func(context.Context, db.TenantTx) error) error {
	if !textx.IsStorable(configID) {
		return apierr.NewNotFound(fieldNotFoundMessage)
	}
	return s.inProject(ctx, c, projectID, db.Options{}, fn)
}

// ListFields returns the fields of a project in their order; the archived ones only on request.
func (s *Service) ListFields(ctx context.Context, c tenant.Context, projectID string, includeArchived bool) (out []ScoreConfig, err error) {
	err = s.inProject(ctx, c, projectID, db.Options{Snapshot: true}, func(ctx context.Context, tx db.TenantTx) error {
		out, err = list(ctx, tx, c.TenantID, projectID, includeArchived)
		return err
	})
	return out, err
}

// NewField is a field to add to a project.
type NewField struct {
	Name, ValueType, Description string
	// AppliesTo is what the field scores; an answer when empty.
	AppliesTo   string
	Annotatable bool
}

// CreateField adds a field at the end of the list. A name the project has, archived or not, is a CONFLICT.
func (s *Service) CreateField(ctx context.Context, c tenant.Context, projectID string, f NewField) (out ScoreConfig, err error) {
	name, err := trimName(f.Name)
	if err != nil {
		return ScoreConfig{}, err
	}
	if err := checkStorable("description", f.Description); err != nil {
		return ScoreConfig{}, err
	}
	effective, err := s.FieldLimits(ctx, c.TenantID)
	if err != nil {
		return ScoreConfig{}, err
	}
	createdBy := c.AuditRef()
	rec, err := s.trail.For(ctx, c.TenantID, audit.ActorOf(c))
	if err != nil {
		return ScoreConfig{}, err
	}
	err = s.inProject(ctx, c, projectID, db.Options{}, func(ctx context.Context, tx db.TenantTx) error {
		position, err := checkRoom(ctx, tx, effective, c.TenantID, projectID)
		if err != nil {
			return err
		}
		out, err = insert(ctx, tx, InsertScoreConfigParams{
			ID: uuid.NewString(), TenantID: c.TenantID, ProjectID: projectID, Name: name, ValueType: f.ValueType,
			AppliesTo: cmp.Or(f.AppliesTo, AppliesAnswer), Description: strings.TrimSpace(f.Description), Position: position, Annotatable: f.Annotatable, CreatedBy: &createdBy,
		})
		if err != nil {
			return err
		}
		e := fieldEvent(audit.ScoreFieldCreated, out)
		e.After = scoreFieldFields(out)
		return rec.Record(ctx, tx, e)
	})
	return out, err
}

// checkRoom is LIMIT_EXCEEDED when the project cannot take one more active field; else it gives the position of a new
// one. It holds the lock of the project's fields until the transaction ends, so concurrent writers cannot pass the
// limit together.
func checkRoom(ctx context.Context, tx db.TenantTx, effective limits.Effective, tenantID, projectID string) (int32, error) {
	if err := lockActive(ctx, tx, projectID); err != nil {
		return 0, err
	}
	now, err := totals(ctx, tx, tenantID, projectID)
	if err != nil {
		return 0, err
	}
	return now.NextPosition, effective.Check(limits.ScoreFieldsMax, now.Active)
}

// FieldPatch is what to change in a field; a nil value stays as it is. The value type cannot change.
type FieldPatch struct {
	Description *string
	Position    *int
	Annotatable *bool
}

// UpdateField changes the description, the position or the annotatable flag of a field.
func (s *Service) UpdateField(ctx context.Context, c tenant.Context, projectID, configID string, patch FieldPatch) (out ScoreConfig, err error) {
	if patch.Description == nil && patch.Position == nil && patch.Annotatable == nil {
		return ScoreConfig{}, apierr.NewValidation([]apierr.ValidationIssue{{Path: []any{}, Message: nothingToChange}})
	}
	if patch.Description != nil {
		if err := checkStorable("description", *patch.Description); err != nil {
			return ScoreConfig{}, err
		}
		trimmed := strings.TrimSpace(*patch.Description)
		patch.Description = &trimmed
	}
	rec, err := s.trail.For(ctx, c.TenantID, audit.ActorOf(c))
	if err != nil {
		return ScoreConfig{}, err
	}
	err = s.onField(ctx, c, projectID, configID, func(ctx context.Context, tx db.TenantTx) error {
		before, err := find(ctx, tx, c.TenantID, projectID, configID)
		if err != nil {
			return err
		}
		out, err = update(ctx, tx, UpdateScoreConfigParams{
			TenantID: c.TenantID, ProjectID: projectID, ID: configID,
			Description: patch.Description, Position: wire.Int32Ptr(patch.Position), Annotatable: patch.Annotatable,
		})
		if err != nil {
			return err
		}
		return recordChange(ctx, tx, rec, audit.ScoreFieldUpdated, before, out)
	})
	return out, err
}

// ArchiveField removes a field from the project; its scores and its name stay.
func (s *Service) ArchiveField(ctx context.Context, c tenant.Context, projectID, configID string) (out ScoreConfig, err error) {
	rec, err := s.trail.For(ctx, c.TenantID, audit.ActorOf(c))
	if err != nil {
		return ScoreConfig{}, err
	}
	err = s.onField(ctx, c, projectID, configID, func(ctx context.Context, tx db.TenantTx) error {
		before, err := find(ctx, tx, c.TenantID, projectID, configID)
		if err != nil {
			return err
		}
		out, err = setArchived(ctx, tx, SetScoreConfigArchivedParams{TenantID: c.TenantID, ProjectID: projectID, ID: configID, Archived: true})
		if err != nil {
			return err
		}
		return recordChange(ctx, tx, rec, audit.ScoreFieldArchived, before, out)
	})
	return out, err
}

// RestoreField brings an archived field back; it counts against the limit again. An active field stays as it is.
func (s *Service) RestoreField(ctx context.Context, c tenant.Context, projectID, configID string) (out ScoreConfig, err error) {
	effective, err := s.FieldLimits(ctx, c.TenantID)
	if err != nil {
		return ScoreConfig{}, err
	}
	rec, err := s.trail.For(ctx, c.TenantID, audit.ActorOf(c))
	if err != nil {
		return ScoreConfig{}, err
	}
	err = s.onField(ctx, c, projectID, configID, func(ctx context.Context, tx db.TenantTx) error {
		// The lock comes first: the field read below cannot be restored by another request before the count.
		if err := lockActive(ctx, tx, projectID); err != nil {
			return err
		}
		before, err := find(ctx, tx, c.TenantID, projectID, configID)
		if err != nil {
			return err
		}
		if out, err = s.unarchive(ctx, tx, effective, before); err != nil {
			return err
		}
		return recordChange(ctx, tx, rec, audit.ScoreFieldRestored, before, out)
	})
	return out, err
}

// unarchive is the field active again, which takes room under the limit; one that is active already stays as it is.
func (s *Service) unarchive(ctx context.Context, tx db.TenantTx, effective limits.Effective, f ScoreConfig) (ScoreConfig, error) {
	if f.ArchivedAt == nil {
		return f, nil
	}
	if _, err := checkRoom(ctx, tx, effective, f.TenantID, f.ProjectID); err != nil {
		return ScoreConfig{}, err
	}
	return setArchived(ctx, tx, SetScoreConfigArchivedParams{TenantID: f.TenantID, ProjectID: f.ProjectID, ID: f.ID})
}

func fieldEvent(action audit.Action, f ScoreConfig) audit.Event {
	return audit.Event{Action: action, ProjectID: f.ProjectID, TargetID: f.ID, TargetLabel: f.Name}
}

// recordChange records what an action did to a field.
func recordChange(ctx context.Context, tx db.TenantTx, rec audit.Recorder, action audit.Action, before, after ScoreConfig) error {
	e := fieldEvent(action, after)
	e.Before, e.After = scoreFieldFields(before), scoreFieldFields(after)
	return rec.Record(ctx, tx, e)
}

// scoreFieldFields is what the audit trail holds of a score field.
func scoreFieldFields(f ScoreConfig) audit.ScoreFieldFields {
	return audit.ScoreFieldFields{
		Name: f.Name, ValueType: f.ValueType, AppliesTo: f.AppliesTo, Description: f.Description, Position: f.Position,
		Annotatable: f.Annotatable, Archived: f.ArchivedAt != nil,
	}
}
