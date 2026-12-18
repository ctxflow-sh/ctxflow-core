package api

import (
	"fmt"
	"net/http"

	"github.com/danielgtaylor/huma/v2"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/apierr"
)

// opContext is what the layer knows about one operation while it answers a request: the
// declaration and the document entry. The per-operation middleware puts it in the request context.
type opContext struct {
	api         *API
	op          Operation
	doc         *huma.Operation
	queryParams []queryParam
}

type opContextKey struct{}

// checkInput normalizes the query string and checks its parameters, before huma parses
// the request. It returns the VALIDATION envelope, or nil when the request is fine.
func (oc *opContext) checkInput(r *http.Request) *envelope {
	errs := oc.checkQuery(r)
	if len(errs) == 0 {
		return nil
	}
	return oc.validation(errs)
}

// detail builds a validation error at a huma location.
func detail(location, message string, value any) *huma.ErrorDetail {
	return &huma.ErrorDetail{Location: location, Message: message, Value: value}
}

// validation is the VALIDATION envelope of huma errors, in the order huma reports them.
func (oc *opContext) validation(errs []error) *envelope {
	return newEnvelope(apierr.Validation, declaredError, "", apierr.ValidationData{Issues: issuesOf(errs)})
}

// deref resolves a schema reference.
func (a *API) deref(s *huma.Schema) *huma.Schema {
	for s != nil && s.Ref != "" {
		s = a.reg.SchemaFromRef(s.Ref)
	}
	return s
}

// checkProjectInBody panics when a project-scoped operation has a projectId in its body: the
// guard rule for keys limited to one project reads only the path and the query.
func (oc *opContext) checkProjectInBody() {
	if oc.op.Scope != ScopeProject || oc.doc.RequestBody == nil {
		return
	}
	media := oc.doc.RequestBody.Content["application/json"]
	if media == nil {
		return
	}
	if s := oc.api.deref(media.Schema); s != nil {
		if _, has := s.Properties["projectId"]; has {
			panic(fmt.Sprintf("api: operation %q: a project-scoped operation takes projectId in the path or the query, not in the body", oc.op.ID))
		}
	}
}
