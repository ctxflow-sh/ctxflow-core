// Package licenseserver sends the HTTP requests of the core to the license server: one base URL, a timeout, no
// redirects, a bounded response read and a JSON request body. What an answer means belongs to the caller.
package licenseserver

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"
)

// PublicURL is the public license server.
const PublicURL = "https://license.ctxflow.sh"

// maxResponseBytes caps what is read from the license server.
const maxResponseBytes = 1 << 20

// Client calls one license server.
type Client struct {
	baseURL string
	http    *http.Client
}

// Response is what the license server answered.
type Response struct {
	Status int
	Header http.Header
	// Body is the answer, cut at the read limit.
	Body []byte
	// ReadErr is the failure that stopped the read of the body; Body then holds what came before it.
	ReadErr error
}

// EncodeError means the request body could not be written as JSON, so nothing was sent.
type EncodeError struct{ Err error }

func (e *EncodeError) Error() string { return e.Err.Error() }

// Unwrap returns the encoding failure.
func (e *EncodeError) Unwrap() error { return e.Err }

// New returns a client of the license server at serverURL (empty: no server, see Configured) whose calls take at most
// timeout.
func New(serverURL string, timeout time.Duration) *Client {
	return &Client{
		baseURL: strings.TrimRight(strings.TrimSpace(serverURL), "/"),
		http: &http.Client{
			Timeout:       timeout,
			CheckRedirect: func(*http.Request, []*http.Request) error { return errors.New("the license server redirected") },
		},
	}
}

// Configured is true when the client has a server to call.
func (c *Client) Configured() bool { return c.baseURL != "" }

// Do sends method path with body as JSON (nil: no body) and reads the answer. The error means there is no answer.
func (c *Client) Do(ctx context.Context, method, path string, body any) (Response, error) {
	var reader io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return Response{}, &EncodeError{Err: err}
		}
		reader = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.baseURL+path, reader)
	if err != nil {
		return Response{}, err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	res, err := c.http.Do(req)
	if err != nil {
		return Response{}, err
	}
	defer func() { _ = res.Body.Close() }() // the answer is read; nothing to report on close
	data, err := io.ReadAll(io.LimitReader(res.Body, maxResponseBytes))
	return Response{Status: res.StatusCode, Header: res.Header, Body: data, ReadErr: err}, nil
}
