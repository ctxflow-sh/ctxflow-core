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

// FirstTurn returns the ref of the earliest turn of the trace in the environment, read with the caller's session
// (never a bearer key: the Authorization header is not looked at).
// session is false when the request has no usable session (none, not allowed to read environments, or no active
// organization): the page then loads and the app sends the visitor to sign in. notFound is the message of the 404 when
// there is no turn to go to (an unknown environment, or a trace with no turn there).
func (t *TurnResolver) FirstTurn(r *http.Request, projectID, environmentID, traceID string) (ref, notFound string, session bool, err error) {
	cookieOnly := r.Clone(r.Context())
	cookieOnly.Header.Del("Authorization")
	caller, err := t.auth.Caller(cookieOnly, guard.Permissions{"environment": {"read"}})
	if err != nil {
		var de *apierr.Error
		if errors.As(err, &de) && (de.Code == apierr.Unauthorized || de.Code == apierr.Forbidden || de.Code == apierr.NoActiveOrganization) {
			return "", "", false, nil
		}
		return "", "", false, err
	}
	refs, err := t.svc.TurnRefs(r.Context(), tenant.From(caller.Tenant), projectID, environmentID, traceID)
	if err != nil {
		var de *apierr.Error
		if errors.As(err, &de) && de.Code == apierr.NotFound {
			return "", "Environment not found", true, nil
		}
		return "", "", true, err
	}
	if len(refs) == 0 {
		return "", "Turn not found", true, nil
	}
	return refs[0], "", true, nil
}
