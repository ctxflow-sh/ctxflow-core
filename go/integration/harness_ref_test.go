//go:build integration

package integration

import (
	"crypto/sha256"
	"encoding/base64"
)

// StableRef is base64url (no padding) of the first 16 bytes of sha256(scope || 0x00 || part1 || 0x00 || part2 ...).
// The server computes the same ref for traces, spans and conversations; the formula is pinned by
// go/internal/platform/wire/contract_test.go.
func StableRef(scope string, parts ...string) string {
	h := sha256.New()
	h.Write([]byte(scope))
	for _, p := range parts {
		h.Write([]byte{0})
		h.Write([]byte(p))
	}
	return base64.RawURLEncoding.EncodeToString(h.Sum(nil)[:16])
}
