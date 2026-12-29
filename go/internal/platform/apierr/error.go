package apierr

import (
	"fmt"
	"reflect"
)

// Error is the domain error: a code of the catalogue, a message and the typed data of the code.
// Services and repos return it (wrapped with %w if they like); the transport layer finds it with
// errors.As and answers with the status of the code. Only a code the operation declared reaches
// the client as a defined error; any other becomes a logged 500.
type Error struct {
	Code    Code
	Message string
	Data    any
}

// Error implements error.
func (e *Error) Error() string { return fmt.Sprintf("%s: %s", e.Code, e.Message) }

// New returns the error of a code that carries no data. An empty message takes the default one
// of the catalogue. It panics for a code that needs data (use Of) or is unknown: the bug shows
// in the first request that hits it.
func New(code Code, message string) *Error {
	s, ok := lookup(code)
	if !ok {
		panic(fmt.Sprintf("apierr: unknown code %q", code))
	}
	if s.data != nil {
		panic(fmt.Sprintf("apierr: code %s carries %s: use Of", code, s.data))
	}
	return build(code, message, nil)
}

// Of returns the error of a code that carries data. D must be the data type of the code in the
// catalogue; otherwise it panics, like New.
func Of[D any](code Code, message string, data D) *Error {
	s, ok := lookup(code)
	if !ok {
		panic(fmt.Sprintf("apierr: unknown code %q", code))
	}
	if s.data != reflect.TypeFor[D]() {
		panic(fmt.Sprintf("apierr: code %s carries %v, got %T", code, s.data, data))
	}
	return build(code, message, data)
}

func build(code Code, message string, data any) *Error {
	if message == "" {
		message = DefaultMessage(code)
	}
	return &Error{Code: code, Message: message, Data: data}
}

// NewUnauthorized is the error of a request with no valid credential.
func NewUnauthorized() *Error { return New(Unauthorized, "") }

// NewForbidden is the error of a caller that may not do this; message may be empty.
func NewForbidden(message string) *Error { return New(Forbidden, message) }

// NewNotFound is the error of a thing that does not exist or is in another tenant.
func NewNotFound(message string) *Error { return New(NotFound, message) }

// NewConflict is the error of a request that clashes with the current state.
func NewConflict(message string) *Error { return New(Conflict, message) }

// NewValidation is the error of input that failed validation.
func NewValidation(issues []ValidationIssue) *Error {
	if issues == nil {
		issues = []ValidationIssue{}
	}
	return Of(Validation, "", ValidationData{Issues: issues})
}

// NewInvalid is the error of input that failed one check, on path.
func NewInvalid(message string, path ...any) *Error {
	return NewValidation([]ValidationIssue{{Path: path, Message: message}})
}

// NewLimitExceeded is the error of a plan limit that is reached.
func NewLimitExceeded(limit string, maxValue float64) *Error {
	return Of(LimitExceeded, "", LimitData{Code: "limit_reached", Limit: limit, Max: maxValue})
}
