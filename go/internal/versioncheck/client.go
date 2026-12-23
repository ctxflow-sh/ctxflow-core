package versioncheck

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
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
	// printable is true when the server URL may be named in a log, and so may the errors that could quote it.
	printable bool
}

func newClient(serverURL string) client {
	_, printable := printableServer(serverURL)
	return client{server: licenseserver.New(serverURL, callTimeout), printable: printable}
}

// check sends the id and the version and returns the body of a 200, or why there is none.
func (c client) check(ctx context.Context, req request) ([]byte, *refusal) {
	res, err := c.server.Do(ctx, http.MethodPost, path, req)
	switch {
	case err != nil:
		return nil, &refusal{reason: c.failure(err)}
	case res.Status == http.StatusTooManyRequests:
		return nil, &refusal{reason: "status 429", retryAfter: retryAfter(res.Header.Get("Retry-After"), time.Now())}
	case res.Status != http.StatusOK:
		return nil, &refusal{reason: fmt.Sprintf("status %d", res.Status)}
	case res.ReadErr != nil:
		return nil, &refusal{reason: res.ReadErr.Error()}
	}
	return res.Body, nil
}

// failure is why there was no answer, in words that never carry the server URL: it may hold credentials.
func (c client) failure(err error) string {
	if !c.printable {
		return "the request could not be made: check CTXFLOW_LICENSE_SERVER_URL"
	}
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
