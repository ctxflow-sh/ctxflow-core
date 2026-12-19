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
	"net"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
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
	tokenRe     = regexp.MustCompile(`^([A-Za-z0-9_-]+)\.([A-Za-z0-9_-]+)\.([A-Za-z0-9_-]+)$`)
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
	_, err := uuid.Parse(r.EnvironmentID)
	check(err == nil && len(r.EnvironmentID) == 36, "environmentId")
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

// parseRegistration decodes a registration body and fails the test unless it is valid.
func parseRegistration(t *testing.T, body []byte) registration {
	t.Helper()
	var r registration
	harness.DecodeJSON(t, string(body), &r)
	if err := r.validate(); err != nil {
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
// audience and the lifetime. now is in seconds.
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
	_, pidErr := uuid.Parse(claims.Pid)
	_, eidErr := uuid.Parse(claims.Eid)
	if claims.V != 1 || claims.Iss != "ctxflow-core" || !isURL(claims.Aud) || claims.Sub == "" || claims.Jti == "" ||
		claims.Tid == "" || len(claims.Tid) > 128 || pidErr != nil || eidErr != nil {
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

// closedPort is a port nobody listens on: the demo service is down.
func closedPort(t *testing.T) int {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	port := l.Addr().(*net.TCPAddr).Port
	if err := l.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}
	return port
}

// portText is a port as the text of a URL.
func portText(port int) string { return strconv.Itoa(port) }
