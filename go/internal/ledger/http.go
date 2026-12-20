package ledger

import (
	"context"
	"net/http"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/limits"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/api"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/api/guard"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/apierr"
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
}

// Register declares the ledger reads on a. meter counts the verifications of an organization per UTC day.
func Register(a *api.API, s *Service, meter Meter) {
	registerReads(a, s)
	api.Register(a, api.Operation{
		ID: "verifyEvidenceChain", Method: http.MethodGet, Path: "/environments/{environmentId}/chain/verify", Tags: []string{"Environments"},
		Summary: "Verify the evidence chain of an environment",
		Description: "From its retention floor to the head, in one snapshot: gapless `seq`, `prev_hash` links, hashes, derived columns, " +
			"resources and scopes, head. Read-only; reads the whole remaining chain, so owners and admins only. " +
			"Each call counts against the daily verification limit of the organization (429 over it, nothing is read), and " +
			"it must finish within the request statement timeout (503 when the chain is too long to verify in one request).",
		Audience: api.AudiencePublic, Status: api.StatusDone, Scope: api.ScopeProject, MCP: &api.MCP{Expose: false},
		Errors: []apierr.Code{apierr.NotFound, apierr.RateLimited, apierr.Unavailable},
	}, guard.Can("environment", "update"),
		func(ctx context.Context, t guard.Tenant, in *verifyInput) (*verifyOutput, error) {
			// The unit is taken once the environment is resolved and before the chain is read.
			v, err := s.Verify(ctx, t.TenantID, t.ProjectID, in.EnvironmentID, func(ctx context.Context) error {
				taken, err := meter.ConsumeDaily(ctx, t.TenantID, limits.VerifyPerDay, s.now())
				if err != nil {
					return err
				}
				if !taken {
					return apierr.New(apierr.RateLimited, "Daily chain verification limit reached for this organization. Try again after 00:00 UTC.")
				}
				return nil
			})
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
