package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptrace"
	"net/url"
	"strings"
	"sync/atomic"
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
	// base is the URL of the server, and isDefault is set when the user named none.
	base      string
	isDefault bool
	// url is base followed by the base path of the API.
	url string
	// timeout is the longest a request may take, its answer included; zero is no limit.
	timeout   time.Duration
	token     string
	userAgent string
}

// defaultTimeout is over the time a server gives to a database query by default, so that its own error arrives first.
const defaultTimeout = 90 * time.Second

// newClient follows no redirect. The context of a request bounds its time.
func newClient() *http.Client {
	return &http.Client{
		Transport:     &http.Transport{Proxy: http.ProxyFromEnvironment},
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
	if to.timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, to.timeout)
		defer cancel()
	}
	var reached progress
	req, err := http.NewRequestWithContext(reached.trace(ctx), c.method, to.url+c.target, body)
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
		return unanswered(to, c, &reached, err)
	}
	defer func() { _ = res.Body.Close() }()
	answer, err := io.ReadAll(res.Body)
	if err != nil {
		return unanswered(to, c, &reached, err)
	}
	if res.StatusCode < 200 || res.StatusCode > 299 {
		return refusal(to, res, answer)
	}
	if res.StatusCode == http.StatusNoContent {
		return nil
	}
	if !json.Valid(answer) {
		return &failure{exitFailed, fmt.Sprintf("the answer of %s is not JSON (HTTP %d): is it the URL of a ctxflow server?",
			to.base, res.StatusCode)}
	}
	return writeLine(out, answer)
}

// progress is how far a request got.
type progress struct{ connected, sent atomic.Bool }

func (p *progress) trace(ctx context.Context) context.Context {
	return httptrace.WithClientTrace(ctx, &httptrace.ClientTrace{
		GotConn:      func(httptrace.GotConnInfo) { p.connected.Store(true) },
		WroteRequest: func(info httptrace.WroteRequestInfo) { p.sent.Store(info.Err == nil) },
	})
}

// unanswered is the failure of a request with no complete answer. One that was sent may still have changed something.
func unanswered(to server, c call, reached *progress, err error) *failure {
	problem := "cannot reach"
	if reached.connected.Load() {
		problem = "no complete answer from"
	}
	text := fmt.Sprintf("%s %s: %v", problem, to.base, err)
	if errors.Is(err, context.DeadlineExceeded) {
		text = fmt.Sprintf("%s %s in %s; --%s changes the limit", problem, to.base, to.timeout, flagTimeout)
	}
	if reached.sent.Load() && c.method != http.MethodGet {
		text += "\n  The server may have processed the request: if it changes something, check that before you try again."
	}
	return &failure{exitFailed, text}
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
// validation error. A refused token names the server that refused it.
func refusal(to server, res *http.Response, answer []byte) *failure {
	status := exitFailed
	if res.StatusCode == http.StatusUnauthorized {
		status = exitCredential
	}
	if location := res.Header.Get("Location"); res.StatusCode >= 300 && res.StatusCode < 400 {
		return &failure{status, fmt.Sprintf("the server redirects to %q (HTTP %d); redirects are not followed, check the server URL",
			location, res.StatusCode)}
	}
	var envelope struct {
		// Defined is false for an error that the contract of the operation does not have.
		Defined *bool  `json:"defined"`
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
		return &failure{status, notFromAPI(to, res.StatusCode)}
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
	if status == exitCredential && to.token != "" {
		fmt.Fprintf(&text, "\n  %s refused the token: it is wrong, revoked or expired, or it belongs to another server.", to.base)
		if to.isDefault {
			fmt.Fprintf(&text, "\n  This is the default server. For your own one, pass --%s or set %s.", flagAPIURL, apiURLVar)
		}
	}
	if res.StatusCode == http.StatusNotFound && envelope.Defined != nil && !*envelope.Defined {
		fmt.Fprintf(&text, "\n  %s does not have this operation: the URL is wrong or the server is an older version.%s", to.base, urlHint(to))
	}
	return &failure{status, text.String()}
}

// notFromAPI is the message of an error answer that the API of ctxflow did not write.
func notFromAPI(to server, status int) string {
	text := strings.TrimSpace(fmt.Sprintf("%s (HTTP %d)", http.StatusText(status), status))
	switch {
	case status >= http.StatusInternalServerError, status == http.StatusUnauthorized, status == http.StatusForbidden,
		status == http.StatusTooManyRequests:
		return fmt.Sprintf("%s: this answer of %s is not from the ctxflow API\n"+
			"  A proxy or a firewall may have sent it, the server may be down, or the URL is wrong.", text, to.base)
	default:
		return fmt.Sprintf("%s: %s does not look like a ctxflow server%s", text, to.base, urlHint(to))
	}
}

// urlHint says which URL is expected, when the user named one.
func urlHint(to server) string {
	if to.isDefault {
		return ""
	}
	return "\n  The URL is the address where the web app opens, with no page path, such as " + defaultAPIURL + "."
}
