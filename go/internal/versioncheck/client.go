package versioncheck

import (
	"context"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/licenseserver"
)

// callTimeout is the longest a version check may take.
const callTimeout = 5 * time.Second

// path is the operation of the license server.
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

// client asks the license server about a version.
type client struct {
	server *licenseserver.Client
}

func newClient(serverURL string) client {
	return client{server: licenseserver.New(serverURL, callTimeout)}
}

// check sends the id and the version and returns the body of a 200, or why there is none.
func (c client) check(ctx context.Context, req request) ([]byte, *refusal) {
	res, err := c.server.Do(ctx, http.MethodPost, path, req)
	switch {
	case err != nil:
		return nil, &refusal{reason: err.Error()}
	case res.Status == http.StatusTooManyRequests:
		return nil, &refusal{reason: "status 429", retryAfter: retryAfter(res.Header.Get("Retry-After"), time.Now())}
	case res.Status != http.StatusOK:
		return nil, &refusal{reason: fmt.Sprintf("status %d", res.Status)}
	case res.ReadErr != nil:
		return nil, &refusal{reason: res.ReadErr.Error()}
	}
	return res.Body, nil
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
