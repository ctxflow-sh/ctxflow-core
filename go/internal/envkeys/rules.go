package envkeys

import (
	"crypto/sha256"
	"encoding/hex"
	"time"
)

// secretPrefix starts every secret: `ctx_<8 hex>_<43 base64url chars>` (256 bits of randomness).
const secretPrefix = "ctx_"

// maxNameLength is the longest key name, in characters.
const maxNameLength = 80

// Key is an API key as it is listed: never the hash or the secret.
type Key struct {
	ID                  string
	Name                string
	Prefix              string
	CreatedAt           time.Time
	LastUsedAt          *time.Time
	RevokedAt           *time.Time
	LastRejectedAt      *time.Time
	LastRejectionReason *string
	ReplacedByID        *string
}

// hashSecret is the SHA-256 hex of the full secret: the only form in which a key is stored.
func hashSecret(secret string) string {
	sum := sha256.Sum256([]byte(secret))
	return hex.EncodeToString(sum[:])
}

// secretOf is the secret from the prefix (`ctx_` and 8 hex chars) and the random part (43 base64url chars).
func secretOf(prefix, random string) string {
	return prefix + "_" + random
}

// prefixOf is the public prefix of a key from its 4 random bytes in hex.
func prefixOf(hexBytes string) string {
	return secretPrefix + hexBytes
}
