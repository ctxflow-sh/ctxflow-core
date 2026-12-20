package ledger

import (
	"context"
	"net/http"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/limits"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/api"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/api/guard"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/apierr"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/db"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/runs"
)

// VerifyErrorBody is the first failure of a verification.
type VerifyErrorBody struct {
	Seq    int64  `json:"seq"`
	Reason string `json:"reason"`
}

// VerifyBody is the result of verifying the evidence chain of an environment.
type VerifyBody struct {
	OK bool `json:"ok"`
	// Checked is the events checked: those after the retention floor up to the head.
	Checked int64 `json:"checked" minimum:"0"`
	// Floor is the seq of the retention floor; absent for a chain never cut.
	Floor *int64 `json:"floor,omitempty" minimum:"0"`
	// Error is the first failure; absent when ok.
	Error *VerifyErrorBody `json:"error,omitempty"`
}

type verifyInput struct {
	EnvironmentID string `path:"environmentId" minLength:"1"`
}

type verifyOutput struct{ Body VerifyBody }

// Meter takes one unit of a per-day limit of an organization; the limits module implements it.
type Meter interface {
	ConsumeDaily(ctx context.Context, tenantID string, name limits.Name, at time.Time) (bool, error)
	ConsumeDailyIn(ctx context.Context, tx db.TenantTx, tenantID string, name limits.Name, at time.Time) (bool, error)
	// DailyUsage reads what an organization used of a per-day limit, taking nothing.
	DailyUsage(ctx context.Context, tenantID string, name limits.Name, at time.Time) (limits.DailyUsage, error)
}

// Register declares the ledger reads and the verifications on a. meter counts the verifications of an organization per
// UTC day.
func Register(a *api.API, s *Service, meter Meter, verifications *Verifications) {
	registerReads(a, s)
	registerVerifications(a, verifications, meter)
	api.Register(a, api.Operation{
		ID: "verifyEvidenceChain", Method: http.MethodGet, Path: "/environments/{environmentId}/chain/verify", Tags: []string{"Environments"},
		Summary: "Verify the evidence chain of an environment",
		Description: "Deprecated: a chain of any size is verified in the background with `startLedgerVerification`, which reports its " +
			"progress and has no time limit. From its retention floor to the head, in one snapshot: gapless `seq`, `prev_hash` links, hashes, derived columns, " +
			"resources and scopes, head. Read-only; reads the whole remaining chain, so owners and admins only. " +
			"Each call counts against the daily verification limit of the organization (429 over it, nothing is read), and " +
			"it must finish within the request statement timeout (503 when the chain is too long to verify in one request).",
		Audience: api.AudiencePublic, Status: api.StatusDone, Scope: api.ScopeProject, MCP: &api.MCP{Expose: false}, Deprecated: true,
		Errors: []apierr.Code{apierr.NotFound, apierr.RateLimited, apierr.Unavailable},
	}, guard.Can("environment", "update"),
		func(ctx context.Context, t guard.Tenant, in *verifyInput) (*verifyOutput, error) {
			// The unit is taken once the environment is resolved and before the chain is read.
			v, err := s.Verify(ctx, t.TenantID, t.ProjectID, in.EnvironmentID, takeVerifyUnit(meter, t.TenantID, s.now))
			if err != nil {
				return nil, err
			}
			body := VerifyBody{OK: v.OK, Checked: v.Checked, Floor: v.Floor}
			if v.Failure != nil {
				body.Error = &VerifyErrorBody{Seq: v.Failure.Seq, Reason: v.Failure.Reason}
			}
			return &verifyOutput{Body: body}, nil
		})
}

// takeVerifyUnit is the admission of a verification: it takes one unit of the daily limit of the organization, or
// refuses with 429 when the units of the day are used up.
func takeVerifyUnit(meter Meter, tenantID string, now func() time.Time) func(ctx context.Context) error {
	return func(ctx context.Context) error {
		taken, err := meter.ConsumeDaily(ctx, tenantID, limits.VerifyPerDay, now())
		if err != nil {
			return err
		}
		if !taken {
			return errVerifyLimit()
		}
		return nil
	}
}

// takeVerifyUnitIn is takeVerifyUnit in the transaction that creates the run: the unit is kept only if the run is.
func takeVerifyUnitIn(meter Meter, tenantID string, now func() time.Time) runs.AdmitFunc {
	return func(ctx context.Context, tx db.TenantTx) error {
		taken, err := meter.ConsumeDailyIn(ctx, tx, tenantID, limits.VerifyPerDay, now())
		if err != nil {
			return err
		}
		if !taken {
			return errVerifyLimit()
		}
		return nil
	}
}

func errVerifyLimit() error {
	return apierr.New(apierr.RateLimited, "Daily chain verification limit reached for this organization. Try again after 00:00 UTC.")
}
