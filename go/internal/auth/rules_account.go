package auth

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"

	"golang.org/x/crypto/scrypt"
	"golang.org/x/text/unicode/norm"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/randx"
)

// Method is a way to sign in that CTXFLOW_AUTH_METHODS enables (Google and GitHub are enabled by
// their credentials).
type Method string

// The sign-in methods.
const (
	MethodPassword  Method = "password"
	MethodMagicLink Method = "magic-link"
)

// Methods is the set of enabled sign-in methods.
type Methods []Method

// Has reports whether m is enabled.
func (ms Methods) Has(m Method) bool { return slices.Contains(ms, m) }

// ParseMethods reads CTXFLOW_AUTH_METHODS: a comma-separated list of `password` and `magic-link`,
// taken as written. Unset or empty means `password`, plus `magic-link` when mail is configured.
func ParseMethods(value string, mailConfigured bool) (Methods, error) {
	var out Methods
	for name := range strings.SplitSeq(value, ",") {
		name = strings.ToLower(strings.TrimSpace(name))
		if name == "" {
			continue
		}
		m := Method(name)
		if m != MethodPassword && m != MethodMagicLink {
			return nil, fmt.Errorf(`CTXFLOW_AUTH_METHODS must be a comma-separated list of "password", "magic-link", got %q`, value)
		}
		if !out.Has(m) {
			out = append(out, m)
		}
	}
	switch {
	case len(out) > 0:
		return out, nil
	case mailConfigured:
		return Methods{MethodPassword, MethodMagicLink}, nil
	default:
		return Methods{MethodPassword}, nil
	}
}

// SignupMode says who may create an account: anyone (`open`) or only invited emails and instance
// admins (`closed`).
type SignupMode string

// The sign-up modes.
const (
	SignupOpen   SignupMode = "open"
	SignupClosed SignupMode = "closed"
)

// ParseSignupMode reads CTXFLOW_SIGNUP: `open` or `closed`; unset means `closed`.
func ParseSignupMode(value string) (SignupMode, error) {
	switch mode := strings.ToLower(strings.TrimSpace(value)); mode {
	case "":
		return SignupClosed, nil
	case string(SignupOpen), string(SignupClosed):
		return SignupMode(mode), nil
	}
	return "", fmt.Errorf(`CTXFLOW_SIGNUP must be "open" or "closed", got %q`, value)
}

// SignupAllowed reports whether a new account may be created: always when open; else for an
// instance admin, an invited email, or the first user of an empty instance.
func SignupAllowed(mode SignupMode, instanceAdmin, invited, firstUser bool) bool {
	return mode == SignupOpen || instanceAdmin || invited || firstUser
}

// SetupRefusal says why the first-admin setup is refused.
type SetupRefusal string

// The reasons; SetupAllowed (empty) means the setup may go on.
const (
	SetupAllowed     SetupRefusal = ""
	SetupPasswordOff SetupRefusal = "password_disabled"
	SetupAlreadyDone SetupRefusal = "already_set_up"
	SetupNotListed   SetupRefusal = "not_instance_admin"
)

// SetupRefusalOf returns what stops the first-admin setup. The order matters: with password
// sign-in off the answer is the closed one; then an instance that has a user; then the email.
func SetupRefusalOf(passwordEnabled, noUsersYet, listedAdmin bool) SetupRefusal {
	switch {
	case !passwordEnabled:
		return SetupPasswordOff
	case !noUsersYet:
		return SetupAlreadyDone
	case !listedAdmin:
		return SetupNotListed
	}
	return SetupAllowed
}

// PasswordSignupAllowed reports whether an account may be created with a password, which proves
// nothing about the email: only the first admin of an empty instance, and the holder of the id of a
// pending invitation to that email (to a listed admin's email only when an instance admin sent it).
func PasswordSignupAllowed(passwordEnabled, noUsersYet, listedAdmin, invitationMatches, inviterIsAdmin bool) bool {
	if !passwordEnabled {
		return false
	}
	if SetupRefusalOf(passwordEnabled, noUsersYet, listedAdmin) == SetupAllowed {
		return true
	}
	return invitationMatches && (!listedAdmin || inviterIsAdmin)
}

// Password limits.
const (
	PasswordMinLength = 12
	PasswordMaxLength = 128
)

// scrypt parameters of the stored password hashes: N=16384, r=16, p=1, keylen 64.
const (
	scryptN   = 16384
	scryptR   = 16
	scryptP   = 1
	scryptLen = 64
)

// HashPassword returns the stored form of a password, as stored: `saltHex:keyHex`,
// scrypt over the NFKC-normalized password with the salt text as the salt.
func HashPassword(password string) (string, error) {
	raw := make([]byte, 16)
	if _, err := rand.Read(raw); err != nil {
		return "", fmt.Errorf("salt: %w", err)
	}
	salt := hex.EncodeToString(raw)
	key, err := scryptKey(password, salt)
	if err != nil {
		return "", err
	}
	return salt + ":" + hex.EncodeToString(key), nil
}

// VerifyPassword reports whether password matches a stored hash.
func VerifyPassword(hash, password string) bool {
	salt, want, ok := strings.Cut(hash, ":")
	if !ok || salt == "" || want == "" {
		return false
	}
	key, err := scryptKey(password, salt)
	if err != nil {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(hex.EncodeToString(key)), []byte(want)) == 1
}

func scryptKey(password, salt string) ([]byte, error) {
	key, err := scrypt.Key([]byte(norm.NFKC.String(password)), []byte(salt), scryptN, scryptR, scryptP, scryptLen)
	if err != nil {
		return nil, fmt.Errorf("scrypt: %w", err)
	}
	return key, nil
}

// Alphabets of the random strings.
const (
	alphaID    = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789"
	alphaToken = "0123456789abcdefghijklmnopqrstuvwxyz"
	alphaMagic = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ"
)

// NewID returns an id of 32 letters and digits.
func NewID() (string, error) { return randx.String(32, alphaID) }

// Lifetimes of the account flows.
const (
	magicLinkLifetime   = 300 * time.Second
	deleteTokenLifetime = 24 * time.Hour
	oauthStateLifetime  = 10 * time.Minute
	// shortSessionLifetime is how long a session lives when the user did not ask to be remembered.
	shortSessionLifetime = 24 * time.Hour
)

// emailShape is the shape the contract accepts for an email (without the look-aheads RE2 lacks).
var emailShape = regexp.MustCompile(`^[A-Za-z0-9_'+\-.]*[A-Za-z0-9_+-]@([A-Za-z0-9][A-Za-z0-9-]*\.)+[A-Za-z]{2,}$`)

// ValidEmail reports whether email has the shape of an address.
func ValidEmail(email string) bool {
	return emailShape.MatchString(email) && !strings.HasPrefix(email, ".") && !strings.Contains(email, "..")
}

// FailureError is an answer of the /api/auth routes, a status, a code
// (empty for a rule of ctxflow, which answers a message only) and a message.
type FailureError struct {
	Status  int
	Code    string
	Message string
}

// Error implements error.
func (f *FailureError) Error() string { return f.Message }

func failure(status int, code, message string) *FailureError {
	return &FailureError{Status: status, Code: code, Message: message}
}

// The failures the routes answer, with their codes and messages.
var (
	errInvalidCredentials = failure(401, "INVALID_EMAIL_OR_PASSWORD", "Invalid email or password")
	errInvalidPassword    = failure(400, "INVALID_PASSWORD", "Invalid password")
	errPasswordTooShort   = failure(400, "PASSWORD_TOO_SHORT", "Password too short")
	errPasswordTooLong    = failure(400, "PASSWORD_TOO_LONG", "Password too long")
	errNoCredential       = failure(400, "CREDENTIAL_ACCOUNT_NOT_FOUND", "Credential account not found")
	errInvalidToken       = failure(404, "INVALID_TOKEN", "Invalid token")
	errInvalidEmail       = failure(400, "INVALID_EMAIL", "Invalid email")
	errInvalidIntent      = failure(400, "VALIDATION_ERROR", "[body.intent] Invalid option: expected one of \"signin\"|\"signup\"")
	errUnauthorized       = failure(401, "UNAUTHORIZED", "Unauthorized")
)

// checkPasswordLength refuses a password outside the limits.
func checkPasswordLength(password string) *FailureError {
	switch n := len([]rune(password)); {
	case n < PasswordMinLength:
		return errPasswordTooShort
	case n > PasswordMaxLength:
		return errPasswordTooLong
	}
	return nil
}
