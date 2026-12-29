package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
)

// The exit statuses of a client command.
const (
	exitOK = iota
	exitFailed
	exitUsage
	exitCredential
	exitForbidden
	exitNotFound
	exitLimited
	exitUnavailable
)

// exitHelp is the table of the exit statuses in the help.
const exitHelp = `Exit statuses:
  0  success
  1  any other error, an answer that is not from the ctxflow API, an operation the server does not have, or a
     command cancelled at its confirmation
  2  wrong use, found before any request (also a missing --yes with no terminal to ask on), or a server that
     names itself with another URL
  3  no token, one the server does not accept (401), a browser session that ended or a sign-in that was denied
  4  not allowed (403)
  5  what was asked for does not exist (404)
  6  too many requests (429) or a plan limit
  7  network failure, time limit, or a server that is not available (502, 503, 504)`

// failure is an error with the exit status it ends the program with. Any other error of a command is a usage error.
type failure struct {
	status  int
	message string
	// httpStatus is the status of an answer of the server that is not a success, zero for any other failure.
	httpStatus int
	// envelope is the error as the server sent it, nil for one the server did not send.
	envelope []byte
}

func (f *failure) Error() string { return f.message }

// errorLine is the last line of the error output with --json: the error of the server as it came, or one of the client.
func errorLine(err error) []byte {
	if f, ok := errors.AsType[*failure](err); ok && f.envelope != nil {
		var line bytes.Buffer
		if json.Compact(&line, f.envelope) == nil {
			return escapeJSON(line.Bytes())
		}
	}
	line, encodeErr := encodeAnswer(object{{"code", "CLIENT"}, {"message", clean(err.Error())}})
	if encodeErr != nil {
		return []byte(`{"code":"CLIENT","message":"the error cannot be written"}`)
	}
	return escapeJSON(line)
}

// envelope is the body of an error of the API.
type envelope struct {
	// Defined is false for an error that the contract of the operation does not have.
	Defined *bool  `json:"defined"`
	Code    string `json:"code"`
	Message string `json:"message"`
	Data    struct {
		Issues []issue `json:"issues"`
	} `json:"data"`
}

// issue is one failed field of a validation error; its path is field names and array positions.
type issue struct {
	Path    []any  `json:"path"`
	Message string `json:"message"`
}

// readEnvelope reads an error answer. An answer that is not the envelope of the API (a proxy, another server) has no
// code. A data of another shape leaves the rest of the envelope read.
func readEnvelope(answer []byte) envelope {
	var e envelope
	_ = json.Unmarshal(answer, &e)
	return e
}

// unknownRoute is true for a 404 of the server itself, not of the operation.
func (e envelope) unknownRoute() bool { return e.Defined != nil && !*e.Defined }

// exitStatus is the status a command ends with for an error answer.
func exitStatus(httpStatus int, e envelope) int {
	fromAPI := e.Code != ""
	switch {
	case fromAPI && e.Code == "LIMIT_EXCEEDED":
		return exitLimited
	case httpStatus == http.StatusUnauthorized:
		return exitCredential
	case httpStatus == http.StatusBadGateway, httpStatus == http.StatusServiceUnavailable, httpStatus == http.StatusGatewayTimeout:
		return exitUnavailable
	case !fromAPI:
		return exitFailed
	case httpStatus == http.StatusForbidden:
		return exitForbidden
	case httpStatus == http.StatusNotFound && !e.unknownRoute():
		return exitNotFound
	case httpStatus == http.StatusTooManyRequests:
		return exitLimited
	}
	return exitFailed
}

// refusal is the failure of an answer that is not a success.
func refusal(to server, c call, res response) *failure {
	e := readEnvelope(res.body)
	status := exitStatus(res.status, e)
	if location := res.header.Get("Location"); res.status >= 300 && res.status < 400 {
		return &failure{status: status, message: fmt.Sprintf(
			"the server redirects to %q (HTTP %d); redirects are not followed, check the server URL", location, res.status)}
	}
	f := &failure{status: status, httpStatus: res.status}
	if e.Code == "" {
		f.message = notFromAPI(to, res.status)
	} else {
		f.message, f.envelope = apiMessage(to, c, res.status, e), res.body
	}
	if seconds, _ := retryAfter(res.header); seconds > 0 && (res.status == http.StatusTooManyRequests || status == exitUnavailable) {
		f.message += fmt.Sprintf("\n  The server asks to wait %d s before the next try.", seconds)
	}
	return f
}

// apiMessage is the message of an error of the API: its message, code and status, and every issue of a validation error.
// A refused token names the server that refused it and where the token came from.
func apiMessage(to server, c call, status int, e envelope) string {
	var text strings.Builder
	fmt.Fprintf(&text, "%s (%s, HTTP %d)", e.Message, e.Code, status)
	for _, i := range e.Data.Issues {
		if len(i.Path) == 0 {
			fmt.Fprintf(&text, "\n  %s", i.Message)
			continue
		}
		fmt.Fprintf(&text, "\n  %s: %s", c.inputName(i.Path), i.Message)
	}
	if status == http.StatusUnauthorized && to.credential.token != "" {
		fmt.Fprintf(&text, "\n  %s refused the token from %s: it is wrong, revoked or expired, or it belongs to another server.",
			to.base, to.credential.from())
		if again := to.credential.again(to.login); again != "" {
			fmt.Fprintf(&text, "\n  Run \"%s\" to store another one.", again)
		}
		if to.isDefault {
			fmt.Fprintf(&text, "\n  This is the default server. For your own one, pass --%s or set %s.", flagAPIURL, apiURLVar)
		}
	}
	if status == http.StatusNotFound && e.unknownRoute() {
		fmt.Fprintf(&text, "\n  %s does not have this operation: the URL is wrong or the server is an older version.%s", to.base, urlHint(to))
	}
	return text.String()
}

// inputName is the path of a validation issue as the user knows it: the flag of its first field, or its name.
func (c call) inputName(path []any) string {
	var name strings.Builder
	for i, segment := range path {
		switch s := segment.(type) {
		case string:
			if i == 0 {
				if flag, ok := c.flags[s]; ok {
					s = "--" + flag
				}
				name.WriteString(s)
				continue
			}
			name.WriteString("." + s)
		case float64:
			name.WriteString("[" + strconv.FormatFloat(s, 'f', -1, 64) + "]")
		}
	}
	return name.String()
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

// unanswered is the failure of a request with no complete answer. One that was sent may still have changed something.
func unanswered(to server, c call, reached *progress, err error) *failure {
	problem := "cannot reach"
	if reached.connected.Load() {
		problem = "no complete answer from"
	}
	text := fmt.Sprintf("%s %s: %v", problem, to.base, err)
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		text = fmt.Sprintf("%s %s in %s; --%s changes the limit", problem, to.base, to.timeout, flagTimeout)
	case errors.Is(err, io.ErrUnexpectedEOF):
		text = fmt.Sprintf("%s %s: the connection closed before the answer ended", problem, to.base)
	}
	if reached.sent.Load() && c.method != http.MethodGet {
		text += "\n  The server may have processed the request: if it changes something, check that before you try again."
	}
	return &failure{status: exitUnavailable, message: text}
}
