package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// The exit statuses of a client command.
const (
	exitOK = iota
	exitFailed
	exitUsage
	exitCredential
)

// failure is an error with the exit status it ends the program with. Any other error of a command is a usage error.
type failure struct {
	status  int
	message string
}

func (f *failure) Error() string { return f.message }

// server is where the requests go and with what credential.
type server struct {
	// url is the base URL of the server followed by the base path of the API.
	url       string
	token     string
	userAgent string
}

// The limits of the wait for a server. The body of an answer has none: a long one may keep arriving.
const (
	connectTimeout = 30 * time.Second
	headerTimeout  = 2 * time.Minute
)

// newClient bounds the wait for a connection and for the headers of an answer, and follows no redirect.
func newClient() *http.Client {
	return &http.Client{
		Transport: &http.Transport{
			Proxy:                 http.ProxyFromEnvironment,
			DialContext:           (&net.Dialer{Timeout: connectTimeout}).DialContext,
			ForceAttemptHTTP2:     true,
			TLSHandshakeTimeout:   connectTimeout,
			ResponseHeaderTimeout: headerTimeout,
		},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

// send makes the request and writes the body of a successful answer to out, ending in a newline. It never follows a
// redirect, so that the token never reaches another host.
func send(ctx context.Context, to server, c call, out io.Writer) error {
	var body io.Reader = http.NoBody
	if c.body != nil {
		body = bytes.NewReader(c.body)
	}
	req, err := http.NewRequestWithContext(ctx, c.method, to.url+c.target, body)
	if err != nil {
		return fmt.Errorf("build the request: %w", err)
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", to.userAgent)
	if c.body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if to.token != "" {
		req.Header.Set("Authorization", "Bearer "+to.token)
	}
	res, err := newClient().Do(req)
	if err != nil {
		if urlErr, ok := errors.AsType[*url.Error](err); ok {
			err = urlErr.Err
		}
		problem := "cannot reach"
		if netErr, ok := errors.AsType[net.Error](err); ok && netErr.Timeout() {
			problem = "timed out waiting for"
		}
		return &failure{exitFailed, fmt.Sprintf("%s %s: %v", problem, to.url, err)}
	}
	defer func() { _ = res.Body.Close() }()
	answer, err := io.ReadAll(res.Body)
	if err != nil {
		return &failure{exitFailed, fmt.Sprintf("read the answer of %s: %v", to.url, err)}
	}
	if res.StatusCode < 200 || res.StatusCode > 299 {
		return refusal(res, answer)
	}
	if res.StatusCode == http.StatusNoContent {
		return nil
	}
	if !json.Valid(answer) {
		return &failure{exitFailed, fmt.Sprintf("the answer of %s is not JSON (HTTP %d): is it the URL of a ctxflow server?",
			to.url, res.StatusCode)}
	}
	return writeLine(out, answer)
}

// writeLine writes the answer as it is, ending in a newline.
func writeLine(out io.Writer, answer []byte) error {
	if !bytes.HasSuffix(answer, []byte("\n")) {
		answer = append(answer, '\n')
	}
	if _, err := out.Write(answer); err != nil {
		return &failure{exitFailed, fmt.Sprintf("write the answer: %v", err)}
	}
	return nil
}

// refusal is the failure of an answer that is not a success: its message, code and status, and every issue of a
// validation error.
func refusal(res *http.Response, answer []byte) *failure {
	status := exitFailed
	if res.StatusCode == http.StatusUnauthorized {
		status = exitCredential
	}
	if location := res.Header.Get("Location"); res.StatusCode >= 300 && res.StatusCode < 400 {
		return &failure{status, fmt.Sprintf("the server redirects to %q (HTTP %d); redirects are not followed, check the server URL",
			location, res.StatusCode)}
	}
	var envelope struct {
		Code    string `json:"code"`
		Message string `json:"message"`
		Data    struct {
			Issues []struct {
				Path    []any  `json:"path"`
				Message string `json:"message"`
			} `json:"issues"`
		} `json:"data"`
	}
	// An answer that is not the envelope of the API (a proxy, another server) is reported by its status. A data of
	// another shape leaves the rest of the envelope read.
	_ = json.Unmarshal(answer, &envelope)
	if envelope.Code == "" {
		return &failure{status, fmt.Sprintf("%s (HTTP %d)", http.StatusText(res.StatusCode), res.StatusCode)}
	}
	var text strings.Builder
	fmt.Fprintf(&text, "%s (%s, HTTP %d)", envelope.Message, envelope.Code, res.StatusCode)
	for _, issue := range envelope.Data.Issues {
		segments := make([]string, len(issue.Path))
		for i, s := range issue.Path {
			segments[i] = fmt.Sprint(s)
		}
		if len(segments) == 0 {
			fmt.Fprintf(&text, "\n  %s", issue.Message)
			continue
		}
		fmt.Fprintf(&text, "\n  %s: %s", strings.Join(segments, "."), issue.Message)
	}
	return &failure{status, text.String()}
}
