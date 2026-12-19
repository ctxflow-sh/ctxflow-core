package harness

import (
	"crypto/sha256"
	"encoding/base64"
)

// StableRef is the opaque ref the API shows for a trace, a span or a conversation: the base64url text (no padding) of
// the first 16 bytes of sha256(scope, 0x00, part1, 0x00, part2, ...). The scope is the environment id.
func StableRef(scope string, parts ...string) string {
	h := sha256.New()
	h.Write([]byte(scope))
	for _, p := range parts {
		h.Write([]byte{0})
		h.Write([]byte(p))
	}
	return base64.RawURLEncoding.EncodeToString(h.Sum(nil)[:16])
}
