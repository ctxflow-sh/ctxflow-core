// Package domainerr holds the one error of the domain layers (services and repos), as DomainError does in the
// TypeScript core. It is keyed by a code of the error catalogue and knows nothing about HTTP: the transport maps
// the code to a status once.
package domainerr

import "errors"

// Code is a code of the error catalogue of the API contract.
type Code string

// Codes used by the data layer. The rest of the catalogue arrives with the contract layer.
const (
	// CodeNotFound means the thing does not exist, or exists in another tenant (the two are never told apart).
	CodeNotFound Code = "NOT_FOUND"
	// CodeConflict means the request clashes with the current state (a name in use, a stale version).
	CodeConflict Code = "CONFLICT"
)

// Error is a refusal of a use case or a query, identified by a catalogue code.
type Error struct {
	Code    Code
	Message string
}

// Error implements the error interface.
func (e *Error) Error() string {
	if e.Message == "" {
		return string(e.Code)
	}
	return string(e.Code) + ": " + e.Message
}

// New returns an Error with the given code and message.
func New(code Code, message string) *Error {
	return &Error{Code: code, Message: message}
}

// NotFound is the error for a thing that does not exist or is not visible to the caller.
func NotFound(message string) *Error { return New(CodeNotFound, message) }

// Conflict is the error for a request that clashes with the current state.
func Conflict(message string) *Error { return New(CodeConflict, message) }

// As returns the Error inside err (at any depth of the wrap chain), or false when there is none.
func As(err error) (*Error, bool) {
	var e *Error
	if errors.As(err, &e) {
		return e, true
	}
	return nil, false
}

// Is reports whether err carries an Error with the given code.
func Is(err error, code Code) bool {
	e, ok := As(err)
	return ok && e.Code == code
}
