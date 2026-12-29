// Package httpserver runs an HTTP server until its context ends.
package httpserver

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"sync/atomic"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/wire"
)

const (
	readHeaderTimeout = 10 * time.Second
	idleTimeout       = 60 * time.Second
)

// SecurityHeaders sets, on every response, the headers that keep the app out
// of other sites' frames and of search indexes, and pin HTTPS.
func SecurityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Frame-Options", "DENY")
		h.Set("Content-Security-Policy", "frame-ancestors 'none'")
		h.Set("Strict-Transport-Security", "max-age=63072000; includeSubDomains")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "strict-origin-when-cross-origin")
		// The app, the API and the sign-in pages are not search content. robots.txt lets crawlers fetch pages, so
		// they see this header and drop the URLs.
		h.Set("X-Robots-Tag", "noindex, nofollow")
		next.ServeHTTP(w, r)
	})
}

// CutError is what Run returns after a stop signal when the grace ran out with requests still open: they were cut. It
// is a normal stop, not a failure.
type CutError struct{ Open int64 }

func (e *CutError) Error() string {
	return fmt.Sprintf("shutdown grace expired with %d open requests, which were cut", e.Open)
}

// Run serves handler on addr until ctx is cancelled, then stops accepting
// connections and waits up to grace for in-flight requests. When grace runs out, the request contexts are cancelled and
// the connections closed, so Run returns promptly with a *CutError and no handler keeps the process alive. Every response
// carries the SecurityHeaders. ready, when not nil, receives the bound
// address once the listener is open.
func Run(ctx context.Context, addr string, handler http.Handler, grace time.Duration, ready func(net.Addr)) error {
	lc := net.ListenConfig{}
	ln, err := lc.Listen(ctx, "tcp", addr)
	if err != nil {
		return fmt.Errorf("listen on %s: %w", addr, err)
	}
	var open atomic.Int64
	// The request contexts do not end with ctx (that is the stop signal, and requests may finish); they end when the
	// grace is over, or when Run returns.
	baseCtx, cancelBase := context.WithCancel(context.WithoutCancel(ctx))
	defer cancelBase()
	srv := &http.Server{
		Handler:           SecurityHeaders(counted(&open, handler)),
		ReadHeaderTimeout: readHeaderTimeout,
		IdleTimeout:       idleTimeout,
		BaseContext:       func(net.Listener) context.Context { return baseCtx },
	}
	if ready != nil {
		ready(ln.Addr())
	}

	serveErr := make(chan error, 1)
	go func() { serveErr <- srv.Serve(ln) }()

	select {
	case err := <-serveErr:
		return fmt.Errorf("serve: %w", err)
	case <-ctx.Done():
	}

	shutdownCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), grace)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		cancelBase()
		_ = srv.Close() // closes what is left; the error carries nothing more than the one returned below
		if serr := <-serveErr; !errors.Is(serr, http.ErrServerClosed) {
			err = errors.Join(err, serr)
		}
		if errors.Is(err, context.DeadlineExceeded) {
			return &CutError{Open: open.Load()}
		}
		return fmt.Errorf("shutdown: %w", err)
	}
	if err := <-serveErr; !errors.Is(err, http.ErrServerClosed) {
		return fmt.Errorf("serve: %w", err)
	}
	return nil
}

// counted counts the requests in flight.
func counted(n *atomic.Int64, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n.Add(1)
		defer n.Add(-1)
		next.ServeHTTP(w, r)
	})
}

// RefuseKey is the 401 of a /v1 route for a missing, unknown or revoked ingest key.
func RefuseKey(w http.ResponseWriter) {
	w.Header().Set("WWW-Authenticate", "Bearer")
	WriteJSON(w, http.StatusUnauthorized, wire.RPCStatus{Code: wire.RPCUnauthenticated, Message: "unauthenticated"})
}

// WriteJSON answers with status and v as a JSON document.
func WriteJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(v); err != nil {
		// The status is sent already, and the client is probably gone: nothing to answer, so only a trace.
		slog.Debug("httpserver: could not write the JSON body", "error", err)
	}
}
