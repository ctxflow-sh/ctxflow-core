// Package license holds the license of the instance and the entitlements of the organizations: the signed
// certificates (an instance cert and an optional cert per organization), how the instance activates and renews
// its cert with the hub, and what a cert grants (plan, paid features, limits).
package license

import (
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/apierr"
)

// Times of the license, in seconds.
const (
	// GraceSeconds is how long a cert keeps its paid features after exp: 14 days.
	GraceSeconds = 14 * 24 * 60 * 60
	// SubEndWarningSeconds is how long before sub_end the subscription-end warning shows: 7 days.
	SubEndWarningSeconds = 7 * 24 * 60 * 60
	// RenewIntervalSeconds is the time between renewals of the cert: 7 days.
	RenewIntervalSeconds = 7 * 24 * 60 * 60
	// RenewRetrySeconds is the wait after a failed call to the hub before the next sync: 1 hour.
	RenewRetrySeconds = 60 * 60
	// ClockSkewWarningSeconds is the skew against the hub above which the instance warns: 5 minutes.
	ClockSkewWarningSeconds = 5 * 60
)

// State is the state of a license, computed from the cert times and the clock; it is never stored.
type State string

// The states.
const (
	Unlicensed State = "unlicensed"
	Active     State = "active"
	Grace      State = "grace"
	Expired    State = "expired"
)

// Scope is what a cert covers: the whole instance, or one organization.
type Scope string

// The scopes.
const (
	ScopeInstance Scope = "instance"
	ScopeOrg      Scope = "org"
)

// Payload is the signed payload of a cert (version 1). Unknown fields are ignored.
type Payload struct {
	LicenseID  string
	Scope      Scope
	InstanceID string
	// OrgID is set for an org cert.
	OrgID    string
	Plan     string
	Features []string
	// Limits is the value of each limit the cert sets: a positive integer, or nil for "no limit". A name that is
	// absent defers to the configuration.
	Limits map[string]*int64
	// Iat, Exp and SubEnd are epoch seconds: issued at, end of the lease (instance cert) or of the paid period
	// (org cert), and end of the subscription.
	Iat    int64
	Exp    int64
	SubEnd int64
}

// StateOf is the state of a license from its cert times and the clock, all in epoch seconds. maxSeenNow is the
// highest time this instance ever saw: the state uses max(now, maxSeenNow), so setting the clock back never
// lengthens a license. No cert is Unlicensed. The second result is true while the license is Active and sub_end is
// less than SubEndWarningSeconds away.
func StateOf(cert *Payload, now, maxSeenNow int64) (State, bool) {
	if cert == nil {
		return Unlicensed, false
	}
	effective := max(now, maxSeenNow)
	if effective < cert.Exp {
		return Active, cert.SubEnd-effective < SubEndWarningSeconds
	}
	if effective < cert.Exp+GraceSeconds {
		return Grace, false
	}
	return Expired, false
}

// InstanceRecord is what the rules read of the instance row.
type InstanceRecord struct {
	ID               string
	MaxSeenNow       int64
	LastAttemptAt    *time.Time
	ClockSkewSeconds *int32
	// DatabaseNow is the time of the database when the row was read. The database writes LastAttemptAt and the
	// renewal time of the cert, so their age is measured with it, never with the clock of the instance.
	DatabaseNow time.Time
}

// clockWriteSeconds is how far behind now the stored clock reading may be before the hot path writes it again.
const clockWriteSeconds = 3600

// ClockWriteDue says whether the stored clock reading is so old that the hot path raises it.
func ClockWriteDue(inst InstanceRecord, now int64) bool {
	return now-inst.MaxSeenNow >= clockWriteSeconds
}

// CertRecord is what the rules read of the stored instance cert.
type CertRecord struct {
	CertRaw       string
	RenewalToken  *string
	LastRenewedAt *time.Time
}

// Snapshot is what the database holds about the license: the instance row and the stored cert, if any.
type Snapshot struct {
	Instance InstanceRecord
	License  *CertRecord
}

// Status is the license status of the instance, as the license page shows it.
type Status struct {
	State      State
	InstanceID string
	Plan       *string
	Features   []string
	Exp        *int64
	SubEnd     *int64
	// SubEndWarning is true when the license is Active and sub_end is less than SubEndWarningSeconds away.
	SubEndWarning bool
	// LastRenewedAt is the epoch seconds of the last activation or renewal; nil for a pasted cert.
	LastRenewedAt *int64
	// ClockSkewSeconds is the hub time minus the local clock at the last grant; nil before any grant.
	ClockSkewSeconds   *int32
	ClockSkewWarning   bool
	KeyFromEnvironment bool
}

// StatusOf is the status of a snapshot whose cert was already verified (payload, or nil for none).
func StatusOf(snap Snapshot, payload *Payload, now int64, keyFromEnv bool) Status {
	state, warning := StateOf(payload, now, snap.Instance.MaxSeenNow)
	skew := snap.Instance.ClockSkewSeconds
	s := Status{
		State:              state,
		InstanceID:         snap.Instance.ID,
		Features:           []string{},
		SubEndWarning:      warning,
		ClockSkewSeconds:   skew,
		ClockSkewWarning:   skew != nil && abs(int64(*skew)) > ClockSkewWarningSeconds,
		KeyFromEnvironment: keyFromEnv,
	}
	if payload != nil {
		plan, exp, subEnd := payload.Plan, payload.Exp, payload.SubEnd
		s.Plan, s.Exp, s.SubEnd = &plan, &exp, &subEnd
		s.Features = append(s.Features, payload.Features...)
	}
	if snap.License != nil && snap.License.LastRenewedAt != nil {
		renewed := snap.License.LastRenewedAt.Unix()
		s.LastRenewedAt = &renewed
	}
	return s
}

func abs(n int64) int64 {
	if n < 0 {
		return -n
	}
	return n
}

// RetryGateClosed is true while the background sync should leave the hub alone after a failed call.
func RetryGateClosed(snap Snapshot) bool {
	last := snap.Instance.LastAttemptAt
	return last != nil && snap.Instance.DatabaseNow.Before(last.Add(RenewRetrySeconds*time.Second))
}

// renewedLately is true when the hub granted a cert less than RenewRetrySeconds ago. A cert that has ended all the
// same (the subscription ended) is not asked for again before that.
func renewedLately(snap Snapshot) bool {
	return snap.License != nil && snap.License.LastRenewedAt != nil &&
		snap.Instance.DatabaseNow.Before(snap.License.LastRenewedAt.Add(RenewRetrySeconds*time.Second))
}

// RenewalDue is true 7 days after the last renewal (database clock), or when the stored cert has ended and the hub did
// not just grant it. The end (exp) is compared with the current clock of the instance, not with the highest time it
// saw: after a clock that was once far ahead, that time would call every cert ended. False for a license the hub never
// renewed (a pasted cert).
func RenewalDue(snap Snapshot, payload *Payload, now time.Time) bool {
	if snap.License == nil || snap.License.LastRenewedAt == nil {
		return false
	}
	if payload != nil && payload.Exp <= now.Unix() && !renewedLately(snap) {
		return true
	}
	return !snap.Instance.DatabaseNow.Before(snap.License.LastRenewedAt.Add(RenewIntervalSeconds * time.Second))
}

// hasToken is true when the stored license has a renewal token.
func hasToken(snap Snapshot) bool {
	return snap.License != nil && snap.License.RenewalToken != nil
}

// SyncNeeded is true when the stored license needs a call to the hub: a renewal is due, or the
// environment key has no live cert and the hub did not just answer it with one.
func SyncNeeded(snap Snapshot, payload *Payload, keyFromEnv bool, now time.Time) bool {
	if hasToken(snap) && RenewalDue(snap, payload, now) {
		return true
	}
	if !keyFromEnv || renewedLately(snap) {
		return false
	}
	state := StatusOf(snap, payload, now.Unix(), keyFromEnv).State
	live := state == Active || state == Grace
	return !live || !hasToken(snap)
}

// Reason is the stable code a license failure carries in its data: a failed call to the hub, or a refused
// cert. Clients may switch on it.
type Reason string

// The reasons of a failed call to the hub.
const (
	// Unauthorized is a 401: key, activation token or renewal token not valid.
	Unauthorized Reason = "invalid_credential"
	// MaxInstances is a 409: every instance of the license is taken.
	MaxInstances Reason = "max_instances"
	// LicenseCancelled is a 410: the license was cancelled; the stored cert is kept.
	LicenseCancelled Reason = "license_cancelled"
	// Unreachable is no answer, a timeout or a server error.
	Unreachable Reason = "unreachable"
	// BadGrant is an answer that did not match the contract, or whose cert did not verify.
	BadGrant Reason = "bad_grant"
	// OlderCert is a grant older than the stored cert of the license.
	OlderCert Reason = "older_cert"
	// Busy is another node holding the lease on the hub calls.
	Busy Reason = "busy"
	// LeaseLost is the lease expiring before the cert was written.
	LeaseLost Reason = "lease_lost"
	// NotActivated is nothing to renew: the instance has no renewal token.
	NotActivated Reason = "not_activated"
	// NotFound is a 404: the hub has no license for this organization.
	NotFound Reason = "not_found"
	// ReplaceRequired is the instance already holding a license when the request did not confirm the replacement.
	ReplaceRequired Reason = "replace_required"
	// UnknownOrg is an org cert for an organization this instance does not have.
	UnknownOrg Reason = "unknown_org"
	// NotInitialized is a cert pushed before the instance has an id.
	NotInitialized Reason = "not_initialized"
)

// FailureError is the domain error of a license failure: the code of each reason (and so its HTTP status), with the
// stable data.reason the UI switches on. The message is "License request failed" for a call and "Certificate
// rejected" for a cert.
func FailureError(reason Reason, message string) *apierr.Error {
	data := apierr.LicenseReasonData{Reason: string(reason)}
	switch reason {
	case Unreachable, BadGrant:
		return apierr.Of(apierr.LicenseServerUnreachable, message, data)
	case LicenseCancelled:
		return apierr.Of(apierr.LicenseCancelled, message, data)
	case NotFound:
		return apierr.Of(apierr.LicenseNotFound, message, data)
	case MaxInstances, OlderCert, Busy, LeaseLost, NotActivated, ReplaceRequired:
		return apierr.Of(apierr.LicenseConflict, message, data)
	default:
		// The credential and the cert refusals (verify.go), unknown_org and not_initialized.
		return apierr.Of(apierr.LicenseRejected, message, data)
	}
}

// Messages of a failure.
const (
	callFailed   = "License request failed"
	certRejected = "Certificate rejected"
)
