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
// cache may keep it.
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
			writeEnvelope(w, newEnvelope(apierr.Internal, undeclaredError, "", nil))
		}()
		next.ServeHTTP(w, r)
	})
}

// notFound answers a route that matches nothing. A path of a route that asked for Answer405 is the exception: the
// router of the API prefix does not see such a route, so its wrong methods end here.
func (a *API) notFound(w http.ResponseWriter, r *http.Request) {
	if allowed := a.allowedMethods(r.URL.Path); len(allowed) > 0 {
		writeNotAllowed(w, allowed)
		return
	}
	if a.cfg.Fallback != nil && !serverPath(r.URL.Path) {
		a.cfg.Fallback.ServeHTTP(w, r)
		return
	}
	writeEnvelope(w, newEnvelope(apierr.NotFound, undeclaredError, "Route not found", nil))
}

// serverPath reports whether path belongs to the server (/api or /v1): its errors never become the web app.
func serverPath(path string) bool {
	for _, prefix := range []string{"/api", "/v1"} {
		if path == prefix || strings.HasPrefix(path, prefix+"/") {
			return true
		}
	}
	return false
}

// allowedMethods lists the methods of the Answer405 routes that match path (the Allow header of the 405).
func (a *API) allowedMethods(path string) []string {
	var allowed []string
	for _, m := range methods {
		for key := range a.entries {
			if key.method == m && a.methodNotAllowedPaths[key.path] && patternMatches(key.path, path) {
				allowed = append(allowed, m)
				break
			}
		}
	}
	return allowed
}

// patternMatches reports whether path fits a route pattern whose {name} segments match any one segment.
func patternMatches(pattern, path string) bool {
	ps, xs := strings.Split(pattern, "/"), strings.Split(path, "/")
	if len(ps) != len(xs) {
		return false
	}
	for i := range ps {
		if strings.HasPrefix(ps[i], "{") && strings.HasSuffix(ps[i], "}") {
			continue
		}
		if ps[i] != xs[i] {
			return false
		}
	}
	return true
}

// methodNotAllowed answers a known path called with the wrong method, with the Allow header. Under the API prefix a method and a
// path together select a procedure, so a wrong method matches none: it is a 404, unless the route asked for Answer405.
func (a *API) methodNotAllowed(w http.ResponseWriter, r *http.Request) {
	if allowed := a.allowedMethods(r.URL.Path); len(allowed) > 0 {
		writeNotAllowed(w, allowed)
		return
	}
	if strings.HasPrefix(r.URL.Path, Prefix+"/") {
		writeEnvelope(w, newEnvelope(apierr.NotFound, undeclaredError, "Route not found", nil))
		return
	}
	var allowed []string
	for _, m := range methods {
		if a.router.Match(chi.NewRouteContext(), m, r.URL.Path) {
			allowed = append(allowed, m)
		}
	}
	writeNotAllowed(w, allowed)
}

func writeNotAllowed(w http.ResponseWriter, allowed []string) {
	if slices.Contains(allowed, http.MethodGet) {
		allowed = slices.Insert(allowed, 1, http.MethodHead)
	}
	if len(allowed) > 0 {
		w.Header().Set("Allow", strings.Join(allowed, ", "))
	}
	writeEnvelope(w, newEnvelope(apierr.MethodNotAllowed, undeclaredError, "", nil))
}

// WriteError answers a raw route with the error envelope of err, as the contract routes do but never defined (a raw
// route declares nothing): a domain error keeps its code, status, message and data; anything else is logged and
// answered as a bare 500.
func (a *API) WriteError(w http.ResponseWriter, err error) {
	if de, ok := asDomain(err); ok {
		writeEnvelope(w, fromDomain(de, nil))
		return
	}
	if env := databaseLimit(err); env != nil {
		a.log.Warn("raw route hit a database limit", "error", err.Error())
		writeEnvelope(w, env)
		return
	}
	a.log.Error("raw route failed", "error", err.Error())
	writeEnvelope(w, newEnvelope(apierr.Internal, undeclaredError, "", nil))
}
