package versioncheck

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// callTimeout is the longest a version check may take.
const callTimeout = 5 * time.Second

// maxResponseBytes caps what is read from the hub.
const maxResponseBytes = 1 << 20

// path is the operation of the hub.
const path = "/v1/version-check"

// request is all that is sent.
type request struct {
	PingID  string `json:"ping_id"`
	Version string `json:"version"`
}

// refusal is an answer that cannot be used.
type refusal struct {
	reason string
	// retryAfter is the wait a 429 asked for; zero when none.
	retryAfter time.Duration
}

// client asks the hub about a version.
type client struct {
	endpoint string
	http     *http.Client
}

func newClient(hub url.URL) client {
	return client{endpoint: hub.String() + path, http: &http.Client{
		Timeout:       callTimeout,
		CheckRedirect: func(*http.Request, []*http.Request) error { return errors.New("the ctxflow hub redirected") },
	}}
}

// check sends the id and the version and returns the body of a 200, or why there is none.
func (c client) check(ctx context.Context, body request) ([]byte, *refusal) {
	raw, err := json.Marshal(body)
	if err != nil {
		return nil, &refusal{reason: err.Error()}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.endpoint, bytes.NewReader(raw))
	if err != nil {
		return nil, &refusal{reason: failure(err)}
	}
	req.Header.Set("Content-Type", "application/json")
	res, err := c.http.Do(req)
	if err != nil {
		return nil, &refusal{reason: failure(err)}
	}
	defer func() { _ = res.Body.Close() }() // the answer is read; nothing to report on close
	switch res.StatusCode {
	case http.StatusOK:
	case http.StatusTooManyRequests:
		return nil, &refusal{reason: "status 429", retryAfter: retryAfter(res.Header.Get("Retry-After"), time.Now())}
	default:
		return nil, &refusal{reason: fmt.Sprintf("status %d", res.StatusCode)}
	}
	answer, err := io.ReadAll(io.LimitReader(res.Body, maxResponseBytes))
	if err != nil {
		return nil, &refusal{reason: failure(err)}
	}
	return answer, nil
}

// failure is the text of err without the URL of the request, which can hold credentials: a request error quotes it.
func failure(err error) string {
	if request, ok := errors.AsType[*url.Error](err); ok {
		return request.Err.Error()
	}
	return err.Error()
}

// maxWait is the longest wait a Retry-After is followed for.
const maxWait = 30 * 24 * time.Hour

// retryAfter reads a Retry-After header (seconds or an HTTP date) as a wait from now, at most maxWait; zero when the
// header is absent or cannot be read.
func retryAfter(header string, now time.Time) time.Duration {
	header = strings.TrimSpace(header)
	if seconds, err := strconv.ParseInt(header, 10, 64); err == nil {
		return time.Duration(min(max(seconds, 0), int64(maxWait/time.Second))) * time.Second
	}
	at, err := http.ParseTime(header)
	if err != nil {
		return 0
	}
	return min(max(at.Sub(now), 0), maxWait)
}
