package trace

import (
	"context"
	"errors"
	"net/http"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/api/guard"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/apierr"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/tenant"
)

// turnReader is what the resolver needs from the trace service.
type turnReader interface {
	TurnRefs(ctx context.Context, t tenant.Context, projectID, environmentID, traceID string) ([]string, error)
}

// TurnResolver names the first turn of a trace for a page request (the redirect of a bare trace id URL).
type TurnResolver struct {
	auth guard.Authenticator
	svc  turnReader
}

// NewTurnResolver builds the resolver on the credential checks of the server.
func NewTurnResolver(auth guard.Authenticator, svc turnReader) *TurnResolver {
	return &TurnResolver{auth: auth, svc: svc}
}

// FirstTurn returns the ref of the earliest turn of the trace in the environment, read with the caller's session.
// session is false when the request has no usable session (none, not allowed to read environments, or no active
// organization): the page then loads and the app sends the visitor to sign in. found is false for a trace with no
// turn in that environment.
func (t *TurnResolver) FirstTurn(r *http.Request, projectID, environmentID, traceID string) (ref string, found, session bool, err error) {
	caller, err := t.auth.Caller(r, guard.Permissions{"environment": {"read"}})
	if err != nil {
		var de *apierr.Error
		if errors.As(err, &de) && (de.Code == apierr.Unauthorized || de.Code == apierr.Forbidden || de.Code == apierr.NoActiveOrganization) {
			return "", false, false, nil
		}
		return "", false, false, err
	}
	refs, err := t.svc.TurnRefs(r.Context(), tenant.From(caller.Tenant), projectID, environmentID, traceID)
	if err != nil {
		var de *apierr.Error
		if errors.As(err, &de) && de.Code == apierr.NotFound {
			return "", false, true, nil
		}
		return "", false, true, err
	}
	if len(refs) == 0 {
		return "", false, true, nil
	}
	return refs[0], true, true, nil
}
