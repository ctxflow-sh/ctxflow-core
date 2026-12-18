package apierr

// The data payloads of the codes that carry one. The enum and nullable tags feed the OpenAPI
// document; the JSON names are the wire names of the TypeScript contract.

// ValidationIssue is one failed field of a VALIDATION error, in the form a client shows next to it.
type ValidationIssue struct {
	// Path is field names (strings) and array positions (numbers), outermost first.
	Path    []any  `json:"path"`
	Message string `json:"message"`
}

// ValidationData is the data of VALIDATION.
type ValidationData struct {
	Issues []ValidationIssue `json:"issues" nullable:"false"`
}

// SortWindowData is the data of SORT_WINDOW_TOO_LONG.
type SortWindowData struct {
	Code string `json:"code" enum:"sort_window_too_long"`
}

// LimitData is the data of LIMIT_EXCEEDED: Limit is the name of the plan limit.
type LimitData struct {
	Code  string  `json:"code" enum:"limit_reached"`
	Limit string  `json:"limit"`
	Max   float64 `json:"max"`
}

// FeatureData is the data of LICENSE_REQUIRED.
type FeatureData struct {
	Code    string `json:"code" enum:"feature_not_licensed"`
	Feature string `json:"feature"`
}

// LicenseReasonData is the data of the LICENSE_* failures: Reason is a stable code.
type LicenseReasonData struct {
	Reason string `json:"reason" enum:"invalid_credential,max_instances,license_cancelled,unreachable,bad_grant,older_cert,busy,lease_lost,not_activated,not_found,replace_required,malformed,too_many_signatures,duplicate_signature,payload_values,bad_signature,missing_signature,unknown_version,invalid_payload,iat_after_exp,wrong_instance,wrong_scope,wrong_org,unknown_org,not_initialized"`
}

// SignupClosedData is the data of SIGNUP_CLOSED.
type SignupClosedData struct {
	Code string `json:"code" enum:"signup_closed"`
}

// NotInstanceAdminData is the data of NOT_INSTANCE_ADMIN.
type NotInstanceAdminData struct {
	Code string `json:"code" enum:"not_instance_admin"`
}

// AlreadySetUpData is the data of ALREADY_SET_UP.
type AlreadySetUpData struct {
	Code string `json:"code" enum:"already_set_up"`
}

// DegradedData is the data of DEGRADED: the health report of an instance whose database is down.
type DegradedData struct {
	Status  string `json:"status" enum:"degraded"`
	DB      string `json:"db" enum:"unreachable"`
	Semconv string `json:"semconv"`
}

// IngestHealthData is the data of INGEST_STALE: ages and booleans only, never tenant data.
type IngestHealthData struct {
	Status          string   `json:"status" enum:"off,empty,fresh,stale"`
	Stale           bool     `json:"stale"`
	AgeSeconds      *int64   `json:"ageSeconds" minimum:"0" nullable:"true"`
	StaleAfterHours *float64 `json:"staleAfterHours" exclusiveMinimum:"0" nullable:"true"`
}
