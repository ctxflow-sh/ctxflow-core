// Package apierr is the error catalogue of the API and the domain error that services return.
//
// The codes below are the one catalogue of the API (the OpenAPI document lists them): every code has an HTTP status, a default message and,
// for some, a typed data payload. The domain does not know HTTP: the transport layer
// (internal/platform/api) maps an *Error to the wire envelope.
package apierr

import (
	"net/http"
	"reflect"
	"slices"
	"strings"
)

// Code is the stable name of an error of the catalogue. Clients may switch on it.
type Code string

// The codes a procedure may declare (the catalogue of the API).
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
	// NoLocalAccount is the user with no password. Its name is forced by gosec G101 (a name or value with credential,
	// password or secret is flagged). The /auth wire routes (change-password) answer the same code as a 400; the
	// operations that declare it here answer 409.
	NoLocalAccount  Code = "CREDENTIAL_ACCOUNT_NOT_FOUND"
	RateLimited     Code = "RATE_LIMITED"
	PayloadTooLarge Code = "PAYLOAD_TOO_LARGE"
	Degraded        Code = "DEGRADED"
	IngestStale     Code = "INGEST_STALE"
	Unavailable     Code = "UNAVAILABLE"
	// The failures of the single sign-on configuration.
	SSODiscoveryFailed   Code = "SSO_DISCOVERY_FAILED"
	SSODomainNotAllowed  Code = "SSO_DOMAIN_NOT_ALLOWED"
	SSODomainTaken       Code = "SSO_DOMAIN_TAKEN"
	SSODomainNotVerified Code = "SSO_DOMAIN_NOT_VERIFIED"
	// SSONotAvailable is a sign-in that no organization can take with an identity provider.
	SSONotAvailable Code = "SSO_NOT_AVAILABLE"
	// A sign-in that is asked to come back to an address outside the app. The /auth wire routes answer the same codes.
	InvalidCallbackURL      Code = "INVALID_CALLBACK_URL"
	InvalidErrorCallbackURL Code = "INVALID_ERROR_CALLBACK_URL"
)

// Codes the transport answers on its own for a failure the API does not declare. A handler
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
	NoLocalAccount:           {http.StatusConflict, "This user has no password.", nil},
	RateLimited:              {http.StatusTooManyRequests, "Too many requests", nil},
	PayloadTooLarge:          {http.StatusRequestEntityTooLarge, "Payload too large", nil},
	Degraded:                 {http.StatusServiceUnavailable, "Database unreachable", typeOf[DegradedData]()},
	IngestStale:              {http.StatusServiceUnavailable, "Ingestion is stale", typeOf[IngestHealthData]()},
	Unavailable:              {http.StatusServiceUnavailable, "Service unavailable", nil},
	SSODiscoveryFailed: {
		http.StatusUnprocessableEntity,
		"Could not read the OpenID configuration of the issuer. Check that the issuer URL is right and reachable.", nil,
	},
	SSODomainNotAllowed:     {http.StatusUnprocessableEntity, "Enter a domain that your organization owns", nil},
	SSODomainTaken:          {http.StatusConflict, "Another organization has verified this domain", nil},
	SSODomainNotVerified:    {http.StatusConflict, "The DNS TXT record was not found. A new record can take some minutes.", nil},
	SSONotAvailable:         {http.StatusBadRequest, "Single sign-on is not set up for this email domain", nil},
	InvalidCallbackURL:      {http.StatusForbidden, "Invalid callbackURL", nil},
	InvalidErrorCallbackURL: {http.StatusForbidden, "Invalid errorCallbackURL", nil},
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

// Entry is one code of the catalogue as a client sees it.
type Entry struct {
	Code    Code
	Status  int
	Message string
	// Declarable is true for a code a procedure may declare, false for a transport code (always defined=false).
	Declarable bool
}

// Entries lists every code, the declarable ones and the transport ones, sorted by name. The web app gets a
// generated copy of it (shared/generated/error-codes.ts, written by tools/sharedgen).
func Entries() []Entry {
	var out []Entry
	for c, s := range catalogue {
		out = append(out, Entry{Code: c, Status: s.status, Message: s.message, Declarable: true})
	}
	for c, s := range transport {
		out = append(out, Entry{Code: c, Status: s.status, Message: s.message})
	}
	slices.SortFunc(out, func(a, b Entry) int { return strings.Compare(string(a.Code), string(b.Code)) })
	return out
}
