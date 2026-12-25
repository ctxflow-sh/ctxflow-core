// Package hub calls the ctxflow hub through the client generated from openapi.json (package hubapi, `make hub-gen`).
// A request carries nothing about this instance and no credential but that of the base URL, follows no redirect, has a
// time limit and reads at most 5 MB. No error of the package quotes the base URL.
package hub

import (
	"bytes"
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"math"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/hub/hubapi"
)

const (
	// callTimeout is the longest a call may take, the read of the answer included.
	callTimeout = 30 * time.Second
	// MaxResponseBytes is the longest answer accepted; a longer one is an error, never a cut body.
	MaxResponseBytes = 5 << 20
)

// errResponseTooLarge is the cause of the failure for an answer longer than 5 MB.
var errResponseTooLarge = errors.New("the answer is larger than 5 MB")

// Error is a call to the hub that gave no usable answer.
type Error struct {
	// Status is the HTTP status of the answer; 0 when there was none.
	Status int
	// RetryAfter is the wait that the answer asked for in Retry-After; 0 when it asked for none.
	RetryAfter time.Duration
	cause      error
}

// Error names the kind of failure, never the URL of the hub nor its host: an error of the network quotes them, so its
// text is not used.
func (e *Error) Error() string {
	switch {
	case e.Status == 0:
		return "hub: no answer: " + networkFailure(e.cause)
	case e.cause == nil:
		return fmt.Sprintf("hub: status %d", e.Status)
	case errors.Is(e.cause, errNotJSON) || errors.Is(e.cause, errResponseTooLarge):
		return fmt.Sprintf("hub: status %d: %v", e.Status, e.cause)
	}
	return fmt.Sprintf("hub: status %d: %s", e.Status, networkFailure(e.cause))
}

// networkFailure is the kind of an error of the network.
func networkFailure(err error) string {
	if _, ok := errors.AsType[*net.DNSError](err); ok {
		return "name lookup failed"
	}
	if timeout, ok := errors.AsType[net.Error](err); ok && timeout.Timeout() {
		return "timeout"
	}
	if tlsFailure(err) {
		return "TLS failed"
	}
	return "connection failed"
}

func tlsFailure(err error) bool {
	if _, ok := errors.AsType[*tls.CertificateVerificationError](err); ok {
		return true
	}
	if _, ok := errors.AsType[tls.RecordHeaderError](err); ok {
		return true
	}
	// An alert of the handshake, sent or received, has no exported type.
	if op, ok := errors.AsType[*net.OpError](err); ok && (op.Op == "remote error" || op.Op == "local error") {
		return true
	}
	return errors.Is(err, http.ErrSchemeMismatch)
}

// Unwrap returns the cause, nil when the status alone is the failure.
func (e *Error) Unwrap() error { return e.cause }

// failure is the Error of an answer that cannot be used.
func failure(res *http.Response, cause error) *Error {
	return &Error{Status: res.StatusCode, RetryAfter: retryAfter(res.Header.Get("Retry-After"), time.Now()), cause: cause}
}

// retryAfter reads a Retry-After value, seconds or an HTTP date; 0 when it is absent, invalid or in the past.
func retryAfter(value string, now time.Time) time.Duration {
	if seconds, err := strconv.ParseInt(value, 10, 64); err == nil {
		return time.Duration(min(max(seconds, 0), math.MaxInt64/int64(time.Second))) * time.Second
	}
	if at, err := http.ParseTime(value); err == nil {
		return max(at.Sub(now), 0)
	}
	return 0
}

// Client calls one hub.
type Client struct {
	api *hubapi.Client
}

// New returns a client of the hub at baseURL, an absolute http or https URL. The user and password it may carry are sent as basic auth.
func New(baseURL string) (*Client, error) {
	u, err := url.Parse(baseURL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return nil, errors.New("hub: the base URL must be an absolute http or https URL")
	}
	t := &transport{next: http.DefaultTransport, timeout: callTimeout}
	api, err := hubapi.NewClient(baseURL, hubapi.WithHTTPClient(t))
	if err != nil {
		return nil, fmt.Errorf("hub: create the client: %w", err)
	}
	return &Client{api: api}, nil
}

// transport sends the requests of the generated client. It works on a RoundTripper and not on an http.Client, so that
// no redirect is followed, no credential but that of the base URL is sent and no error quotes the URL.
type transport struct {
	next    http.RoundTripper
	timeout time.Duration
}

// Do sends req and returns the answer with its whole body already read. Its failures are *Error.
func (t *transport) Do(req *http.Request) (*http.Response, error) {
	ctx, cancel := context.WithTimeout(req.Context(), t.timeout)
	defer cancel()
	if user := req.URL.User; user != nil {
		password, _ := user.Password()
		req.SetBasicAuth(user.Username(), password)
	}
	res, err := t.next.RoundTrip(req.WithContext(ctx))
	if err != nil {
		return nil, &Error{cause: err}
	}
	defer func() { _ = res.Body.Close() }() // the answer is read; nothing to report on close
	body, err := io.ReadAll(io.LimitReader(res.Body, MaxResponseBytes+1))
	if err != nil {
		return nil, failure(res, fmt.Errorf("read the answer: %w", err))
	}
	if len(body) > MaxResponseBytes {
		return nil, failure(res, errResponseTooLarge)
	}
	res.Body = io.NopCloser(bytes.NewReader(body))
	return res, nil
}
