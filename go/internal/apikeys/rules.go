package apikeys

import (
	"crypto/sha256"
	"encoding/hex"
	"regexp"
	"time"
)

// secretRe is the format of a secret: `ctx_<8 hex>_<43 base64url chars>` (256 bits of randomness).
var secretRe = regexp.MustCompile(`^ctx_[0-9a-f]{8}_[A-Za-z0-9_-]{43}$`)

// bearerRe reads the secret of an `Authorization: Bearer <key>` header value.
var bearerRe = regexp.MustCompile(`(?i)^Bearer +(\S+)$`)

// prefixLength is the length of the public prefix of a secret (`ctx_` and 8 hex chars).
const prefixLength = len("ctx_") + 8

// Key is who a key belongs to: everything ingestion needs to open a tenant transaction.
type Key struct {
	KeyID         string
	TenantID      string
	ProjectID     string
	EnvironmentID string
}

// HashSecret is the SHA-256 hex of the full secret: the only form in which a key is stored.
func HashSecret(secret string) string {
	sum := sha256.Sum256([]byte(secret))
	return hex.EncodeToString(sum[:])
}

// BearerSecret is the secret of an `Authorization: Bearer <key>` header value; false when absent.
func BearerSecret(authorization string) (string, bool) {
	m := bearerRe.FindStringSubmatch(authorization)
	if m == nil {
		return "", false
	}
	return m[1], true
}

// WellFormed reports whether the secret has the format of a key (checked before any lookup).
func WellFormed(secret string) bool { return secretRe.MatchString(secret) }

// PrefixOf is the public prefix of a well-formed secret.
func PrefixOf(secret string) string { return secret[:prefixLength] }

// EnvironmentKind is the kind of an environment from its slug (`dev`, `staging`, `prod` are the defaults of every
// project).
func EnvironmentKind(slug string) string {
	switch slug {
	case "dev":
		return "development"
	case "staging":
		return "staging"
	case "prod":
		return "production"
	}
	return "other"
}

// Whoami is what a key learns about its target: the project and environment names, the kind of the environment, and
// when data last arrived (nil before the first).
type Whoami struct {
	Project     string
	Environment string
	Kind        string
	LastEventAt *time.Time
}
