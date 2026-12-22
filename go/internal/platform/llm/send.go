package llm

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"strconv"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/egress"
)

// maxResponseBytes is the largest response body read.
const maxResponseBytes = 4 << 20

// anthropicVersion is the version of the Anthropic API the requests are written for.
const anthropicVersion = "2026-10-21"

// send does one request and decodes a 200 JSON answer into out.
func (c *Client) send(ctx context.Context, method, path string, body []byte, out any) error {
	req, err := http.NewRequestWithContext(ctx, method, c.base+path, bytes.NewReader(body))
	if err != nil {
		return &Error{Kind: ErrRejected}
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	c.authorize(req.Header)
	res, err := c.http.Do(req)
	if err != nil {
		return &Error{Kind: transportKind(ctx, err)}
	}
	defer func() { _ = res.Body.Close() }()
	raw, err := io.ReadAll(io.LimitReader(res.Body, maxResponseBytes+1))
	switch {
	case res.StatusCode != http.StatusOK:
		return statusError(res, raw, time.Now())
	case err != nil:
		return &Error{Kind: transportKind(ctx, err), Status: res.StatusCode}
	case len(raw) > maxResponseBytes || json.Unmarshal(raw, out) != nil:
		return &Error{Kind: ErrInvalidAnswer, Status: res.StatusCode}
	}
	return nil
}

func (c *Client) authorize(h http.Header) {
	if c.provider == Anthropic {
		h.Set("X-Api-Key", c.key())
		h.Set("Anthropic-Version", anthropicVersion)
		return
	}
	if key := c.key(); key != "" {
		h.Set("Authorization", "Bearer "+key)
	}
}

// transportKind names a failure to get or to read an answer. The cause is dropped: it may quote the URL or a header.
func transportKind(ctx context.Context, err error) error {
	var network net.Error
	switch {
	case errors.Is(ctx.Err(), context.Canceled):
		return context.Canceled
	case errors.Is(ctx.Err(), context.DeadlineExceeded):
		return ErrTimeout
	case errors.Is(err, egress.ErrRefused):
		return ErrRefusedAddress
	case errors.As(err, &network) && network.Timeout():
		return ErrTimeout
	default:
		return ErrUnavailable
	}
}

// statusError names a response that is not a 200. Only the error code is read from its body.
func statusError(res *http.Response, body []byte, now time.Time) *Error {
	var envelope struct {
		Error struct {
			Code any `json:"code"`
		} `json:"error"`
	}
	if json.Unmarshal(body, &envelope) != nil {
		envelope.Error.Code = nil
	}
	e := &Error{Status: res.StatusCode, RetryAfter: retryAfter(res.Header.Get("Retry-After"), now)}
	switch {
	case envelope.Error.Code == "model_not_found" || res.StatusCode == http.StatusNotFound:
		e.Kind = ErrModelNotFound
	case res.StatusCode == http.StatusUnauthorized || res.StatusCode == http.StatusForbidden:
		e.Kind = ErrKeyRejected
	case res.StatusCode == http.StatusTooManyRequests:
		e.Kind = ErrRateLimited
	case res.StatusCode == http.StatusRequestTimeout || res.StatusCode == http.StatusGatewayTimeout:
		e.Kind = ErrTimeout
	case res.StatusCode >= http.StatusInternalServerError:
		e.Kind = ErrUnavailable
	default:
		e.Kind = ErrRejected
	}
	return e
}

// retryAfter reads a Retry-After header: a number of seconds or an HTTP date.
func retryAfter(header string, now time.Time) time.Duration {
	if seconds, err := strconv.Atoi(header); err == nil {
		return max(time.Duration(seconds)*time.Second, 0)
	}
	if at, err := http.ParseTime(header); err == nil {
		return max(at.Sub(now), 0)
	}
	return 0
}
