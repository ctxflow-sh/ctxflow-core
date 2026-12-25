// Package notifications is the notification centre: the conditions computed when they are read, the stored events and
// what each user did with them.
package notifications

import (
	"cmp"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"golang.org/x/text/language"
	"golang.org/x/text/message"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/apierr"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/slicesx"
)

// Type says whether a notification is a state computed now or something that happened.
type Type string

// The types.
const (
	TypeCondition Type = "condition"
	TypeEvent     Type = "event"
)

// Severity is how much a notification matters.
type Severity string

// The severities.
const (
	SeverityInfo     Severity = "info"
	SeverityWarning  Severity = "warning"
	SeverityCritical Severity = "critical"
)

// severityRank orders the severities, the most serious first.
var severityRank = map[Severity]int{SeverityCritical: 0, SeverityWarning: 1, SeverityInfo: 2}

// The kinds of notification.
const (
	KindQuotaWarn          = "quota.warn"
	KindQuotaOver          = "quota.over"
	KindQuotaCap           = "quota.cap"
	KindQuotaOverage       = "quota.overage"
	KindLicenseSubEnd      = "license.sub_end"
	KindLicenseGrace       = "license.grace"
	KindLicenseExpired     = "license.expired"
	KindRebuildPending     = "rebuild.pending"
	KindEmailUnverified    = "email.unverified"
	KindLedgerVerifyFailed = "ledger.verify_failed"
	KindVersionSecurity    = "version.security"
	KindVersionAdvisory    = "version.advisory"
	KindVersionUnsupported = "version.unsupported"
	KindVersionOutdated    = "version.outdated"
)

// kindSpec is what the catalogue says about a kind.
type kindSpec struct {
	Type     Type
	Severity Severity
	// Blocking notifications cannot be archived or deleted, and show in the banner slot.
	Blocking bool
}

// catalogue is every kind a notification can be.
var catalogue = map[string]kindSpec{
	KindQuotaWarn:          {Type: TypeCondition, Severity: SeverityInfo},
	KindQuotaOver:          {Type: TypeCondition, Severity: SeverityWarning},
	KindQuotaCap:           {Type: TypeCondition, Severity: SeverityCritical, Blocking: true},
	KindQuotaOverage:       {Type: TypeCondition, Severity: SeverityInfo},
	KindLicenseSubEnd:      {Type: TypeCondition, Severity: SeverityWarning},
	KindLicenseGrace:       {Type: TypeCondition, Severity: SeverityWarning},
	KindLicenseExpired:     {Type: TypeCondition, Severity: SeverityCritical, Blocking: true},
	KindRebuildPending:     {Type: TypeCondition, Severity: SeverityWarning},
	KindEmailUnverified:    {Type: TypeCondition, Severity: SeverityWarning},
	KindLedgerVerifyFailed: {Type: TypeEvent, Severity: SeverityCritical},
	KindVersionSecurity:    {Type: TypeCondition, Severity: SeverityCritical, Blocking: true},
	KindVersionAdvisory:    {Type: TypeCondition, Severity: SeverityWarning},
	KindVersionUnsupported: {Type: TypeCondition, Severity: SeverityWarning},
	KindVersionOutdated:    {Type: TypeCondition, Severity: SeverityInfo},
}

// bannerPriority orders the blocking kinds: the first one that is true takes the banner slot.
var bannerPriority = []string{KindVersionSecurity, KindLicenseExpired, KindQuotaCap}

// How long an event lives after it last happened, in days, and how long after it is resolved.
const (
	eventDays    = 30
	criticalDays = 90
	resolvedDays = 7
)

// dayLayout is how a date reads in the text of a notification.
const dayLayout = "2 January 2006"

func ttlDays(s Severity) int32 {
	if s == SeverityCritical {
		return criticalDays
	}
	return eventDays
}

// Scope is what a notification is about. With a UserID only that user sees it.
type Scope struct {
	TenantID      string
	ProjectID     string
	EnvironmentID string
	UserID        string
}

// Name is the widest thing the scope names: "environment", "organization", "user" or "instance".
func (s Scope) Name() string {
	switch {
	case s.EnvironmentID != "":
		return "environment"
	case s.TenantID != "":
		return "organization"
	case s.UserID != "":
		return "user"
	}
	return "instance"
}

// Action is a button of a notification.
type Action struct {
	Label string
	// Href is a path of the web app or an https URL.
	Href string
}

// actionsOf is the list of one action that a label and a link make, empty when either is missing.
func actionsOf(label, href string) []Action {
	if label == "" || href == "" {
		return []Action{}
	}
	return []Action{{Label: label, Href: href}}
}

// Notification is one item of the centre, as one user sees it.
type Notification struct {
	// ID is the key of a condition or the id of an event.
	ID          string
	Kind        string
	Type        Type
	Severity    Severity
	Blocking    bool
	Scope       Scope
	Title       string
	Body        string
	Actions     []Action
	Occurrences int
	CreatedAt   time.Time
	LastAt      time.Time
	// ExpiresAt is nil for every condition.
	ExpiresAt *time.Time
	Read      bool
	Archived  bool
}

const (
	conditionRef = "c."
	eventRef     = "e."
)

// Ref is the opaque name of the notification in the API.
func (n Notification) Ref() string {
	if n.Type == TypeCondition {
		return conditionRef + base64.RawURLEncoding.EncodeToString([]byte(n.ID))
	}
	return eventRef + n.ID
}

// parseRef reads a ref: the id of an event, or the key of a condition. ok is false for any other text.
func parseRef(ref string) (id string, kind Type, ok bool) {
	if rest, found := strings.CutPrefix(ref, eventRef); found {
		return rest, TypeEvent, isEventID(rest)
	}
	rest, found := strings.CutPrefix(ref, conditionRef)
	key, err := base64.RawURLEncoding.DecodeString(rest)
	return string(key), TypeCondition, found && err == nil
}

func isEventID(id string) bool {
	parsed, err := uuid.Parse(id)
	return err == nil && parsed.String() == id
}

// position is the last event of a page.
type position struct {
	At time.Time `json:"a"`
	ID string    `json:"i"`
}

func encodeCursor(n Notification) string {
	raw, err := json.Marshal(position{At: n.LastAt, ID: n.ID})
	if err != nil {
		return "" // unreachable: a time of the database and a string
	}
	return base64.RawURLEncoding.EncodeToString(raw)
}

// decodeCursor reads a cursor; "" is the start of the list.
func decodeCursor(cursor string) (position, error) {
	var p position
	if cursor == "" {
		return p, nil
	}
	raw, err := base64.RawURLEncoding.DecodeString(cursor)
	if err != nil || json.Unmarshal(raw, &p) != nil || !isEventID(p.ID) || p.At.IsZero() {
		return position{}, apierr.NewValidation([]apierr.ValidationIssue{{Message: "invalid cursor", Path: []any{"cursor"}}})
	}
	return p, nil
}

// compareEvents orders events by the last time they happened, newest first, then by id.
func compareEvents(a, b Notification) int {
	return cmp.Or(b.LastAt.Compare(a.LastAt), cmp.Compare(a.ID, b.ID))
}

// compareConditions orders conditions by severity, then kind.
func compareConditions(a, b Notification) int {
	return cmp.Or(cmp.Compare(severityRank[a.Severity], severityRank[b.Severity]), cmp.Compare(a.Kind, b.Kind))
}

// banner is the blocking notification with the highest priority, nil when there is none, and how many others block.
func banner(conditions []Notification) (first *Notification, more int) {
	blocking := slicesx.Filter(conditions, func(n Notification) bool { return n.Blocking })
	if len(blocking) == 0 {
		return nil, 0
	}
	slices.SortStableFunc(blocking, func(a, b Notification) int {
		return cmp.Compare(slices.Index(bannerPriority, a.Kind), slices.Index(bannerPriority, b.Kind))
	})
	return &blocking[0], len(blocking) - 1
}

// licenseFacts is what the license conditions are built from: the status of the license, times in epoch seconds.
type licenseFacts struct {
	// State is the state of the license: "active", "grace", "expired" or "unlicensed".
	State         string
	SubEndWarning bool
	// Pasted is true for a pasted certificate, which never renews online.
	Pasted      bool
	Exp, SubEnd *int64
	// Grace is how long after Exp paid features stay on; Warning how long before SubEnd the warning starts.
	Grace, Warning int64
}

// licenseNotification is the notification of the license of the instance, at most one. Its key holds the date it is
// about, so a new date is a new notification.
func licenseNotification(f licenseFacts) (Notification, bool) {
	day := func(at int64) string { return time.Unix(at, 0).UTC().Format(dayLayout) }
	var kind, title, body string
	var date, since int64
	switch {
	case f.State == "active" && f.SubEndWarning && f.SubEnd != nil:
		kind, date, since = KindLicenseSubEnd, *f.SubEnd, *f.SubEnd-f.Warning
		title, body = "Your paid period ends on "+day(date), "An active subscription renews by itself. If you cancelled it, paid features stop after the grace period."
		if f.Pasted && f.Exp != nil {
			title, body = "Your certificate ends on "+day(*f.Exp), "Paid features stop after the grace period. Paste the new certificate from the email, or get it on the license page of the ctxflow hub."
		}
	case f.State == "grace" && f.Exp != nil:
		kind, date, since = KindLicenseGrace, *f.Exp, *f.Exp
		title, body = "License not renewed", "Paid features stop on "+day(date+f.Grace)+". Check the connection, or paste a new certificate on the License page."
	case f.State == "expired" && f.Exp != nil:
		kind, date, since = KindLicenseExpired, *f.Exp, *f.Exp+f.Grace
		title, body = "License expired", "Paid features are off since "+day(since)+". Your data and ingest are not affected."
	default:
		return Notification{}, false
	}
	n := condition(kind, kind+":"+strconv.FormatInt(date, 10), Scope{}, time.Unix(since, 0).UTC())
	n.Title, n.Body, n.Actions = title, body, actionsOf("View license", "/license")
	return n, true
}

// rebuildNotification is the notification of the chains that wait to be rebuilt, one at a time. Its key is the
// projection version they are rebuilt to, so a later rebuild is a new notification. In manual upgrade mode nothing
// rebuilds by itself, and the text says which command does.
func rebuildNotification(version string, pending int, capped, manual bool, now time.Time) (Notification, bool) {
	if pending <= 0 {
		return Notification{}, false
	}
	count, noun := message.NewPrinter(language.English).Sprintf("%d", pending), "environments"
	switch {
	case capped:
		count += "+"
	case pending == 1:
		noun = "environment"
	}
	n := condition(KindRebuildPending, KindRebuildPending+":"+version, Scope{}, now)
	n.Title = "Data rebuild pending"
	n.Body = "The data of " + count + " " + noun + " must be rebuilt after an upgrade. " +
		"Views can show incomplete or older-format data until the rebuild finishes. " + rebuildAdvice(manual)
	return n, true
}

// rebuildAdvice says who finishes a pending rebuild.
func rebuildAdvice(manual bool) string {
	if manual {
		return "Run ctxflow span rebuild to finish it."
	}
	return "It runs in the background."
}

// emailNotification tells a user that their email is not verified. Its key holds the address (hashed: the key goes into
// the ref, which shows in URLs), so another address is a new notification.
func emailNotification(userID, email string, now time.Time) Notification {
	address := sha256.Sum256([]byte(email))
	key := KindEmailUnverified + ":" + userID + ":" + hex.EncodeToString(address[:])
	n := condition(KindEmailUnverified, key, Scope{UserID: userID}, now)
	n.Title, n.Body = "Verify your email", "Confirm your email: we sent a link to "+email+"."
	return n
}

// verificationFailedText is the body of a failed verification of a chain.
func verificationFailedText(project, environment string, seq int64, reason string) string {
	return message.NewPrinter(language.English).Sprintf("%s / %s: event %d, %s.", project, environment, seq, reason)
}

// quotaUsage is the month usage of an organization against its limits.
type quotaUsage struct {
	Spans   int64
	Quota   *int64
	HardCap *int64
	WarnAt  *int64
	Metered bool
	// ResetsAt is the start of the next UTC month.
	ResetsAt time.Time
}

// quotaKind is the state of the quota, "" for none.
func quotaKind(u quotaUsage) string {
	switch {
	case u.Quota == nil:
		return ""
	case u.Metered:
		if u.Spans > *u.Quota {
			return KindQuotaOverage
		}
		return ""
	case u.HardCap != nil && u.Spans >= *u.HardCap:
		return KindQuotaCap
	case u.Spans > *u.Quota:
		return KindQuotaOver
	case u.WarnAt != nil && u.Spans >= *u.WarnAt:
		return KindQuotaWarn
	}
	return ""
}

// quotaText is the title and the body of a state of the quota.
func quotaText(kind string, u quotaUsage) (title, body string) {
	number := message.NewPrinter(language.English)
	count := func(n int64) string { return number.Sprintf("%d", n) }
	reset := u.ResetsAt.UTC().Format(dayLayout)
	refusal := ""
	if u.HardCap != nil {
		refusal = fmt.Sprintf(" At %s spans new data is refused until %s.", count(*u.HardCap), reset)
	}
	switch kind {
	case KindQuotaCap:
		return "Span limit reached", fmt.Sprintf("%s of %s spans used. New data is refused until %s.",
			count(u.Spans), count(*u.HardCap), reset)
	case KindQuotaOverage:
		return "Over the included volume", fmt.Sprintf("%s spans over the %s included this month are billed as overage. Ingest keeps running.",
			count(u.Spans-*u.Quota), count(*u.Quota))
	case KindQuotaOver:
		return "Over the span quota", fmt.Sprintf("%s of %s spans used this month. Data is still stored.",
			count(u.Spans), count(*u.Quota)) + refusal
	}
	return "Close to the span quota", fmt.Sprintf("%s of %s spans used this month. The quota resets on %s.",
		count(u.Spans), count(*u.Quota), reset) + refusal
}

// quotaNotification is the notification of the quota of an organization, at most one: its key is the organization and
// the month, so the next month is a new notification.
func quotaNotification(tenantID string, u quotaUsage) (Notification, bool) {
	kind := quotaKind(u)
	if kind == "" {
		return Notification{}, false
	}
	start := u.ResetsAt.UTC().AddDate(0, -1, 0)
	title, body := quotaText(kind, u)
	n := condition(kind, kind+":"+tenantID+":"+start.Format("2006-01"), Scope{TenantID: tenantID}, start)
	n.Title, n.Body, n.Actions = title, body, actionsOf("View plan", "/license")
	return n, true
}

// condition is a condition of kind that is true since since.
func condition(kind, key string, scope Scope, since time.Time) Notification {
	spec := catalogue[kind]
	return Notification{
		ID: key, Kind: kind, Type: spec.Type, Severity: spec.Severity, Blocking: spec.Blocking, Scope: scope,
		Actions: []Action{}, Occurrences: 1, CreatedAt: since, LastAt: since,
	}
}
