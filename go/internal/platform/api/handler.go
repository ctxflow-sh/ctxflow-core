package api

import (
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strings"

	"github.com/go-chi/chi/v5"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/api/guard"
)

// specPath is where the public OpenAPI document is served.
const specPath = Prefix + "/openapi.json"

// Handler seals the API and returns the router. It refuses to build (the server must not start)
// when a route of the router is not in the registry, which means it was added without going
// through Register or Raw and so has no guard: a hidden operation, a HEAD or OPTIONS route, a
// route added straight on chi, a second huma API on the same router.
//
// It also mounts GET /api/v1/openapi.json, the public view of the document.
func (a *API) Handler() (http.Handler, error) {
	a.mustBeOpen()
	Raw(a, http.MethodGet, specPath, guard.None(), a.serveSpec)
	a.sealed = true
	a.finalize()
	a.buildTools()
	if err := a.buildSpecs(); err != nil {
		return nil, err
	}
	if err := a.checkRoutes(); err != nil {
		return nil, err
	}
	// A plain handler: nothing can add a route to it after the boot check.
	return http.HandlerFunc(a.router.ServeHTTP), nil
}

func (a *API) serveSpec(w http.ResponseWriter, _ *http.Request, _ guard.Anonymous) {
	spec, err := a.Spec(ViewPublic)
	if err != nil {
		a.log.Error("serve the OpenAPI document", "error", err.Error())
		http.Error(w, "internal server error", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write(spec) // the client is gone when this fails; nothing to do
}

// checkRoutes walks every route of the router and compares it with the registry.
func (a *API) checkRoutes() error {
	var unguarded []string
	walk := func(method, route string, _ http.Handler, _ ...func(http.Handler) http.Handler) error {
		route = strings.TrimSuffix(route, "/")
		if e, ok := a.entries[routeKey{method, route}]; !ok || e.guard == "" {
			unguarded = append(unguarded, method+" "+route)
		}
		return nil
	}
	if err := chi.Walk(a.router, walk); err != nil {
		return fmt.Errorf("walk the routes: %w", err)
	}
	if len(unguarded) > 0 {
		sort.Strings(unguarded)
		return errors.New("routes outside the contract layer (register them with api.Register or api.Raw): " + strings.Join(unguarded, ", "))
	}
	return nil
}
