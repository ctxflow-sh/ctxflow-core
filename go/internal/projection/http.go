package projection

import (
	"context"
	"net/http"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/api"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/api/guard"
)

// Rebuilder is what the rebuild status needs from the projection service.
type Rebuilder interface {
	Pending(ctx context.Context) (PendingStatus, error)
}

// RebuildStatus is the body of getRebuildStatus.
type RebuildStatus struct {
	Pending int  `json:"pending" minimum:"0"`
	Capped  bool `json:"capped"`
}

type rebuildOutput struct {
	Body RebuildStatus
}

// Register declares the rebuild status of the instance. kick starts the background rebuild; it is called, without
// waiting, when chains are pending (work that no loop is doing, for example after one ended while an older instance
// kept appending).
func Register(a *api.API, svc Rebuilder, kick func()) {
	api.Register(a, api.Operation{
		ID:      "getRebuildStatus",
		Method:  http.MethodGet,
		Path:    "/rebuild",
		Tags:    []string{"Instance"},
		Summary: "Chains still waiting to be rebuilt after an upgrade",
		Description: "Instance admins only. `pending` counts the chains whose projection is older than the running version, " +
			"up to a cap; `capped` is true when more wait. Zero when nothing is being rebuilt.",
		Audience: api.AudienceInternal,
		Status:   api.StatusDone,
	}, guard.InstanceAdmin(), func(ctx context.Context, _ guard.SessionUser, _ *struct{}) (*rebuildOutput, error) {
		status, err := svc.Pending(ctx)
		if err != nil {
			return nil, err
		}
		if status.Pending > 0 && kick != nil {
			kick()
		}
		return &rebuildOutput{Body: RebuildStatus(status)}, nil
	})
}
