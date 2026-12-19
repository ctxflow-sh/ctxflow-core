//go:build integration

// Package demoagent tests the demo agent of the instance: its status, the creation of its project and the embed session.
// The demo agent is an external service: the tests run a local stub that speaks the protocol of the core (a health check,
// the project endpoints, the shared secret and the embed token), written here from that protocol.
package demoagent

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"
)

const (
	// embedTokenMaxSeconds is the longest lifetime (exp - iat) of an embed token.
	embedTokenMaxSeconds = 900
	// clockSkewSeconds is the clock skew a verifier tolerates.
	clockSkewSeconds = 60
)

var (
	ingestKeyRe = regexp.MustCompile(`^ctx_[0-9a-f]{8}_[A-Za-z0-9_-]{43}$`)
	readKeyRe   = regexp.MustCompile(`^ctxs_[A-Za-z0-9_-]{16,256}$`)
	// uuidRe is z.uuid(): the canonical 36-character form with a version from 1 to 8 and the RFC 4122 variant, or the nil
	// or max UUID.
	uuidRe  = regexp.MustCompile(`^([0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[1-8][0-9a-fA-F]{3}-[89abAB][0-9a-fA-F]{3}-[0-9a-fA-F]{12}|0{8}-0{4}-0{4}-0{4}-0{12}|[fF]{8}-[fF]{4}-[fF]{4}-[fF]{4}-[fF]{12})$`)
	tokenRe = regexp.MustCompile(`^([A-Za-z0-9_-]+)\.([A-Za-z0-9_-]+)\.([A-Za-z0-9_-]+)$`)
)

// readAccess is what lets the service read a project: a read key and its expiry.
type readAccess struct {
	Key       string `json:"key"`
	ExpiresAt string `json:"expiresAt"`
}

// registration is what the core sends to register a project in the service.
type registration struct {
	TenantID      string      `json:"tenantId"`
	EnvironmentID string      `json:"environmentId"`
	IngestKey     *string     `json:"ingestKey"`
	OTLPEndpoint  string      `json:"otlpEndpoint"`
	ReadAccess    *readAccess `json:"readAccess"`
}

// validate checks the registration against the protocol.
func (r registration) validate() error {
	var problems []error
	check := func(ok bool, what string) {
		if !ok {
			problems = append(problems, errors.New(what))
		}
	}
	check(r.TenantID != "" && len(r.TenantID) <= 128, "tenantId")
	check(uuidRe.MatchString(r.EnvironmentID), "environmentId")
	check(r.IngestKey == nil || ingestKeyRe.MatchString(*r.IngestKey), "ingestKey")
	check(isURL(r.OTLPEndpoint), "otlpEndpoint")
	if r.ReadAccess != nil {
		_, err := time.Parse(time.RFC3339Nano, r.ReadAccess.ExpiresAt)
		check(readKeyRe.MatchString(r.ReadAccess.Key) && err == nil && strings.HasSuffix(r.ReadAccess.ExpiresAt, "Z"), "readAccess")
	}
	return errors.Join(problems...)
}

// isURL reports whether text is an absolute URL.
func isURL(text string) bool {
	u, err := url.Parse(text)
	return err == nil && u.Scheme != "" && u.Host != ""
}

// decodeRegistration decodes and validates a registration body. As an optional member of the protocol schema, ingestKey
// and readAccess may be left out but not be null.
func decodeRegistration(body []byte) (registration, error) {
	var r registration
	var members map[string]json.RawMessage
	if err := json.Unmarshal(body, &members); err != nil {
		return r, err
	}
	for _, name := range []string{"ingestKey", "readAccess"} {
		if string(members[name]) == "null" {
			return r, fmt.Errorf("%s is null", name)
		}
	}
	if err := json.Unmarshal(body, &r); err != nil {
		return r, err
	}
	return r, r.validate()
}

// parseRegistration decodes a registration body and fails the test unless it is valid.
func parseRegistration(t *testing.T, body []byte) registration {
	t.Helper()
	r, err := decodeRegistration(body)
	if err != nil {
		t.Fatalf("registration not valid: %v\n%s", err, body)
	}
	return r
}

// embedClaims are the claims of an embed token.
type embedClaims struct {
	V   int    `json:"v"`
	Iss string `json:"iss"`
	Aud string `json:"aud"`
	Sub string `json:"sub"`
	Tid string `json:"tid"`
	Pid string `json:"pid"`
	Eid string `json:"eid"`
	Iat int64  `json:"iat"`
	Exp int64  `json:"exp"`
	Jti string `json:"jti"`
}

// verifyEmbedToken checks a compact HS256 token with the secret, as the service does: the signature, the claims, the
// audience and the lifetime. now is in seconds. It follows verifyEmbedToken of shared/demo-agent/token.ts (the protocol
// the core and the service share), which is the reference when the two differ.
func verifyEmbedToken(token, secret, audience string, now int64) (embedClaims, error) {
	var claims embedClaims
	parts := tokenRe.FindStringSubmatch(token)
	if parts == nil {
		return claims, errors.New("malformed")
	}
	if len(secret) < 32 {
		return claims, errors.New("weak secret")
	}
	enc := base64.RawURLEncoding.Strict()
	header, err := enc.DecodeString(parts[1])
	if err != nil || string(header) != `{"alg":"HS256","typ":"JWT"}` {
		return claims, errors.New("bad header")
	}
	signature, err := enc.DecodeString(parts[3])
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(parts[1] + "." + parts[2]))
	if err != nil || !hmac.Equal(signature, mac.Sum(nil)) {
		return claims, errors.New("bad signature")
	}
	body, err := enc.DecodeString(parts[2])
	if err != nil || json.Unmarshal(body, &claims) != nil {
		return claims, errors.New("bad claims")
	}
	if claims.V != 1 || claims.Iss != "ctxflow-core" || !isURL(claims.Aud) || claims.Sub == "" || claims.Jti == "" ||
		claims.Tid == "" || len(claims.Tid) > 128 || !uuidRe.MatchString(claims.Pid) || !uuidRe.MatchString(claims.Eid) {
		return claims, errors.New("bad claims")
	}
	switch {
	case claims.Iat > now+clockSkewSeconds:
		return claims, errors.New("issued in the future")
	case claims.Exp <= claims.Iat:
		return claims, errors.New("invalid lifetime")
	case claims.Aud != audience:
		return claims, fmt.Errorf("wrong audience %s", claims.Aud)
	case claims.Exp <= now-clockSkewSeconds:
		return claims, errors.New("expired")
	case claims.Exp-claims.Iat > embedTokenMaxSeconds || claims.Exp-now > embedTokenMaxSeconds+clockSkewSeconds:
		return claims, errors.New("lifetime too long")
	}
	return claims, nil
}
