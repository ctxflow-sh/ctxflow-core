package oauth

import (
	"encoding/json"
	"errors"
	"slices"
	"strings"
)

// Client key sets, ported from @better-auth/oauth-provider (client-jwks.ts: validatePublicClientJwks) and
// @better-auth/core (oauth2/client-assertion.ts: PRIVATE_KEY_JWT_SIGNING_ALGORITHMS).

const jwksMaxBytes = 64 * 1024

// assertionAlgorithms is PRIVATE_KEY_JWT_SIGNING_ALGORITHMS: the algorithms a client assertion may be signed with.
var assertionAlgorithms = []string{"RS256", "RS384", "RS512", "PS256", "PS384", "PS512", "ES256", "ES384", "ES512", "EdDSA"}

// ecAlgorithmByCurve is EC_PRIVATE_KEY_JWT_ALGORITHM_BY_CURVE.
var ecAlgorithmByCurve = map[string]string{"P-256": "ES256", "P-384": "ES384", "P-521": "ES512"}

// privateJWKMembers is PRIVATE_JWK_MEMBER_NAMES: a public key set carries none of them.
var privateJWKMembers = []string{"d", "p", "q", "dq", "dp", "qi", "oth", "priv"}

func hasText(key map[string]any, name string) bool {
	s, ok := key[name].(string)
	return ok && s != ""
}

// supportedPublicJWK is isSupportedPublicJwk.
func supportedPublicJWK(key map[string]any) bool {
	kty, _ := key["kty"].(string)
	crv, _ := key["crv"].(string)
	switch kty {
	case "RSA":
		return hasText(key, "n") && hasText(key, "e")
	case "EC":
		_, known := ecAlgorithmByCurve[crv]
		return known && hasText(key, "x") && hasText(key, "y")
	case "OKP":
		return crv == "Ed25519" && hasText(key, "x")
	}
	return false
}

// supportedAssertionAlgorithm is hasSupportedPrivateKeyJwtAlgorithm: a key may name its algorithm, which must fit it.
func supportedAssertionAlgorithm(key map[string]any) bool {
	raw, present := key["alg"]
	if !present {
		return true
	}
	alg, ok := raw.(string)
	if !ok || !slices.Contains(assertionAlgorithms, alg) {
		return false
	}
	crv, _ := key["crv"].(string)
	switch key["kty"] {
	case "RSA":
		return strings.HasPrefix(alg, "RS") || strings.HasPrefix(alg, "PS")
	case "EC":
		want, known := ecAlgorithmByCurve[crv]
		return known && want == alg
	case "OKP":
		return crv == "Ed25519" && alg == "EdDSA"
	}
	return false
}

// ValidatePublicClientJwks is validatePublicClientJwks: an RFC 7517 key set of public asymmetric keys that private_key_jwt
// can verify. It does no I/O. The error text is the one of the plugin.
func ValidatePublicClientJwks(input any) error {
	set, _ := input.(map[string]any)
	keys, _ := set["keys"].([]any)
	if len(keys) == 0 {
		return errors.New("jwks must be an RFC 7517 JWK Set object with a non-empty keys array")
	}
	for _, item := range keys {
		key, ok := item.(map[string]any)
		if !ok {
			return errors.New("jwks keys must be supported public JWKs with required key parameters")
		}
		_, hasK := key["k"]
		if key["kty"] == "oct" || hasK || slices.ContainsFunc(privateJWKMembers, func(m string) bool { _, has := key[m]; return has }) {
			return errors.New("jwks must contain only public asymmetric keys")
		}
		if !supportedPublicJWK(key) {
			return errors.New("jwks keys must be supported public JWKs with required key parameters")
		}
		if !supportedAssertionAlgorithm(key) {
			return errors.New("jwks key alg must be supported for private_key_jwt and compatible with its key type and signing curve")
		}
	}
	return nil
}

// parseJWKS reads a key set text and validates it.
func parseJWKS(text []byte) error {
	var v any
	if err := json.Unmarshal(text, &v); err != nil {
		return err
	}
	return ValidatePublicClientJwks(v)
}
