package licensestub

import (
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
)

// SignCert signs a cert payload with key and returns the cert envelope as the core reads it (raw JSON text with the
// payload and one Ed25519 signature). A test uses it to make a cert the stub does not hand out.
func SignCert(key ed25519.PrivateKey, payload map[string]any) string {
	pub, _ := key.Public().(ed25519.PublicKey)
	sig := ed25519.Sign(key, append([]byte(signingPrefix), jcs(payload)...))
	return string(jcs(map[string]any{
		"payload": payload,
		"signatures": []any{map[string]any{
			"alg": "Ed25519", "kid": KeyIDOf(pub), "sig": base64.RawURLEncoding.EncodeToString(sig),
		}},
	}))
}

// KeyIDOf is the id of a public key: the first 16 hex characters of sha256 of the raw key.
func KeyIDOf(pub ed25519.PublicKey) string {
	sum := sha256.Sum256(pub)
	return hex.EncodeToString(sum[:])[:16]
}
