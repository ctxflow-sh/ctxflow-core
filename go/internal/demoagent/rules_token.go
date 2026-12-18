package demoagent

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
)

// embedTokenMaxSeconds is the longest life (exp - iat) of an embed token.
const embedTokenMaxSeconds = 900

// minEmbedSecretBytes is the shortest secret the token is signed with.
const minEmbedSecretBytes = 32

// EmbedClaims are the claims of an embed token, in the order the service reads them.
type EmbedClaims struct {
	V   int    `json:"v"`
	Iss string `json:"iss"`
	// Aud is the origin of the service the token is for.
	Aud string `json:"aud"`
	// Sub is the user id.
	Sub string `json:"sub"`
	// Tid, Pid and Eid are the tenant, project and environment.
	Tid string `json:"tid"`
	Pid string `json:"pid"`
	Eid string `json:"eid"`
	// Iat and Exp are seconds since the epoch.
	Iat int64  `json:"iat"`
	Exp int64  `json:"exp"`
	Jti string `json:"jti"`
}

// SignEmbedToken signs the claims with secret as a compact HS256 JWS, the token the service verifies. It refuses a
// secret under 32 bytes and a life that is not positive or is longer than 15 minutes.
func SignEmbedToken(claims EmbedClaims, secret string) (string, error) {
	if len(secret) < minEmbedSecretBytes {
		return "", errors.New("embed token: weak secret")
	}
	if claims.Exp <= claims.Iat || claims.Exp-claims.Iat > embedTokenMaxSeconds {
		return "", fmt.Errorf("embed token: invalid lifetime")
	}
	body, err := json.Marshal(claims)
	if err != nil {
		return "", fmt.Errorf("embed token: %w", err)
	}
	enc := base64.RawURLEncoding
	input := enc.EncodeToString([]byte(`{"alg":"HS256","typ":"JWT"}`)) + "." + enc.EncodeToString(body)
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(input))
	return input + "." + enc.EncodeToString(mac.Sum(nil)), nil
}
