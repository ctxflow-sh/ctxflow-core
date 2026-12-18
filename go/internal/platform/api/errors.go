package api

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"regexp"
	"strconv"
	"strings"

	"github.com/danielgtaylor/huma/v2"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/apierr"
)

// envelope is the body of every error of the API: {defined, code, status, message, data?}. It
// is defined when the operation declared the code, and undefined for any other failure (a route
// that does not exist, an unexpected error).
type envelope struct {
	Defined bool        `json:"defined"`
	Code    apierr.Code `json:"code"`
	Status  int         `json:"status"`
	Message string      `json:"message"`
	Data    any         `json:"data,omitempty"`
}

// Error implements error.
func (e *envelope) Error() string { return string(e.Code) + ": " + e.Message }

// GetStatus implements huma.StatusError.
func (e *envelope) GetStatus() int { return e.Status }

// declaration says whether the operation declared an error in its OpenAPI responses.
type declaration bool

const (
	declaredError   declaration = true
	undeclaredError declaration = false
)

func newEnvelope(code apierr.Code, declared declaration, message string, data any) *envelope {
	if message == "" {
		message = apierr.DefaultMessage(code)
	}
	return &envelope{Defined: bool(declared), Code: code, Status: apierr.Status(code), Message: message, Data: data}
}

// fromDomain is the envelope of a domain error; it is defined when declared holds its code.
func fromDomain(e *apierr.Error, declared map[apierr.Code]bool) *envelope {
	return newEnvelope(e.Code, declaration(declared[e.Code]), e.Message, e.Data)
}

// jsonFormat writes compact JSON with no trailing newline and no HTML escaping, as clients of the API expect. It reads with encoding/json: a repeated key takes the last value, as JSON.parse does.
var jsonFormat = huma.Format{Marshal: marshalJSON, Unmarshal: json.Unmarshal}

func marshalJSON(w io.Writer, v any) error {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return err
	}
	_, err := w.Write(bytes.TrimSuffix(buf.Bytes(), []byte("\n")))
	return err
}

// writeEnvelope sends env as JSON.
func writeEnvelope(w http.ResponseWriter, env *envelope) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(env.Status)
	_ = marshalJSON(w, env) // the client is gone when this fails; nothing to do
}

// codeByStatus names the transport statuses that huma raises on its own.
var codeByStatus = map[int]apierr.Code{
	http.StatusBadRequest:            apierr.BadRequest,
	http.StatusUnauthorized:          apierr.Unauthorized,
	http.StatusForbidden:             apierr.Forbidden,
	http.StatusNotFound:              apierr.NotFound,
	http.StatusMethodNotAllowed:      apierr.MethodNotAllowed,
	http.StatusRequestTimeout:        apierr.RequestTimeout,
	http.StatusConflict:              apierr.Conflict,
	http.StatusGone:                  apierr.Gone,
	http.StatusRequestEntityTooLarge: apierr.PayloadTooLarge,
	http.StatusUnsupportedMediaType:  apierr.UnsupportedMediaType,
	http.StatusTooManyRequests:       apierr.RateLimited,
}

// malformedBody is the text oRPC answers for a body that is not JSON.
const malformedBody = "Malformed request. Ensure the request body is properly formatted and the 'Content-Type' header is set correctly."

// newError is huma.NewError: every error huma raises itself (validation, parsing, body limits,
// content type) becomes the envelope. Validation is the contract's VALIDATION error, defined for
// every operation; anything else is undefined.
func newError(status int, msg string, errs ...error) huma.StatusError {
	return newErrorWithContext(nil, status, msg, errs...)
}

// newErrorWithContext is huma.NewErrorWithContext. With the context of an operation, validation
// issues are worded and ordered like zod's.
func newErrorWithContext(ctx huma.Context, status int, msg string, errs ...error) huma.StatusError {
	for _, err := range errs {
		var env *envelope
		if errors.As(err, &env) {
			return env
		}
	}
	switch {
	case status == http.StatusUnprocessableEntity:
		return validationOf(ctx, errs)
	case status >= http.StatusInternalServerError:
		return newEnvelope(apierr.Internal, undeclaredError, "", nil)
	}
	code, ok := codeByStatus[status]
	if !ok {
		code = apierr.BadRequest
	}
	switch status {
	case http.StatusBadRequest:
		msg = malformedBody
	case http.StatusRequestEntityTooLarge:
		msg = ""
	}
	return newEnvelope(code, undeclaredError, msg, nil)
}

// validationOf is the VALIDATION envelope of the errors huma raised for a request.
func validationOf(ctx huma.Context, errs []error) *envelope {
	if ctx != nil {
		if oc, ok := ctx.Context().Value(opContextKey{}).(*opContext); ok {
			return oc.validation(errs)
		}
	}
	return newEnvelope(apierr.Validation, declaredError, "", apierr.ValidationData{Issues: issuesOf(errs)})
}

func asDetail(err error, target **huma.ErrorDetail) bool { return errors.As(err, target) }

// issuesOf turns huma's error details into the issues of a VALIDATION error.
func issuesOf(errs []error) []apierr.ValidationIssue {
	issues := make([]apierr.ValidationIssue, 0, len(errs))
	for _, err := range errs {
		var d *huma.ErrorDetail
		if errors.As(err, &d) {
			issues = append(issues, issueOf(d.Location, d.Message))
		}
	}
	return issues
}

var requiredProperty = regexp.MustCompile(`^expected required property (.+) to be present$`)

// issueOf builds one issue from a huma location ("query.limit", "body.items[0].name"). A missing
// required property is reported at the property, as zod does.
func issueOf(location, message string) apierr.ValidationIssue {
	path := pathOf(location)
	if m := requiredProperty.FindStringSubmatch(message); m != nil {
		path = append(path, m[1])
	}
	return apierr.ValidationIssue{Path: path, Message: message}
}

var inputLocations = map[string]bool{"query": true, "path": true, "body": true, "header": true, "cookie": true}

// pathOf splits a huma location into path segments: names, and numbers for array positions.
func pathOf(location string) []any {
	path := []any{}
	for i, part := range strings.Split(location, ".") {
		if i == 0 && inputLocations[part] {
			continue
		}
		name, rest, _ := strings.Cut(part, "[")
		if name != "" {
			path = append(path, name)
		}
		for rest != "" {
			index, tail, _ := strings.Cut(rest, "]")
			if n, err := strconv.Atoi(index); err == nil {
				path = append(path, n)
			} else {
				path = append(path, index)
			}
			_, rest, _ = strings.Cut(tail, "[")
		}
	}
	return path
}
