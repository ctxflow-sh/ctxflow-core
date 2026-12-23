package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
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
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, err := client.Do(req)
	if err != nil {
		if urlErr, ok := errors.AsType[*url.Error](err); ok {
			err = urlErr.Err
		}
		return &failure{exitFailed, fmt.Sprintf("cannot reach %s: %v", to.url, err)}
	}
	defer func() { _ = res.Body.Close() }()
	answer, err := io.ReadAll(res.Body)
	if err != nil {
		return &failure{exitFailed, fmt.Sprintf("read the answer of %s: %v", to.url, err)}
	}
	if res.StatusCode < 200 || res.StatusCode > 299 {
		return refusal(res, answer)
	}
	if len(answer) > 0 && !bytes.HasSuffix(answer, []byte("\n")) {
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
