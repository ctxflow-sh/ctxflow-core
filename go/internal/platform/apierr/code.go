// Package apierr is the error catalogue of the API and the domain error that services return.
//
// It mirrors shared/contract/errors.ts: every code has an HTTP status, a default message and,
// for some, a typed data payload. The domain does not know HTTP: the transport layer
// (internal/platform/api) maps an *Error to the wire envelope.
package apierr

import (
	"net/http"
	"reflect"
	"sort"
)

// Code is the stable name of an error of the catalogue. Clients may switch on it.
type Code string

// The codes a procedure may declare (the catalogue of the contract).
const (
	Unauthorized             Code = "UNAUTHORIZED"
	Forbidden                Code = "FORBIDDEN"
	NoActiveOrganization     Code = "NO_ACTIVE_ORGANIZATION"
	NotFound                 Code = "NOT_FOUND"
	Conflict                 Code = "CONFLICT"
	Validation               Code = "VALIDATION"
	SortWindowTooLong        Code = "SORT_WINDOW_TOO_LONG"
	LimitExceeded            Code = "LIMIT_EXCEEDED"
	LicenseRequired          Code = "LICENSE_REQUIRED"
	LicenseRejected          Code = "LICENSE_REJECTED"
	LicenseConflict          Code = "LICENSE_CONFLICT"
	LicenseCancelled         Code = "LICENSE_CANCELLED"
	LicenseServerUnreachable Code = "LICENSE_SERVER_UNREACHABLE"
	LicenseNotFound          Code = "LICENSE_NOT_FOUND"
	SignupClosed             Code = "SIGNUP_CLOSED"
	NotInstanceAdmin         Code = "NOT_INSTANCE_ADMIN"
	AlreadySetUp             Code = "ALREADY_SET_UP"
	RateLimited              Code = "RATE_LIMITED"
	PayloadTooLarge          Code = "PAYLOAD_TOO_LARGE"
	Gone                     Code = "GONE"
	Degraded                 Code = "DEGRADED"
	IngestStale              Code = "INGEST_STALE"
	Unavailable              Code = "UNAVAILABLE"
)

// Codes the transport answers on its own for a failure the contract does not declare. A handler
// cannot declare them; on the wire they always have defined=false.
const (
	BadRequest           Code = "BAD_REQUEST"
	MethodNotAllowed     Code = "METHOD_NOT_ALLOWED"
	RequestTimeout       Code = "REQUEST_TIMEOUT"
	UnsupportedMediaType Code = "UNSUPPORTED_MEDIA_TYPE"
	Internal             Code = "INTERNAL_SERVER_ERROR"
)

type spec struct {
	status  int
	message string
	data    reflect.Type // nil when the code carries no data
}

func typeOf[T any]() reflect.Type { return reflect.TypeFor[T]() }

var catalogue = map[Code]spec{
	Unauthorized:             {http.StatusUnauthorized, "Unauthorized", nil},
	Forbidden:                {http.StatusForbidden, "Forbidden", nil},
	NoActiveOrganization:     {http.StatusConflict, "No active organization", nil},
	NotFound:                 {http.StatusNotFound, "Not found", nil},
	Conflict:                 {http.StatusConflict, "Conflict", nil},
	Validation:               {http.StatusBadRequest, "Input validation failed", typeOf[ValidationData]()},
	SortWindowTooLong:        {http.StatusBadRequest, "This sort needs a window of at most 1 day", typeOf[SortWindowData]()},
	LimitExceeded:            {http.StatusConflict, "Limit reached", typeOf[LimitData]()},
	LicenseRequired:          {http.StatusForbidden, "Feature not licensed", typeOf[FeatureData]()},
	LicenseRejected:          {http.StatusBadRequest, "License request failed", typeOf[LicenseReasonData]()},
	LicenseConflict:          {http.StatusConflict, "License request failed", typeOf[LicenseReasonData]()},
	LicenseCancelled:         {http.StatusGone, "License request failed", typeOf[LicenseReasonData]()},
	LicenseServerUnreachable: {http.StatusBadGateway, "License request failed", typeOf[LicenseReasonData]()},
	LicenseNotFound:          {http.StatusNotFound, "License request failed", typeOf[LicenseReasonData]()},
	SignupClosed:             {http.StatusForbidden, "Sign-up is closed on this instance.", typeOf[SignupClosedData]()},
	NotInstanceAdmin:         {http.StatusForbidden, "This email is not listed as an instance administrator.", typeOf[NotInstanceAdminData]()},
	AlreadySetUp:             {http.StatusConflict, "This instance is already set up.", typeOf[AlreadySetUpData]()},
	RateLimited:              {http.StatusTooManyRequests, "Too many requests", nil},
	PayloadTooLarge:          {http.StatusRequestEntityTooLarge, "Payload too large", nil},
	Gone:                     {http.StatusGone, "Gone", nil},
	Degraded:                 {http.StatusServiceUnavailable, "Database unreachable", typeOf[DegradedData]()},
	IngestStale:              {http.StatusServiceUnavailable, "Ingestion is stale", typeOf[IngestHealthData]()},
	Unavailable:              {http.StatusServiceUnavailable, "Service unavailable", nil},
}

// transport lists the codes of failures that are not declared. PAYLOAD_TOO_LARGE, NOT_FOUND and
// the like are in the catalogue and are used undeclared too.
var transport = map[Code]spec{
	BadRequest:           {http.StatusBadRequest, "Bad request", nil},
	MethodNotAllowed:     {http.StatusMethodNotAllowed, "Method not allowed", nil},
	RequestTimeout:       {http.StatusRequestTimeout, "Request timeout", nil},
	UnsupportedMediaType: {http.StatusUnsupportedMediaType, "Unsupported media type", nil},
	Internal:             {http.StatusInternalServerError, "Internal server error", nil},
}

func lookup(c Code) (spec, bool) {
	if s, ok := catalogue[c]; ok {
		return s, true
	}
	s, ok := transport[c]
	return s, ok
}

// Declarable reports whether a procedure may declare c.
func Declarable(c Code) bool {
	_, ok := catalogue[c]
	return ok
}

// Status is the HTTP status of c. An unknown code is a 500.
func Status(c Code) int {
	if s, ok := lookup(c); ok {
		return s.status
	}
	return http.StatusInternalServerError
}

// DefaultMessage is the message c carries when the caller gives none.
func DefaultMessage(c Code) string {
	s, _ := lookup(c)
	return s.message
}

// DataType is the type of the data payload of c, or nil when c carries none. A value of this
// type is the zero value to document the schema from.
func DataType(c Code) reflect.Type {
	s, _ := lookup(c)
	return s.data
}

// All lists the codes of the catalogue in alphabetical order.
func All() []Code {
	out := make([]Code, 0, len(catalogue))
	for c := range catalogue {
		out = append(out, c)
	}
	sort.Slice(out, func(i, j int) bool { return out[i] < out[j] })
	return out
}
