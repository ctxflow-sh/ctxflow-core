package oauth

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/go-jose/go-jose/v4"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/db"
)

// private_key_jwt client authentication (RFC 7523), ported from @better-auth/oauth-provider (authorize.ts
// verifyClientAssertion, consumeClientAssertion, fetchClientJwks, validateJwksUri). The error text is the one of the plugin.

const (
	clientAssertionType  = "urn:ietf:params:oauth:client-assertion-type:jwt-bearer"
	assertionMaxLifetime = 300 // seconds (opts.assertionMaxLifetime default)
	jwksCacheTTL         = 5 * time.Minute
	basicChallenge       = `Basic realm="oauth"`
)

// keysCache holds the key sets read from a jwks_uri, by client and address (JWKS_CACHE_TTL_MS).
type keysCache struct {
	mu   sync.Mutex
	sets map[string]cachedKeys
}

type cachedKeys struct {
	set     jose.JSONWebKeySet
	fetched time.Time
}

func assertionFailure(text string) *Refusal { return refuse("invalid_client", text) }

func signatureFailure() *Refusal {
	r := refuse("invalid_client", "client assertion signature verification failed")
	r.Status, r.Challenge = 401, basicChallenge
	return r
}

// segment decodes one part of a compact JWT as a JSON object.
func segment(token string, index int) (map[string]any, bool) {
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return nil, false
	}
	raw, err := base64.RawURLEncoding.DecodeString(parts[index])
	if err != nil {
		return nil, false
	}
	var out map[string]any
	return out, json.Unmarshal(raw, &out) == nil && out != nil
}

// audiences reads the aud claim, a string or a list of strings.
func audiences(v any) []string {
	switch a := v.(type) {
	case string:
		return []string{a}
	case []any:
		var out []string
		for _, item := range a {
			if s, ok := item.(string); ok {
				out = append(out, s)
			}
		}
		return out
	}
	return nil
}

// verifyAssertion authenticates a client by its assertion and returns its client id. endpoint is the address of the
// endpoint the request went to (the audience); the issuer is accepted too.
func (s *Service) verifyAssertion(ctx context.Context, in TokenRequest, endpoint string) (string, error) {
	if in.Form.Get("client_assertion_type") != clientAssertionType {
		return "", assertionFailure("unsupported client_assertion_type")
	}
	assertion := in.Form.Get("client_assertion")
	alg, clientID, err := assertionSubject(assertion, in.Form.Get("client_id"))
	if err != nil {
		return "", err
	}
	client, err := s.assertionClient(ctx, clientID)
	if err != nil {
		return "", err
	}
	accepted := []string{endpoint, s.id.Issuer}
	claims, err := s.checkSignature(ctx, client, assertion, alg, accepted)
	if err != nil {
		return "", err
	}
	if err := s.consumeAssertion(ctx, "private_key_jwt:"+clientID, claims, accepted); err != nil {
		return "", err
	}
	return clientID, nil
}

// assertionSubject reads the algorithm and the client an unverified assertion names.
func assertionSubject(assertion, hint string) (alg, clientID string, err error) {
	header, ok := segment(assertion, 0)
	if !ok {
		return "", "", assertionFailure("malformed client assertion: invalid JWT header")
	}
	alg, _ = header["alg"].(string)
	if alg == "" || !slices.Contains(assertionAlgorithms, alg) {
		return "", "", assertionFailure("unsupported assertion signing algorithm: " + alg)
	}
	claims, ok := segment(assertion, 1)
	if !ok {
		return "", "", assertionFailure("malformed client assertion: invalid JWT payload")
	}
	clientID, _ = claims["sub"].(string)
	if clientID == "" {
		clientID, _ = claims["iss"].(string)
	}
	switch {
	case clientID == "":
		return "", "", assertionFailure("client assertion must contain sub or iss claim identifying the client")
	case hint != "" && hint != clientID:
		return "", "", assertionFailure("client_id in body does not match assertion sub/iss")
	}
	return alg, clientID, nil
}

// assertionClient loads the client of an assertion: it must exist, be enabled and be registered for private_key_jwt.
func (s *Service) assertionClient(ctx context.Context, clientID string) (*GetClientRow, error) {
	client, err := s.clientFor(ctx, clientID)
	switch {
	case err != nil:
		return nil, err
	case client == nil:
		return nil, assertionFailure("client not found")
	case client.Disabled:
		return nil, assertionFailure("client is disabled")
	case client.TokenEndpointAuthMethod == nil || *client.TokenEndpointAuthMethod != "private_key_jwt":
		return nil, assertionFailure("client is not registered for private_key_jwt authentication")
	}
	return client, nil
}

// checkSignature verifies the assertion against the keys of the client; a key the client rotated is looked for again once.
func (s *Service) checkSignature(ctx context.Context, client *GetClientRow, assertion, alg string, accepted []string) (map[string]any, error) {
	keys, err := s.clientKeys(ctx, client, false)
	if err != nil {
		return nil, err
	}
	claims, err := verifySignature(assertion, alg, keys, client.ClientID, accepted, s.now())
	if errors.Is(err, errNoKey) && client.JwksUri != nil {
		if keys, err = s.clientKeys(ctx, client, true); err == nil {
			claims, err = verifySignature(assertion, alg, keys, client.ClientID, accepted, s.now())
		}
	}
	var ref *Refusal
	switch {
	case errors.As(err, &ref):
		return nil, ref
	case err != nil:
		return nil, signatureFailure()
	}
	return claims, nil
}

var errNoKey = errors.New("no matching key")

// verifySignature checks the signature against the keys and the claims jwtVerify checks: iss and sub are the client, aud
// is an accepted audience, exp and nbf hold. It returns the claims.
func verifySignature(assertion, alg string, keys jose.JSONWebKeySet, clientID string, accepted []string, now time.Time) (map[string]any, error) {
	jws, err := jose.ParseSignedCompact(assertion, []jose.SignatureAlgorithm{jose.SignatureAlgorithm(alg)})
	if err != nil {
		return nil, err
	}
	kid := jws.Signatures[0].Header.KeyID
	var payload []byte
	tried := false
	for _, k := range keys.Keys {
		if (kid != "" && k.KeyID != kid) || (k.Algorithm != "" && k.Algorithm != alg) {
			continue
		}
		tried = true
		if p, err := jws.Verify(k); err == nil {
			payload = p
			break
		}
	}
	if !tried {
		return nil, errNoKey
	}
	if payload == nil {
		return nil, errors.New("invalid signature")
	}
	var claims map[string]any
	if err := json.Unmarshal(payload, &claims); err != nil {
		return nil, err
	}
	return claims, checkClaims(claims, clientID, accepted, now)
}

// checkClaims is the claim checks of jwtVerify: iss and sub are the client, aud is an accepted audience, exp and nbf hold.
func checkClaims(claims map[string]any, clientID string, accepted []string, now time.Time) error {
	if iss, _ := claims["iss"].(string); iss != clientID {
		return errors.New("unexpected iss")
	}
	if sub, _ := claims["sub"].(string); sub != clientID {
		return errors.New("unexpected sub")
	}
	if !slices.ContainsFunc(audiences(claims["aud"]), func(a string) bool { return slices.Contains(accepted, a) }) {
		return errors.New("unexpected aud")
	}
	if exp, ok := claims["exp"].(float64); ok && exp <= float64(now.Unix()) {
		return errors.New("expired")
	}
	if nbf, ok := claims["nbf"].(float64); ok && nbf > float64(now.Unix()) {
		return errors.New("not yet valid")
	}
	return nil
}

// consumeAssertion is consumeClientAssertion: the audience, the lifetime, and a jti that is used once.
func (s *Service) consumeAssertion(ctx context.Context, namespace string, claims map[string]any, accepted []string) error {
	audience := ""
	for _, a := range audiences(claims["aud"]) {
		if slices.Contains(accepted, a) {
			audience = a
			break
		}
	}
	if audience == "" {
		return assertionFailure("client assertion aud does not match the endpoint")
	}
	now := s.now().Unix()
	exp, ok := claims["exp"].(float64)
	switch {
	case !ok:
		return assertionFailure("client assertion must include exp claim")
	case int64(exp) <= now:
		return assertionFailure("client assertion has expired")
	case int64(exp)-now > assertionMaxLifetime:
		return assertionFailure("client assertion exp is too far in the future (max 300s)")
	}
	if iat, ok := claims["iat"].(float64); ok && now-int64(iat) > assertionMaxLifetime {
		return assertionFailure("client assertion iat is too far in the past (max 300s)")
	}
	jti, _ := claims["jti"].(string)
	if jti == "" {
		return assertionFailure("client assertion must include jti claim")
	}
	digest := sha256.Sum256([]byte(namespace + ":" + jti))
	id := base64.RawURLEncoding.EncodeToString(digest[:24])
	var fresh bool
	if err := s.write(ctx, func(ctx context.Context, tx db.Unscoped) (err error) {
		fresh, err = insertAssertionTx(ctx, tx, id, time.Unix(int64(exp), 0))
		return err
	}); err != nil {
		return err
	}
	if !fresh {
		return assertionFailure("client assertion jti has already been used")
	}
	return nil
}

// clientKeys returns the public keys of a client: its stored key set, or the one at its jwks_uri (kept five minutes;
// force reads it again, for a key that was rotated).
func (s *Service) clientKeys(ctx context.Context, client *GetClientRow, force bool) (jose.JSONWebKeySet, error) {
	var set jose.JSONWebKeySet
	if client.Jwks != nil {
		return set, json.Unmarshal([]byte(*client.Jwks), &set)
	}
	if client.JwksUri == nil {
		return set, assertionFailure("client has no JWKS configured")
	}
	if err := s.checkKeysURI(client); err != nil {
		return set, err
	}
	cacheKey := ptrOr(client.ClientDiscoveryID) + ":" + *client.JwksUri
	s.keySets.mu.Lock()
	cached, ok := s.keySets.sets[cacheKey]
	s.keySets.mu.Unlock()
	if ok && !force && s.now().Sub(cached.fetched) < jwksCacheTTL {
		return cached.set, nil
	}
	failed := assertionFailure("failed to fetch client JWKS")
	if s.fetch == nil {
		return set, failed
	}
	body, _, err := s.fetch(ctx, *client.JwksUri, FetchJWKS)
	if err != nil || parseJWKS(body) != nil || json.Unmarshal(body, &set) != nil {
		if ok && s.now().Sub(cached.fetched) < 2*jwksCacheTTL {
			return cached.set, nil
		}
		return jose.JSONWebKeySet{}, failed
	}
	s.keySets.mu.Lock()
	if s.keySets.sets == nil || len(s.keySets.sets) >= 500 {
		s.keySets.sets = map[string]cachedKeys{}
	}
	s.keySets.sets[cacheKey] = cachedKeys{set: set, fetched: s.now()}
	s.keySets.mu.Unlock()
	return set, nil
}

func ptrOr(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

// checkKeysURI is validateJwksUri: https, no credentials or fragment, a public host, and the origin of the client id (a
// document client) or of this server.
func (s *Service) checkKeysURI(client *GetClientRow) error {
	raw := *client.JwksUri
	u, err := url.Parse(raw)
	switch {
	case err != nil:
		return assertionFailure("failed to fetch client JWKS")
	case u.Scheme != "https":
		return assertionFailure("jwks_uri must use HTTPS")
	case u.User != nil:
		return assertionFailure("jwks_uri must not contain credentials")
	case strings.Contains(raw, "#"):
		return assertionFailure("jwks_uri must not include a fragment component")
	case !publicHostName(u.Hostname()):
		return assertionFailure("jwks_uri must not point to a private or reserved address")
	}
	if id, err := url.Parse(client.ClientID); err == nil && client.ClientDiscoveryID != nil && originOf(id) == originOf(u) {
		return nil
	}
	if originText(s.id.Base()) == originOf(u) {
		return nil
	}
	return assertionFailure("client jwks_uri is not trusted")
}
