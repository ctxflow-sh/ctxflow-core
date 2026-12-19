package auth

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/api"
)

// extras are the response headers a credential check asks for. The Authenticator sees only the
// request, so Middleware puts an extras in its context and applies it when the response starts.
type extras struct {
	set []header
	add []header
}

type header struct{ name, value string }

type extrasKey struct{}

// clientKey carries the ClientInfo of the request in its context.
type clientKey struct{}

// clientOf returns who the request came from, for a handler that does not see the request itself.
func clientOf(ctx context.Context) ClientInfo {
	c, _ := ctx.Value(clientKey{}).(ClientInfo)
	return c
}

// setHeader sets a response header of the request in ctx; addHeader appends one value. Both do
// nothing when the request did not go through Middleware.
func setHeader(ctx context.Context, name, value string) {
	if e, ok := ctx.Value(extrasKey{}).(*extras); ok {
		e.set = append(e.set, header{name, value})
	}
}

func addHeader(ctx context.Context, name, value string) {
	if e, ok := ctx.Value(extrasKey{}).(*extras); ok {
		e.add = append(e.add, header{name, value})
	}
}

// extrasWriter applies the extras when the response starts.
type extrasWriter struct {
	http.ResponseWriter
	extras  *extras
	started bool
}

func (w *extrasWriter) start() {
	if w.started {
		return
	}
	w.started = true
	h := w.Header()
	for _, e := range w.extras.set {
		h.Set(e.name, e.value)
	}
	for _, e := range w.extras.add {
		h.Add(e.name, e.value)
	}
}

// WriteHeader implements http.ResponseWriter.
func (w *extrasWriter) WriteHeader(status int) {
	w.start()
	w.ResponseWriter.WriteHeader(status)
}

// Write implements http.ResponseWriter.
func (w *extrasWriter) Write(b []byte) (int, error) {
	w.start()
	return w.ResponseWriter.Write(b)
}

// Flush starts the response, so the extras go out before the first byte, and flushes it.
func (w *extrasWriter) Flush() {
	w.start()
	_ = http.NewResponseController(w.ResponseWriter).Flush() // a writer that cannot flush is not an error here
}

// ReadFrom lets io.Copy use the sendfile path of the real writer.
func (w *extrasWriter) ReadFrom(r io.Reader) (int64, error) {
	w.start()
	if rf, ok := w.ResponseWriter.(io.ReaderFrom); ok {
		return rf.ReadFrom(r)
	}
	return io.Copy(struct{ io.Writer }{w.ResponseWriter}, r)
}

// Unwrap lets http.ResponseController reach the real writer.
func (w *extrasWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

// Middleware guards a handler with the origin check for requests that use a cookie (see CSRF) and
// lets the Authenticator set response headers. It wraps the whole server, outside the API.
func Middleware(cfg Config, next http.Handler) http.Handler {
	origin, _ := OriginOf(cfg.BaseURL)
	guarded := csrf(origin, authEdge(cfg, origin, next))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		e := &extras{}
		ctx := context.WithValue(r.Context(), extrasKey{}, e)
		ctx = context.WithValue(ctx, clientKey{}, ClientInfo{IP: ClientIP(r, cfg.TrustedIPHeader), UserAgent: r.Header.Get("User-Agent")})
		guarded.ServeHTTP(&extrasWriter{ResponseWriter: w, extras: e}, r.WithContext(ctx))
	})
}

var (
	safeMethods = map[string]bool{http.MethodGet: true, http.MethodHead: true, http.MethodOptions: true}
	// A bearer key without a session cookie is no ambient credential: a browser never adds it on its own.
	bearerHeader = regexp.MustCompile(`(?i)^Bearer +\S+$`)
	sessionToken = regexp.MustCompile(`(?:^|;\s*)(?:__Secure-)?ctxflow\.session_token=`)
	// Routes that take no cookie: the signature of the license certificate, and the MCP server (it
	// only reads Authorization: Bearer) authenticate them.
	csrfExempt = map[string]bool{"/api/license/org-cert": true, "/api/v1/mcp": true}
)

// csrf is the CSRF guard of the mutating routes of the API: a request must come from the app origin
// (Origin, or Referer when the browser sends no Origin) and, when it has a body, be application/json,
// which a cross-site form cannot send. A request to /api/v1 with Authorization: Bearer and no
// session cookie skips the origin check. /api/auth and the account routes of /api/v1/auth are not covered: authEdge checks them. The setup and the join of the
// first accounts are covered.
func csrf(appOrigin string, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path := r.URL.Path
		if !strings.HasPrefix(path, "/api/") || ownsItsChecks(path) || safeMethods[r.Method] || csrfExempt[path] {
			next.ServeHTTP(w, r)
			return
		}
		keyOnly := strings.HasPrefix(path, "/api/v1/") &&
			bearerHeader.MatchString(r.Header.Get("Authorization")) &&
			!sessionToken.MatchString(r.Header.Get("Cookie"))
		if !keyOnly && !fromOrigin(r, appOrigin) {
			refuse(w, http.StatusForbidden, "FORBIDDEN", "Forbidden origin")
			return
		}
		if hasBody(r) && !strings.HasPrefix(strings.ToLower(r.Header.Get("Content-Type")), "application/json") {
			refuse(w, http.StatusUnsupportedMediaType, "UNSUPPORTED_MEDIA_TYPE", "Content-Type must be application/json")
			return
		}
		next.ServeHTTP(w, r)
	})
}

// ownsItsChecks is true for the routes whose origin and content type authEdge and their handlers check: /api/auth/* and
// the account routes of /api/v1/auth/*, all but the setup and the join of the first accounts.
func ownsItsChecks(path string) bool {
	if strings.HasPrefix(path, "/api/auth/") {
		return true
	}
	rel, ok := strings.CutPrefix(path, "/api/v1/auth/")
	return ok && rel != "setup" && rel != "join"
}

// fromOrigin is true when the Origin header, or without one the origin of Referer, is the app origin.
func fromOrigin(r *http.Request, appOrigin string) bool {
	if sender, ok := r.Header["Origin"]; ok {
		return sender[0] == appOrigin
	}
	sender, ok := OriginOf(r.Header.Get("Referer"))
	return ok && sender == appOrigin
}

func hasBody(r *http.Request) bool {
	return r.ContentLength > 0 || len(r.TransferEncoding) > 0
}

// refuse answers with the error envelope of the API.
func refuse(w http.ResponseWriter, status int, code, message string) {
	h := w.Header()
	h.Set("Content-Type", "application/json")
	h.Set("Cache-Control", "private, no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(struct {
		Defined bool   `json:"defined"`
		Code    string `json:"code"`
		Status  int    `json:"status"`
		Message string `json:"message"`
	}{false, code, status, message}) // the client is gone when this fails; nothing to do
}

// OriginOf returns the origin of an absolute http(s) URL, or false when it is not one.
func OriginOf(raw string) (string, bool) {
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" {
		return "", false
	}
	return OriginText(u), true
}

// OriginText is scheme://host[:port] of a parsed address: lowercase host, without the default port.
func OriginText(u *url.URL) string {
	host := strings.ToLower(u.Hostname())
	if strings.Contains(host, ":") {
		host = "[" + host + "]"
	}
	port := u.Port()
	if port == "" || (port == "80" && u.Scheme == "http") || (port == "443" && u.Scheme == "https") {
		return u.Scheme + "://" + host
	}
	return u.Scheme + "://" + host + ":" + port
}

// authEdge guards /api/auth/* and /api/v1/auth/*: the rate limit, and the origin check of a mutating
// request that carries a cookie (or a sign-in from a page).
func authEdge(cfg Config, appOrigin string, next http.Handler) http.Handler {
	lim := newLimiter()
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rel, ok := authRelative(r.URL.Path)
		if !ok {
			next.ServeHTTP(w, r)
			return
		}
		w.Header().Set("Cache-Control", "private, no-store")
		if rule, limited := ruleFor(rel); limited {
			if allowed, retry := lim.consume(ClientIP(r, cfg.TrustedIPHeader)+rel, rule); !allowed {
				w.Header().Set("Retry-After", strconv.Itoa(retry))
				w.Header().Set("X-Retry-After", strconv.Itoa(retry))
				api.WriteError(w, api.ErrorBody{Status: http.StatusTooManyRequests, Message: "Too many requests. Please try again later."})
				return
			}
		}
		if !safeMethods[r.Method] && needsOriginCheck(r, rel) {
			if f := checkOrigin(r, appOrigin); f != nil {
				writeFailure(w, f)
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

// authRelative is the path of an account route without its prefix (/api/auth or /api/v1/auth).
func authRelative(path string) (string, bool) {
	for _, prefix := range []string{"/api/auth", "/api/v1/auth"} {
		if rel, ok := strings.CutPrefix(path, prefix); ok && (rel == "" || rel[0] == '/') {
			return rel, true
		}
	}
	return "", false
}

// needsOriginCheck is true for a request that a browser could have made on behalf of a user: one
// with a cookie, or a sign-in that names an origin.
func needsOriginCheck(r *http.Request, rel string) bool {
	if r.Header.Get("Cookie") != "" {
		return true
	}
	return strings.HasPrefix(rel, "/sign-in") && (r.Header.Get("Origin") != "" || r.Header.Get("Referer") != "")
}

// checkOrigin refuses a request whose Origin (or Referer) is not the app.
func checkOrigin(r *http.Request, appOrigin string) *FailureError {
	sender := r.Header.Get("Origin")
	if sender == "" {
		sender = r.Header.Get("Referer")
	}
	if sender == "" || sender == "null" {
		return failure(http.StatusForbidden, "MISSING_OR_NULL_ORIGIN", "Missing or null Origin")
	}
	if got, ok := OriginOf(sender); !ok || got != appOrigin {
		return failure(http.StatusForbidden, "INVALID_ORIGIN", "Invalid origin")
	}
	return nil
}

// writeFailure answers with the error envelope of the API: the code of the rule (the code of the status when it has
// none) and its message.
func writeFailure(w http.ResponseWriter, f *FailureError) {
	api.WriteError(w, api.ErrorBody{Status: f.Status, Code: f.Code, Message: f.Message})
}
