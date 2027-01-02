package audit

import (
	"context"
	"fmt"

	"github.com/google/uuid"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/license"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/db"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/ptrx"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/tenant"
)

// Entitler gives the entitlements of an organization.
type Entitler interface {
	Entitlements(ctx context.Context, tenantID string) (license.Entitlements, error)
}

// Source gives the recorder of one use case; *Service implements it.
type Source interface {
	For(ctx context.Context, tenantID string, actor Actor) (Recorder, error)
}

// Service holds the use cases of the audit module.
type Service struct{ ent Entitler }

// NewService returns a Service that records what the entitlements of ent license.
func NewService(ent Entitler) *Service { return &Service{ent: ent} }

// ActorOf is the actor of a caller.
func ActorOf(c tenant.Context) Actor {
	if c.UserID != "" {
		return UserActor(c.UserID)
	}
	return ServiceKeyActor(c.ServiceKeyID)
}

// Recorder records the changes of one actor in one organization. The zero Recorder records nothing.
type Recorder struct {
	on    bool
	actor Actor
}

type off struct{}

func (off) For(context.Context, string, Actor) (Recorder, error) { return Recorder{}, nil }

// Off is the Source of a process that changes nothing the trail records: it records nothing.
func Off() Source { return off{} }

// For reads whether the organization records its trail. Call it before the transaction of the change: it may read on
// another connection. It fails closed: when the entitlements cannot be read, the change must not happen.
func (s *Service) For(ctx context.Context, tenantID string, actor Actor) (Recorder, error) {
	ent, err := s.ent.Entitlements(ctx, tenantID)
	if err != nil {
		return Recorder{}, fmt.Errorf("read the audit entitlement: %w", err)
	}
	on := ent.HasFeature(string(license.FeatureAuditRecord)) || ent.HasFeature(string(license.FeatureAuditLog))
	return Recorder{on: on, actor: actor}, nil
}

// Record writes one row in the transaction of the change, so both commit or neither does. The organization is the one of
// the transaction.
func (r Recorder) Record(ctx context.Context, tx db.TenantTx, e Event) error {
	if !r.on {
		return nil
	}
	changes, err := encodeChanges(e)
	if err != nil {
		return err
	}
	label, err := actorLabel(ctx, tx, r.actor)
	if err != nil {
		return err
	}
	return addEvent(ctx, tx, InsertEventParams{
		ID: uuid.NewString(), TenantID: tx.TenantID(),
		ProjectID: ptrx.NilIfZero(e.ProjectID), EnvironmentID: ptrx.NilIfZero(e.EnvironmentID),
		ActorKind: string(r.actor.kind), ActorID: ptrx.NilIfZero(r.actor.id), ActorLabel: label,
		Action: string(e.Action), TargetType: e.Action.targetType(), TargetID: e.TargetID,
		TargetLabel: ptrx.NilIfZero(e.TargetLabel), Changes: changes,
	})
}
