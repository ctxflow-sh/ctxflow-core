// Package api is the HTTP contract layer of the core: the one place that knows how an operation
// is declared, guarded, validated, documented and answered.
//
// An operation is declared with Register: its Operation metadata, a Guard (a required argument,
// so leaving it out does not compile) and a handler that receives the typed principal of the
// guard. Register records every operation in a private registry; Handler walks every route of the
// router and refuses to build when one is not in the registry, so a route added with the raw huma
// or chi calls (which only this package may use) cannot reach the server without a guard.
//
// Every failure answers with the envelope of apierr: validation errors, guards, unknown routes,
// panics. The OpenAPI document and the runtime metadata (Operations) come from the same
// declarations, so the MCP tools and the document cannot drift from the router.
package api

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"sync"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/adapters/humachi"
	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/api/guard"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/apierr"
)

// Prefix is where the operations of the contract are mounted.
const Prefix = "/api/v1"

// Config is what an API is built with.
type Config struct {
	// Auth verifies the credentials the guards ask for.
	Auth guard.Authenticator
	// Logger receives the failures that are not declared (5xx, panics). Defaults to slog.Default().
	Logger *slog.Logger
	// Version is the version written to the OpenAPI document.
	Version string
	// Challenge is the WWW-Authenticate value of the 401 of a request under Prefix that a guard refuses; a plain
	// `Bearer` when unset. A raw route with its own Challenge keeps that one.
	Challenge func(r *http.Request) string
	// Fallback, when set, answers a request that matches no route and is not under /api or /v1 (the web app).
	// Those prefixes keep the error envelope.
	Fallback http.Handler
}

// API is the router of the core and the registry of its operations.
type API struct {
	cfg    Config
	router *chi.Mux
	huma   huma.API
	reg    huma.Registry
	log    *slog.Logger

	entries map[routeKey]*entry
	// rawKeys are the raw route paths that accept API keys (see AcceptKeys).
	rawKeys map[string]bool
	// methodNotAllowedPaths are the route patterns whose wrong-method answer stays 405 (see Answer405).
	methodNotAllowedPaths map[string]bool
	ids                   map[string]bool
	// challenges are the WWW-Authenticate values of the raw routes that ask for one (see Challenge).
	challenges map[string]func(*http.Request) string
	// tools are the operations MCP exposes, by operation id; built by Handler.
	tools  map[string]*toolPlan
	sealed bool
	docs   docs
}

type routeKey struct{ method, path string }

// entry is what the registry knows about a route: its guard and, for a contract operation, its metadata.
type entry struct {
	guard guard.Kind
	info  *Info      // nil for a raw route
	oc    *opContext // nil for a raw route
}

var installOnce sync.Once

// installGlobals sets the few package-level values of huma that the layer depends on. They are
// process-wide, so they are set once, here, and nowhere else:
//   - huma.NewError and huma.NewErrorWithContext make every error huma raises on its own an envelope;
//   - huma.DefaultArrayNullable is false, so a slice is an array in the document, not "or null"
//     (a handler returns a non-nil slice).
func installGlobals() {
	installOnce.Do(func() {
		huma.NewError = newError
		huma.NewErrorWithContext = newErrorWithContext
		huma.DefaultArrayNullable = false
	})
}

// New builds an API. It panics when cfg has no Auth: a server must say how it checks credentials.
func New(cfg Config) *API {
	if cfg.Auth == nil {
		panic("api: Config.Auth is required")
	}
	if cfg.Logger == nil {
		cfg.Logger = slog.Default()
	}
	if cfg.Challenge == nil {
		cfg.Challenge = func(*http.Request) string { return "Bearer" }
	}
	installGlobals()

	a := &API{
		cfg:                   cfg,
		router:                chi.NewRouter(),
		log:                   cfg.Logger,
		entries:               map[routeKey]*entry{},
		rawKeys:               map[string]bool{},
		methodNotAllowedPaths: map[string]bool{},
		ids:                   map[string]bool{},

		challenges: map[string]func(*http.Request) string{},
	}
	// GetHead answers HEAD with the handler of the GET route (net/http drops the body), so an
	// uptime monitor that uses HEAD works; it adds no route.
	a.router.Use(a.recoverer, noStore, middleware.GetHead)
	a.router.NotFound(a.notFound)
	a.router.MethodNotAllowed(a.methodNotAllowed)

	hcfg := huma.DefaultConfig("ctxflow API", cfg.Version)
	hcfg.OpenAPIPath, hcfg.DocsPath, hcfg.SchemasPath = "", "", ""
	hcfg.CreateHooks = nil
	hcfg.Formats = map[string]huma.Format{"application/json": jsonFormat, "json": jsonFormat}
	hcfg.Servers = []*huma.Server{{URL: Prefix}}
	a.reg = huma.NewMapRegistry("#/components/schemas/", schemaName)
	hcfg.Components.Schemas = a.reg
	a.router.Route(Prefix, func(r chi.Router) { a.huma = humachi.New(r, hcfg) })
	return a
}

type principalKey struct{}

// queryKey holds the normalized query of the request: what markPresent reads.
type queryKey struct{}

// Register declares an operation. The guard is checked before the input is parsed (a caller with
// no session gets 401, never a 400 for a request it may not make) and its principal is handed to
// the handler. The handler returns a domain error (*apierr.Error); only a code the operation
// declared, or its guard raises, reaches the client as defined: any other becomes a logged 500.
//
// Register panics on an incomplete Operation, a repeated id or route, a zero Guard, a call after
// Handler, or a project-scoped operation whose body has a projectId (the guard rule for
// project-limited keys reads the path and the query, never the body): these are mistakes of the
// program, found at boot.
func Register[P, I, O any](a *API, op Operation, g guard.Guard[P], h func(ctx context.Context, principal P, in *I) (*O, error)) {
	key, declared, oc := startOperation(a, op, g)
	hop := humaOperation(op, g, op.MaxBodyBytes,
		func(ctx huma.Context, next func(huma.Context)) {
			req, w := humachi.Unwrap(ctx)
			p, err := g.Check(a.cfg.Auth, guard.Call{
				Request:      req,
				Public:       op.Audience == AudiencePublic,
				ProjectScope: op.Scope == ScopeProject,
				ProjectID:    projectIDOf(req),
			})
			if err != nil {
				a.challenge(w, req, err, a.cfg.Challenge)
				writeEnvelope(w, a.failure(op.ID, err, declared))
				return
			}
			if env := oc.checkInput(req); env != nil {
				writeEnvelope(w, env)
				return
			}
			ctx = huma.WithValue(ctx, principalKey{}, p)
			ctx = huma.WithValue(ctx, queryKey{}, req.URL.Query())
			next(huma.WithValue(ctx, opContextKey{}, oc))
		})
	huma.Register(a.huma, hop, func(ctx context.Context, in *I) (*O, error) {
		p, ok := ctx.Value(principalKey{}).(P)
		if !ok {
			return nil, a.failure(op.ID, fmt.Errorf("guard %s did not run", g.Kind()), declared)
		}
		markPresent(in, ctx.Value(queryKey{}))
		out, err := h(ctx, p, in)
		if err != nil {
			return nil, a.failure(op.ID, err, declared)
		}
		if err := a.checkOutput(oc, out); err != nil {
			return nil, a.failure(op.ID, err, declared)
		}
		return out, nil
	})

	oc.doc = a.operationOf(op)
	oc.queryParams = queryParamsOf(oc.doc)
	oc.checkProjectInBody()
	finishOperation(a, op, g, oc, declared, key)
}

// startOperation checks that op and its guard are complete and claims its route; it returns the route key, the error
// codes the operation declares and its context.
func startOperation[P any](a *API, op Operation, g guard.Guard[P]) (routeKey, map[apierr.Code]bool, *opContext) {
	a.mustBeOpen()
	op.validate()
	if !g.Valid() {
		panic(fmt.Sprintf("api: operation %q registered with a zero Guard", op.ID))
	}
	key := routeKey{op.Method, Prefix + op.Path}
	a.claim(key, op.ID)
	return key, declaredCodes(op, g), &opContext{api: a, op: op}
}

// humaOperation is the huma operation of op: its document fields and the middleware that serves it.
func humaOperation[P any](op Operation, g guard.Guard[P], maxBody int64, mw func(huma.Context, func(huma.Context))) huma.Operation {
	return huma.Operation{
		OperationID:   op.ID,
		Method:        op.Method,
		Path:          op.Path,
		Tags:          op.Tags,
		Summary:       op.Summary,
		Description:   op.Description,
		DefaultStatus: op.SuccessStatus,
		Deprecated:    op.Deprecated,
		MaxBodyBytes:  maxBody,
		Extensions:    extensions(op, g),
		Middlewares:   huma.Middlewares{mw},
	}
}

// finishOperation completes a registered operation: its path parameters, its error responses and its entry.
func finishOperation[P any](a *API, op Operation, g guard.Guard[P], oc *opContext, declared map[apierr.Code]bool, key routeKey) {
	oc.mustBindPathParams()
	oc.describeParams()
	oc.mustDescribe()
	oc.mustHaveTextFields()
	if hasInput(oc.doc) {
		declared[apierr.Validation] = true
	}
	a.documentErrors(oc.doc, declared)
	info := infoOf(op, g, declared)
	a.entries[key] = &entry{guard: g.Kind(), info: &info, oc: oc}
}

// RegisterWire declares an operation whose handler writes its own answer (a cookie, a redirect, a wire shape that the
// contract only describes). I and O are the request and the response as the document shows them; the handler reads the
// request itself and never gets a parsed I, and nothing checks what it writes against O. Use it for a browser flow;
// anything else is a Register. The operation must be internal.
func RegisterWire[P, I, O any](a *API, op Operation, g guard.Guard[P], h func(w http.ResponseWriter, r *http.Request, principal P)) {
	if op.Audience != AudienceInternal {
		panic(fmt.Sprintf("api: wire operation %q must be internal", op.ID))
	}
	key, declared, oc := startOperation(a, op, g)
	hop := humaOperation(op, g, -1, // the handler reads the body itself, with its own cap
		func(ctx huma.Context, _ func(huma.Context)) {
			req, w := humachi.Unwrap(ctx)
			p, err := g.Check(a.cfg.Auth, guard.Call{Request: req, ProjectID: projectIDOf(req)})
			if err != nil {
				a.challenge(w, req, err, a.cfg.Challenge)
				writeEnvelope(w, a.failure(op.ID, err, declared))
				return
			}
			h(w, req, p)
		})
	huma.Register(a.huma, hop, func(context.Context, *I) (*O, error) {
		return nil, errors.New("api: a wire operation is served by its middleware")
	})

	oc.doc = a.operationOf(op)
	finishOperation(a, op, g, oc, declared, key)
	a.documentUndefined(oc.doc, op.Statuses)
}

// RawOption changes how a Raw route behaves.
type RawOption func(a *API, path string)

// Answer405 makes a wrong method on this path answer 405 with an Allow header. Under the API prefix the default is 404,
// because a method and a path together select a procedure; a protocol endpoint that has its own
// rules for the methods (MCP) asks for the 405.
func Answer405() RawOption {
	return func(a *API, path string) { a.methodNotAllowedPaths[path] = true }
}

// Challenge sets the WWW-Authenticate header of the 401 that the guard of a raw route answers, from the request. A
// protocol endpoint with an authorization scheme of its own (MCP names the OAuth document) asks for it.
func Challenge(header func(r *http.Request) string) RawOption {
	return func(a *API, path string) { a.challenges[path] = header }
}

// AcceptKeys makes a raw route reachable with an API key, as a public operation of project scope is: a key limited to
// another project gets a 404, a key limited to one project reaches the routes of a project, and the role of the key
// is checked as for a session. Without it a key is refused, as for an internal operation. For a stream (an export) that
// the public API serves outside the contract.
func AcceptKeys() RawOption {
	return func(a *API, path string) { a.rawKeys[path] = true }
}

// Raw mounts a plain handler outside the contract (a file, a stream, a protocol of its own). It
// still needs a guard, and it is not in the OpenAPI document. path is absolute, not under Prefix.
// A raw route is never public for the guards (a key is refused, as for an internal operation) unless it has AcceptKeys.
func Raw[P any](a *API, method, path string, g guard.Guard[P], h func(w http.ResponseWriter, r *http.Request, principal P), opts ...RawOption) {
	a.mustBeOpen()
	for _, o := range opts {
		o(a, path)
	}
	if !g.Valid() {
		panic(fmt.Sprintf("api: raw route %s %s registered with a zero Guard", method, path))
	}
	a.claim(routeKey{method, path}, "")
	a.entries[routeKey{method, path}] = &entry{guard: g.Kind()}
	a.router.Method(method, path, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		keys := a.rawKeys[path]
		p, err := g.Check(a.cfg.Auth, guard.Call{Request: r, Public: keys, ProjectScope: keys, ProjectID: projectIDOf(r)})
		if err != nil {
			header := a.challenges[path]
			if header == nil && strings.HasPrefix(path, Prefix+"/") {
				header = a.cfg.Challenge
			}
			a.challenge(w, r, err, header)
			// A raw route declares nothing: the error of its guard keeps its code and status, never defined.
			a.WriteError(w, err)
			return
		}
		h(w, r, p)
	}))
}

// challenge sets the WWW-Authenticate header of a guard refusal that is a 401; header is nil for a route that has none.
func (a *API) challenge(w http.ResponseWriter, r *http.Request, err error, header func(*http.Request) string) {
	if de, ok := asDomain(err); ok && de.Code == apierr.Unauthorized && header != nil {
		w.Header().Set("WWW-Authenticate", header(r))
	}
}

func (a *API) mustBeOpen() {
	if a.sealed {
		panic("api: Register after Handler")
	}
}

func (a *API) claim(key routeKey, id string) {
	if _, dup := a.entries[key]; dup {
		panic(fmt.Sprintf("api: route %s %s registered twice", key.method, key.path))
	}
	if id != "" {
		if a.ids[id] {
			panic(fmt.Sprintf("api: operation id %q registered twice", id))
		}
		a.ids[id] = true
	}
}

// PathParam is the value of a path parameter of the route that matched r, for a raw route.
func PathParam(r *http.Request, name string) string { return chi.URLParam(r, name) }

// projectIDOf reads the projectId of a request from the path or the query.
func projectIDOf(r *http.Request) string {
	if id := chi.URLParam(r, "projectId"); id != "" {
		return id
	}
	return r.URL.Query().Get("projectId")
}

// declaredCodes are the codes an operation answers as defined: its own and its guard's.
func declaredCodes[P any](op Operation, g guard.Guard[P]) map[apierr.Code]bool {
	out := map[apierr.Code]bool{}
	for _, c := range op.Errors {
		out[c] = true
	}
	for _, c := range g.Errors() {
		out[c] = true
	}
	// The permission guard answers 404 for a project the key is not limited to.
	if g.Kind() == guard.KindPermission && op.Scope == ScopeProject {
		out[apierr.NotFound] = true
	}
	return out
}

// failure maps what a guard or handler returned to the envelope. An error that is not a declared
// domain error is logged and answered as a bare 500.
func (a *API) failure(where string, err error, declared map[apierr.Code]bool) *envelope {
	if env, ok := errors.AsType[*envelope](err); ok {
		return env
	}
	if de, ok := asDomain(err); ok {
		if declared[de.Code] {
			return fromDomain(de, declared)
		}
		if de.Code == apierr.Unavailable {
			// A limit of the database layer (statement or acquire timeout): a 503 for any operation, declared or not.
			a.log.Warn("request hit a database limit", "operation", where, "error", err.Error())
			return fromDomain(de, nil)
		}
		a.log.Error("request failed: undeclared error", "operation", where, "code", string(de.Code), "error", err.Error())
		return newEnvelope(apierr.Internal, undeclaredError, "", nil)
	}
	if errors.Is(err, context.Canceled) {
		// The request context ends only when the client goes away (shutdown keeps it alive): not a server fault.
		a.log.Info("request cancelled by the client", "operation", where)
		return newEnvelope(apierr.Internal, undeclaredError, "", nil)
	}
	a.log.Error("request failed", "operation", where, "error", err.Error())
	return newEnvelope(apierr.Internal, undeclaredError, "", nil)
}
