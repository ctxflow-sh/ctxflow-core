package api

import (
	"errors"
	"net/http"
	"runtime/debug"
	"slices"
	"strings"

	"github.com/go-chi/chi/v5"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/apierr"
)

func asDomain(err error) (*apierr.Error, bool) {
	var de *apierr.Error
	return de, errors.As(err, &de)
}

// noStore marks every response under /api as private: it is per tenant and authenticated, so no
// cache may keep it. The same as the Node server does.
func noStore(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api" || len(r.URL.Path) > 5 && r.URL.Path[:5] == "/api/" {
			w.Header().Set("Cache-Control", "private, no-store")
		}
		next.ServeHTTP(w, r)
	})
}

// recoverer turns a panic of a handler into a logged 500 envelope.
func (a *API) recoverer(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			v := recover()
			if v == nil {
				return
			}
			if err, ok := v.(error); ok && errors.Is(err, http.ErrAbortHandler) {
				panic(v)
			}
			a.log.Error("request panicked", "method", r.Method, "path", r.URL.Path, "panic", v, "stack", string(debug.Stack()))
			writeEnvelope(w, newEnvelope(apierr.Internal, false, "", nil))
		}()
		next.ServeHTTP(w, r)
	})
}

func (a *API) notFound(w http.ResponseWriter, _ *http.Request) {
	writeEnvelope(w, newEnvelope(apierr.NotFound, false, "Route not found", nil))
}

// methodNotAllowed answers a known path called with the wrong method, with the Allow header.
func (a *API) methodNotAllowed(w http.ResponseWriter, r *http.Request) {
	var allowed []string
	for _, m := range methods {
		if a.router.Match(chi.NewRouteContext(), m, r.URL.Path) {
			allowed = append(allowed, m)
		}
	}
	if slices.Contains(allowed, http.MethodGet) {
		allowed = slices.Insert(allowed, 1, http.MethodHead)
	}
	if len(allowed) > 0 {
		w.Header().Set("Allow", strings.Join(allowed, ", "))
	}
	writeEnvelope(w, newEnvelope(apierr.MethodNotAllowed, false, "", nil))
}

// WriteError answers a raw route with the error envelope of err, as the contract routes do but never defined (a raw
// route declares nothing): a domain error keeps its code, status, message and data; anything else is logged and
// answered as a bare 500.
func (a *API) WriteError(w http.ResponseWriter, err error) {
	if de, ok := asDomain(err); ok {
		writeEnvelope(w, fromDomain(de, nil))
		return
	}
	a.log.Error("raw route failed", "error", err.Error())
	writeEnvelope(w, newEnvelope(apierr.Internal, false, "", nil))
}
