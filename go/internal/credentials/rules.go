package credentials

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"
	"unicode/utf16"
)

// Kind is the kind of a credential, as the config_id of the apikey table holds it.
type Kind string

// The kinds of credential.
const (
	KindService  Kind = "service"
	KindPersonal Kind = "personal"
)

// Prefixes are the public prefix of the secret of each kind.
var prefixes = map[Kind]string{KindService: "ctxs_", KindPersonal: "ctxp_"}

const (
	// DefaultServiceMaxDays is the longest life of a service key when the instance does not set another; also
	// the expiry of a key created without one.
	DefaultServiceMaxDays = 90
	// ServiceMaxDaysLimit is the largest expiry, in days, any service key can have.
	ServiceMaxDaysLimit = 36_500
	// PersonalMaxDays is the longest life of a personal token, in days.
	PersonalMaxDays = 365
	// NameMaxLength is the longest name of a credential, in UTF-16 units like the TypeScript contract counts.
	NameMaxLength = 80
)

// roleRank orders the roles in ascending privilege.
var roleRank = map[string]int{"viewer": 0, "member": 1, "admin": 2, "owner": 3}

// CeilingAllows reports whether a creator with role may hand out a key with the requested role: nobody gives more
// than they hold.
func CeilingAllows(creator, requested string) bool {
	c, ok := roleRank[creator]
	r, ok2 := roleRank[requested]
	return ok && ok2 && r <= c
}

// ParseServiceMaxDays reads CTXFLOW_SERVICE_KEY_MAX_DAYS: empty means the default. Any other value must be a whole
// number of days from 1 to ServiceMaxDaysLimit: a mistyped policy must not silently become a different maximum.
func ParseServiceMaxDays(raw string) (int, error) {
	text := strings.TrimSpace(raw)
	if text == "" {
		return DefaultServiceMaxDays, nil
	}
	days, err := strconv.Atoi(text)
	if err != nil || days < 1 || days > ServiceMaxDaysLimit {
		return 0, fmt.Errorf("CTXFLOW_SERVICE_KEY_MAX_DAYS must be a whole number of days from 1 to %d, or empty for the default of %d (got %q)",
			ServiceMaxDaysLimit, DefaultServiceMaxDays, text)
	}
	return days, nil
}

// ResolveExpiryDays returns the days a credential lives; no credential is without expiry. A personal token must
// expire in 1..PersonalMaxDays days; a service key in 1..maxServiceDays, and without a request it gets
// maxServiceDays. A non-empty message says why the request is refused (it belongs to expiresInDays).
func ResolveExpiryDays(kind Kind, requested *int, maxServiceDays int) (int, string) {
	limit := maxServiceDays
	if kind == KindPersonal {
		limit = PersonalMaxDays
	}
	switch {
	case requested == nil && kind == KindPersonal:
		return 0, "An expiry is required"
	case requested == nil:
		return limit, ""
	case *requested < 1:
		return 0, "The expiry must be a whole number of days, at least 1"
	case *requested > limit:
		return 0, fmt.Sprintf("The expiry cannot exceed %d days", limit)
	}
	return *requested, ""
}

// ServiceMetadata is what the metadata of a service key says.
type ServiceMetadata struct {
	Role      string `json:"role"`
	ProjectID string `json:"projectId,omitempty"`
	CreatedBy string `json:"createdBy,omitempty"`
}

// PersonalMetadata is what the metadata of a personal token says.
type PersonalMetadata struct {
	OrganizationID string `json:"organizationId"`
}

// MetadataJSON is the metadata text the api-key plugin stores: JSON.stringify of the object.
func MetadataJSON(v any) (string, error) {
	b, err := json.Marshal(v)
	if err != nil {
		return "", fmt.Errorf("encode metadata: %w", err)
	}
	return string(b), nil
}

// decodeMetadata reads the metadata text into v. The plugin stores JSON text, and a legacy row may hold it
// stringified twice.
func decodeMetadata(raw *string, v any) error {
	if raw == nil {
		return fmt.Errorf("credential has no metadata")
	}
	var text string
	if json.Unmarshal([]byte(*raw), &text) == nil {
		raw = &text
	}
	dec := json.NewDecoder(strings.NewReader(*raw))
	if err := dec.Decode(v); err != nil {
		return fmt.Errorf("credential metadata: %w", err)
	}
	return nil
}

// ParseServiceMetadata reads and checks the metadata of a service key.
func ParseServiceMetadata(raw *string) (ServiceMetadata, error) {
	var m ServiceMetadata
	if err := decodeMetadata(raw, &m); err != nil {
		return m, err
	}
	if m.Role != "viewer" && m.Role != "member" && m.Role != "admin" {
		return m, fmt.Errorf("credential metadata: invalid role %q", m.Role)
	}
	return m, nil
}

// ParsePersonalMetadata reads and checks the metadata of a personal token.
func ParsePersonalMetadata(raw *string) (PersonalMetadata, error) {
	var m PersonalMetadata
	if err := decodeMetadata(raw, &m); err != nil {
		return m, err
	}
	if m.OrganizationID == "" {
		return m, fmt.Errorf("credential metadata: no organizationId")
	}
	return m, nil
}

// ISO formats a time like JavaScript's toISOString: UTC, milliseconds, a Z.
func ISO(t time.Time) string { return t.UTC().Format("2006-01-02T15:04:05.000Z") }

// ISOPtr is ISO for a nullable time.
func ISOPtr(t *time.Time) *string {
	if t == nil {
		return nil
	}
	s := ISO(*t)
	return &s
}

// ValidName trims a credential name and reports the problem with it, as the contract does (1 to 80 characters
// after trimming).
func ValidName(name string) (string, string) {
	name = strings.TrimSpace(name)
	switch n := len(utf16.Encode([]rune(name))); {
	case n < 1:
		return name, "Too small: expected string to have >=1 characters"
	case n > NameMaxLength:
		return name, "Too big: expected string to have <=80 characters"
	}
	return name, ""
}
