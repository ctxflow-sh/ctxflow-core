// Package hub calls the ctxflow hub through the client generated from openapi.json (package hubapi, `make hub-gen`).
// A request carries no credential and nothing about this instance, follows no redirect, has a time limit and reads at
// most 5 MB. No error of the package quotes the base URL.
package hub

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"math"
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

// ErrResponseTooLarge is the cause of the failure for an answer longer than 5 MB.
var ErrResponseTooLarge = errors.New("the answer is larger than 5 MB")

// Error is a call to the hub that gave no usable answer.
type Error struct {
	// Status is the HTTP status of the answer; 0 when there was none.
	Status int
	// RetryAfter is the wait that the answer asked for in Retry-After; 0 when it asked for none.
	RetryAfter time.Duration
	cause      error
}

// Error describes the failure without the URL of the hub.
func (e *Error) Error() string {
	switch {
	case e.Status == 0:
		return fmt.Sprintf("hub: no answer: %v", e.cause)
	case e.cause == nil:
		return fmt.Sprintf("hub: status %d", e.Status)
	}
	return fmt.Sprintf("hub: status %d: %v", e.Status, e.cause)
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
	api       *hubapi.Client
	transport *transport
}

// New returns a client of the hub at baseURL, an absolute http or https URL without user information.
func New(baseURL string) (*Client, error) {
	u, err := url.Parse(baseURL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil {
		return nil, errors.New("hub: the base URL must be an absolute http or https URL without user information")
	}
	t := &transport{next: http.DefaultTransport, timeout: callTimeout}
	api, err := hubapi.NewClient(baseURL, hubapi.WithHTTPClient(t))
	if err != nil {
		return nil, fmt.Errorf("hub: create the client: %w", err)
	}
	return &Client{api: api, transport: t}, nil
}

// transport sends the requests of the generated client. It works on a RoundTripper and not on an http.Client, so that
// no redirect is followed, no credential is added and no error quotes the URL.
type transport struct {
	next    http.RoundTripper
	timeout time.Duration
}

// Do sends req and returns the answer with its whole body already read. Its failures are *Error.
func (t *transport) Do(req *http.Request) (*http.Response, error) {
	ctx, cancel := context.WithTimeout(req.Context(), t.timeout)
	defer cancel()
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
		return nil, failure(res, ErrResponseTooLarge)
	}
	res.Body = io.NopCloser(bytes.NewReader(body))
	return res, nil
}
