package ledger

import (
	"context"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/apierr"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/db"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/runs"
)

// Verifications are the verifications of the chain that run in the background (see VerifyKind), by environment.
type Verifications struct {
	svc    *Service
	runner *runs.Runner
	kind   *runs.Registered[struct{}, verifyCursor, VerifyResult]
}

// NewVerifications registers the kind of the background verification on runner.
func NewVerifications(s *Service, runner *runs.Runner) (*Verifications, error) {
	kind, err := runs.Register(runner, s.VerifyKindDef())
	if err != nil {
		return nil, err
	}
	return &Verifications{svc: s, runner: runner, kind: kind}, nil
}

// scopeOf resolves the environment for the caller (NOT_FOUND when it is another organization's, another project's for a
// project key, or unknown) and returns the scope of its executions.
func (v *Verifications) scopeOf(ctx context.Context, tenantID, limitProjectID, environmentID string) (runs.Scope, error) {
	var scope runs.Scope
	err := db.WithEnvironment(ctx, v.svc.pool, tenantID, limitProjectID, environmentID, db.EnvironmentOptions{Snapshot: true},
		func(_ context.Context, _ db.TenantTx, env db.Environment) error {
			scope = runs.EnvironmentScope(env.TenantID, env.ProjectID, env.EnvironmentID)
			return nil
		})
	return scope, err
}

// Start starts a verification of the environment and returns it. When one is already queued or running it returns that
// one (started false) and takes no unit of the limit. Otherwise admit runs first (it takes the unit of the daily limit,
// and may refuse) and then the verification is queued.
func (v *Verifications) Start(ctx context.Context, tenantID, limitProjectID, environmentID, requestedBy string, admit func(ctx context.Context) error) (ex runs.Execution, started bool, err error) {
	scope, err := v.scopeOf(ctx, tenantID, limitProjectID, environmentID)
	if err != nil {
		return runs.Execution{}, false, err
	}
	latest, err := v.runner.List(ctx, scope, VerifyKind, 1)
	if err != nil {
		return runs.Execution{}, false, err
	}
	if len(latest) > 0 && (latest[0].Status == runs.Queued || latest[0].Status == runs.Running) {
		return latest[0], false, nil
	}
	if admit != nil {
		if err := admit(ctx); err != nil {
			return runs.Execution{}, false, err
		}
	}
	ex, err = v.kind.Start(ctx, scope, struct{}{}, requestedBy)
	return ex, err == nil, err
}

// Get is one verification of the environment.
func (v *Verifications) Get(ctx context.Context, tenantID, limitProjectID, environmentID, id string) (runs.Execution, error) {
	scope, err := v.scopeOf(ctx, tenantID, limitProjectID, environmentID)
	if err != nil {
		return runs.Execution{}, err
	}
	ex, err := v.runner.Get(ctx, scope, id)
	if err == nil && ex.Kind != VerifyKind {
		return runs.Execution{}, apierr.NewNotFound("Verification not found")
	}
	return ex, err
}

// List is the latest verifications of the environment, newest first.
func (v *Verifications) List(ctx context.Context, tenantID, limitProjectID, environmentID string, limit int) ([]runs.Execution, error) {
	scope, err := v.scopeOf(ctx, tenantID, limitProjectID, environmentID)
	if err != nil {
		return nil, err
	}
	return v.runner.List(ctx, scope, VerifyKind, limit)
}

// now is the clock of the service.
func (v *Verifications) now() time.Time { return v.svc.now() }
