// Package auth checks the credentials of a request against the account tables: the session
// cookie, service keys and personal tokens. It implements the Authenticator of the contract layer
// and keeps every stored format, so existing sessions and rows stay valid. It also serves the account flows of /api/auth (sign in and out, magic link, password
// change, account delete, social sign-in) and the setup and join of the first accounts.
package auth

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"maps"
	"math"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/apierr"
)

// Role is a role of a member of an organization.
type Role string

// The roles, in descending privilege order.
const (
	RoleOwner  Role = "owner"
	RoleAdmin  Role = "admin"
	RoleMember Role = "member"
	RoleViewer Role = "viewer"
)

// Permissions is a set of actions per resource, e.g. {"project": {"read"}}: what a role must allow.
type Permissions map[string][]string

// statements is what a role allows: the actions per resource. A resource a role does not list is
// denied, as is a request with no action.
type statements map[string][]string

var (
	viewerStatements = statements{
		"organization": {},
		"member":       {},
		"invitation":   {},
		"project":      {"read"},
		"environment":  {"read"},
		"apiKey":       {"read"},
		"score":        {"read"},
		// A connection is read without its key.
		"llmConnection": {"read"},
		"evaluator":     {"read"},
		"modelPrice":    {"read"},
		"prompt":        {"read"},
		"alertRule":     {"read"},
		"sso":           {},
	}
	adminStatements = statements{
		"organization":  {"update"},
		"member":        {"create", "update", "delete"},
		"invitation":    {"create", "cancel"},
		"project":       {"create", "read", "update", "delete", "export", "erase"},
		"environment":   {"create", "read", "update", "delete"},
		"apiKey":        {"create", "read", "revoke"},
		"score":         {"read", "annotate", "configure"},
		"llmConnection": {"read", "configure"},
		"evaluator":     {"read", "run", "configure"},
		"modelPrice":    {"read", "configure"},
		"prompt":        {"read", "create", "publish"},
		"alertRule":     {"read", "silence", "configure"},
		"sso":           {"read", "configure"},
	}
	ownerStatements = withResource(adminStatements, "organization", "update", "delete")
	// A member reads everything, creates environments, manages API keys, annotates, runs evaluators, writes prompts
	// and silences alert rules.
	memberStatements = withResource(withResource(
		withResource(
			withResource(
				withResource(
					withResource(viewerStatements, "environment", "create", "read"),
					"apiKey", "create", "read", "revoke"),
				"score", "read", "annotate"),
			"evaluator", "read", "run"),
		"prompt", "read", "create"),
		"alertRule", "read", "silence")
)

// withResource returns a copy of s where resource allows actions.
func withResource(s statements, resource string, actions ...string) statements {
	out := make(statements, len(s))
	maps.Copy(out, s)
	out[resource] = actions
	return out
}

// roleStatements is the permission matrix of the organization roles. The web app gets a generated copy of it
// (shared/generated/access.ts, written by tools/sharedgen); the web app checks permissions with it.
var roleStatements = map[Role]statements{
	RoleOwner:  ownerStatements,
	RoleAdmin:  adminStatements,
	RoleMember: memberStatements,
	RoleViewer: viewerStatements,
}

// Roles lists the roles in descending privilege order.
func Roles() []Role { return []Role{RoleOwner, RoleAdmin, RoleMember, RoleViewer} }

// Matrix is a copy of the permission matrix: for each role, the actions it allows per resource.
func Matrix() map[Role]map[string][]string {
	out := make(map[Role]map[string][]string, len(roleStatements))
	for role, st := range roleStatements {
		perms := make(map[string][]string, len(st))
		for resource, actions := range st {
			perms[resource] = slices.Clone(actions)
		}
		out[role] = perms
	}
	return out
}

// ParseRole narrows a stored role string to a known role.
func ParseRole(value string) (Role, bool) {
	r := Role(value)
	_, ok := roleStatements[r]
	return r, ok
}

// Allows reports whether the role holds every action of want on every resource. It
// it is false for an empty request, an unknown resource and a resource with no action.
func (r Role) Allows(want Permissions) bool {
	have, ok := roleStatements[r]
	if !ok || len(want) == 0 {
		return false
	}
	for resource, actions := range want {
		allowed, ok := have[resource]
		if !ok || len(actions) == 0 {
			return false
		}
		for _, action := range actions {
			if !slices.Contains(allowed, action) {
				return false
			}
		}
	}
	return true
}

// lowestRole returns the least privileged role that holds want, false when none does.
func lowestRole(want Permissions) (Role, bool) {
	for _, r := range slices.Backward(Roles()) {
		if r.Allows(want) {
			return r, true
		}
	}
	return "", false
}

// KeyKind is the kind of a programmatic credential, as the config_id of the apikey table holds it.
type KeyKind string

// The kinds of key and the public prefix of their secrets.
const (
	KeyService  KeyKind = "service"
	KeyPersonal KeyKind = "personal"

	prefixService  = "ctxs_"
	prefixPersonal = "ctxp_"
)

// KindOfSecret tells the kind of key a bearer secret is by its prefix.
func KindOfSecret(secret string) (KeyKind, bool) {
	switch {
	case strings.HasPrefix(secret, prefixService):
		return KeyService, true
	case strings.HasPrefix(secret, prefixPersonal):
		return KeyPersonal, true
	}
	return "", false
}

// BearerSecret returns the secret of an `Authorization: Bearer <secret>` header value.
func BearerSecret(header string) (string, bool) {
	scheme, secret, ok := strings.Cut(header, " ")
	if !ok || !strings.EqualFold(scheme, "Bearer") {
		return "", false
	}
	secret = strings.TrimLeft(secret, " ")
	if secret == "" || strings.ContainsAny(secret, " \t\r\n\f\v") {
		return "", false
	}
	return secret, true
}

var jwtShape = regexp.MustCompile(`^[\w-]+\.[\w-]+\.[\w-]+$`)

// LooksLikeJWT reports whether a bearer secret has the shape of an OAuth access token.
func LooksLikeJWT(secret string) bool { return jwtShape.MatchString(secret) }

// The rate limit of one key: about KeyRateMax requests per sliding window of KeyRateWindow.
const (
	KeyRateWindow = 60 * time.Second
	KeyRateMax    = 600
)

// RetryAfterSeconds is the time to the end of the current fixed window, at least one second.
func RetryAfterSeconds(now time.Time, window time.Duration) int {
	w := window.Milliseconds()
	left := w - now.UnixMilli()%w
	return max(1, int(math.Ceil(float64(left)/1000)))
}

// KeyContext is what the metadata of a key says: who it acts for.
type KeyContext struct {
	// Role is the fixed role of a service key; empty for a personal token (read from the membership).
	Role Role
	// ProjectID limits a service key to one project.
	ProjectID string
	// OrganizationID is the organization of a personal token.
	OrganizationID string
}

// ParseKeyMetadata reads the metadata text of a key. The plugin stores JSON text, and a legacy row
// may hold it stringified twice. It is false when the metadata is not what a key of that kind stores.
func ParseKeyMetadata(kind KeyKind, raw *string) (KeyContext, bool) {
	if raw == nil {
		return KeyContext{}, false
	}
	var v any
	if json.Unmarshal([]byte(*raw), &v) != nil {
		return KeyContext{}, false
	}
	if text, ok := v.(string); ok && json.Unmarshal([]byte(text), &v) != nil {
		return KeyContext{}, false
	}
	obj, ok := v.(map[string]any)
	if !ok {
		return KeyContext{}, false
	}
	if kind == KeyPersonal {
		org, ok := nonEmpty(obj, "organizationId", true)
		return KeyContext{OrganizationID: org}, ok
	}
	role, ok := obj["role"].(string)
	if !ok || (role != string(RoleViewer) && role != string(RoleMember) && role != string(RoleAdmin)) {
		return KeyContext{}, false
	}
	project, ok := nonEmpty(obj, "projectId", false)
	if _, creatorOK := nonEmpty(obj, "createdBy", false); !ok || !creatorOK {
		return KeyContext{}, false
	}
	return KeyContext{Role: Role(role), ProjectID: project}, true
}

// nonEmpty reads a string field that must not be empty when present; it is false when the field has
// another type, or is absent and required.
func nonEmpty(obj map[string]any, key string, required bool) (string, bool) {
	v, present := obj[key]
	if !present {
		return "", !required
	}
	s, ok := v.(string)
	return s, ok && s != ""
}

// InstanceAdmins parses CTXFLOW_INSTANCE_ADMINS: emails separated by commas, trimmed and lower-cased.
func InstanceAdmins(raw string) map[string]bool {
	out := map[string]bool{}
	for entry := range strings.SplitSeq(raw, ",") {
		if entry = strings.ToLower(strings.TrimSpace(entry)); entry != "" {
			out[entry] = true
		}
	}
	return out
}

// IsInstanceAdmin is true when the email is verified and listed in admins (case-insensitive). With the list empty
// nobody is an administrator.
func IsInstanceAdmin(admins map[string]bool, email string, verified bool) bool {
	return verified && admins[strings.ToLower(email)]
}

// Session lifetime: a session lives expiresIn and is renewed on
// read once updateAge has passed since the last renewal.
const (
	sessionExpiresIn = 7 * 24 * time.Hour
	sessionUpdateAge = 24 * time.Hour
)

// SessionLifetime is how long a session lives from its last renewal.
const SessionLifetime = sessionExpiresIn

// NeedsRefresh reports whether a session that expires at expiresAt is due for renewal at now.
func NeedsRefresh(expiresAt, now time.Time) bool {
	return !expiresAt.Add(-sessionExpiresIn + sessionUpdateAge).After(now)
}

// Cookie names (prefix "ctxflow"); a base URL on https adds __Secure-.
const (
	sessionCookie      = "ctxflow.session_token"
	dontRememberCookie = "ctxflow.dont_remember"
	securePrefix       = "__Secure-"
)

// CookieNames are the names of the session cookies for a base URL.
type CookieNames struct {
	Session      string
	DontRemember string
	Secure       bool
}

// CookieNamesFor returns the cookie names used for a base URL.
func CookieNamesFor(baseURL string) CookieNames {
	if strings.HasPrefix(baseURL, "https://") {
		return CookieNames{Session: securePrefix + sessionCookie, DontRemember: securePrefix + dontRememberCookie, Secure: true}
	}
	return CookieNames{Session: sessionCookie, DontRemember: dontRememberCookie}
}

// signature is base64 (standard alphabet, with padding) of HMAC-SHA256(secret, value): 44 characters.
func signature(secret, value string) string {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(value))
	return base64.StdEncoding.EncodeToString(mac.Sum(nil))
}

// SignValue returns value.signature, the form written in a signed cookie (before URL-encoding it).
func SignValue(secret, value string) string {
	return value + "." + signature(secret, value)
}

// VerifyValue returns the value of a decoded signed cookie, or false when it is not of the form
// value.signature or the signature is not the one of secret.
func VerifyValue(secret, text string) (string, bool) {
	i := strings.LastIndex(text, ".")
	if i < 1 {
		return "", false
	}
	value, sig := text[:i], text[i+1:]
	if len(sig) != 44 || !strings.HasSuffix(sig, "=") {
		return "", false
	}
	return value, hmac.Equal([]byte(sig), []byte(signature(secret, value)))
}

// RequireConfirmedEmail is FORBIDDEN for an account that has not confirmed its email, on an instance that can mail the
// confirmation (mailOn). Such an account may not collect access that outlives the proof of its mailbox.
func RequireConfirmedEmail(mailOn, verified bool) error {
	if !mailOn || verified {
		return nil
	}
	return apierr.NewForbidden("Confirm your email first.")
}
