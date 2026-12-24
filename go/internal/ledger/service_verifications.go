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
	kind   *runs.Registered[verificationInput, verifyCursor, VerifyResult]
}

// FailedVerification is a verification that found the chain of an environment broken.
type FailedVerification struct {
	Environment db.Environment
	// UserID is the user who started it, empty when a key did.
	UserID string
	// Seq and Reason are the first thing it found wrong.
	Seq    int64
	Reason string
}

// FailureRecorder keeps what a failed verification found, in the transaction that ends it; the notifications module
// implements it.
type FailureRecorder interface {
	VerificationFailed(ctx context.Context, tx db.TenantTx, f FailedVerification) error
}

// NewVerifications registers the kind of the background verification on runner. failures is told of every
// verification that ends with a broken chain.
func NewVerifications(s *Service, runner *runs.Runner, failures FailureRecorder) (*Verifications, error) {
	kind, err := runs.Register(runner, s.VerifyKindDef(failures))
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

// Requester is who asks for a verification: ActorID is the id of the user or of the key, UserID that of the user and
// empty for a key.
type Requester struct {
	ActorID, UserID string
}

// Start starts a verification of the environment and returns it. When one is already queued or running it returns that
// one (started false) and takes no unit of the limit. Otherwise admit runs in the transaction that creates the run
// (it takes the unit of the daily limit, and may refuse): the unit is spent only if the run exists, so two starts at
// once make one run and one unit, and started tells which start made it.
func (v *Verifications) Start(ctx context.Context, tenantID, limitProjectID, environmentID string, by Requester, admit runs.AdmitFunc) (ex runs.Execution, started bool, err error) {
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
	return v.kind.StartAdmitted(ctx, scope, verificationInput{UserID: by.UserID}, by.ActorID, admit)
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
