package api

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"regexp"
	"strconv"
	"strings"

	"github.com/danielgtaylor/huma/v2"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/apierr"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/jsonx"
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
	out, err := jsonx.Marshal(v)
	if err != nil {
		return err
	}
	_, err = w.Write(out)
	return err
}

// writeEnvelope sends env as JSON.
func writeEnvelope(w http.ResponseWriter, env *envelope) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(env.Status)
	_ = marshalJSON(w, env) // the client is gone when this fails; nothing to do
}

// ErrorBody is an error that a wire operation writes itself.
type ErrorBody struct {
	Status  int
	Code    string // empty: the code of the status
	Message string
	Data    any
}

// WriteError answers with the error envelope as an undefined error ({defined: false, code, status, message, data?}).
// An empty code is the code of the status (a status with none is a 500).
func WriteError(w http.ResponseWriter, e ErrorBody) {
	code := apierr.Code(e.Code)
	if code == "" {
		if code = codeByStatus[e.Status]; code == "" {
			code = apierr.Internal
		}
	}
	w.Header().Set("Cache-Control", "private, no-store")
	writeEnvelope(w, &envelope{Defined: false, Code: code, Status: e.Status, Message: e.Message, Data: e.Data})
}

// Undefined is the error a handler returns to answer e as WriteError does: for a refusal that a wire route answers
// too, outside the catalogue of the operation.
func Undefined(e ErrorBody) error {
	return &envelope{Defined: false, Code: apierr.Code(e.Code), Status: e.Status, Message: e.Message, Data: e.Data}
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
	http.StatusRequestEntityTooLarge: apierr.PayloadTooLarge,
	http.StatusUnsupportedMediaType:  apierr.UnsupportedMediaType,
	http.StatusTooManyRequests:       apierr.RateLimited,
}

// newError is huma.NewError: every error huma raises itself (validation, parsing, body limits,
// content type) becomes the envelope. Validation is the contract's VALIDATION error, defined for
// every operation; anything else is undefined.
func newError(status int, msg string, errs ...error) huma.StatusError {
	return newErrorWithContext(nil, status, msg, errs...)
}

// newErrorWithContext is huma.NewErrorWithContext.
func newErrorWithContext(_ huma.Context, status int, msg string, errs ...error) huma.StatusError {
	for _, err := range errs {
		if env, ok := errors.AsType[*envelope](err); ok {
			return env
		}
	}
	switch {
	case status == http.StatusUnprocessableEntity:
		return validationOf(errs)
	case status >= http.StatusInternalServerError:
		return newEnvelope(apierr.Internal, undeclaredError, "", nil)
	}
	code, ok := codeByStatus[status]
	if !ok {
		code = apierr.BadRequest
	}
	if status == http.StatusRequestEntityTooLarge {
		msg = ""
	}
	return newEnvelope(code, undeclaredError, msg, nil)
}

// validationOf is the VALIDATION envelope of the errors huma raised for a request.
func validationOf(errs []error) *envelope {
	return newEnvelope(apierr.Validation, declaredError, "", apierr.ValidationData{Issues: issuesOf(errs)})
}

// issuesOf turns huma's error details into the issues of a VALIDATION error.
func issuesOf(errs []error) []apierr.ValidationIssue {
	issues := make([]apierr.ValidationIssue, 0, len(errs))
	for _, err := range errs {
		if d, ok := errors.AsType[*huma.ErrorDetail](err); ok {
			issues = append(issues, issueOf(d.Location, d.Message))
		}
	}
	return issues
}

var requiredProperty = regexp.MustCompile(`^expected required property (.+) to be present$`)

// issueOf builds one issue from a huma location ("query.limit", "body.items[0].name"). A missing
// required property is reported at the property, so a form can show it on its field.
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
