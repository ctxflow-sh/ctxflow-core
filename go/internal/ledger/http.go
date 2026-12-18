package ledger

import (
	"context"
	"net/http"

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
	// Checked is the events checked: those after the floor up to the head.
	Checked int64 `json:"checked" minimum:"0"`
	// Floor is the seq of the floor a retention cut stored; absent for a chain never cut.
	Floor *int64 `json:"floor,omitempty" minimum:"0"`
	// Error is the first failure; absent when ok.
	Error *VerifyErrorBody `json:"error,omitempty"`
}

type verifyInput struct {
	EnvironmentID string `path:"environmentId" minLength:"1"`
}

type verifyOutput struct{ Body VerifyBody }

// Register declares the ledger reads on a.
func Register(a *api.API, s *Service) {
	api.Register(a, api.Operation{
		ID: "verifyEvidenceChain", Method: http.MethodGet, Path: "/environments/{environmentId}/chain/verify", Tags: []string{"Environments"},
		Summary: "Verify the evidence chain of an environment",
		Description: "From its retention floor to the head, in one snapshot: gapless `seq`, `prev_hash` links, hashes, derived columns, " +
			"resources and scopes, head. Read-only; reads the whole remaining chain, so owners and admins only.",
		Audience: api.AudiencePublic, Status: api.StatusDone, Scope: api.ScopeProject, MCP: &api.MCP{Expose: false},
		Errors: []apierr.Code{apierr.NotFound},
	}, guard.Permission(guard.Permissions{"environment": {"update"}}),
		func(ctx context.Context, t guard.Tenant, in *verifyInput) (*verifyOutput, error) {
			v, err := s.Verify(ctx, t.TenantID, t.ProjectID, in.EnvironmentID)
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
