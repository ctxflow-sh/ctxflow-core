// Package oauth is the OAuth 2.1 authorization server for MCP clients, on the tables of the better-auth
// oauth-provider and jwt plugins (so the TypeScript and the Go server share one database and one set of tokens):
// authorize, consent, token, revoke and the signing keys; client registration (dynamic and by metadata document);
// the discovery documents; the consent screens; and the check of an access token on the MCP endpoint.
package oauth

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"regexp"
	"strconv"
	"strings"
	"time"

	"golang.org/x/crypto/chacha20poly1305"
)

// The scopes of the server, the lifetimes of its tokens and the paths of its pages.
const (
	ScopeMCP     = "mcp"
	ScopeOffline = "offline_access"
	// ConsentPath is the page of the SPA where the user approves a client.
	ConsentPath = "/oauth/consent"
	loginPath   = "/login"
	// AccessTokenTTL is the life of an access token.
	AccessTokenTTL = 900 * time.Second
	// RefreshTokenTTL is the life of a refresh token.
	RefreshTokenTTL = 30 * 24 * time.Hour
	// ReuseInterval is the window in which a rotated refresh token answers a retry with the stored response.
	ReuseInterval = 30 * time.Second
	codeTTL       = 600 * time.Second
	// JWTType is the `typ` header of an access token (RFC 9068).
	JWTType = "at+jwt"
	// DCRMaxPerHour and DCRMaxClients bound the self registration of clients.
	DCRMaxPerHour = 100
	DCRMaxClients = 5000
	// CIMDDefaultTTL is how long a client document is trusted when the response names no cache lifetime.
	CIMDDefaultTTL = 60 * time.Minute

	maxRedirectURIs = 5
	maxTextLength   = 200
	maxURILength    = 2048
	maxContacts     = 5
	maxContactLen   = 320
	// CIMDMaxBytes is the largest client document read.
	CIMDMaxBytes = 5 * 1024
)

var supportedScopes = []string{ScopeMCP, ScopeOffline}

// Config is what the operator switched on (CTXFLOW_OAUTH*).
type Config struct {
	// Enabled is the master switch (CTXFLOW_OAUTH).
	Enabled bool
	// CIMD turns on the clients that publish their own metadata document, limited to Hosts when it is not empty.
	CIMD      bool
	CIMDHosts []string
	// DCR turns on the registration endpoint; DCRRedirectHosts are the https hosts a dynamic client may redirect to.
	DCR              bool
	DCRRedirectHosts []string
	// ClientIdleDays is how long a self registered client may go unused before the sweep deletes it.
	ClientIdleDays int
}

var defaultRedirectHosts = []string{"claude.ai", "chatgpt.com", "www.cursor.com"}

var hostName = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]*[a-z0-9])?(\.[a-z0-9]([a-z0-9-]*[a-z0-9])?)*$`)

// parseSwitch reads an on/off variable; an unset or empty one is on.
func parseSwitch(name, raw string) (bool, error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", "on":
		return true, nil
	case "off":
		return false, nil
	}
	return true, fmt.Errorf("%s must be \"on\" or \"off\" (got %q)", name, raw)
}

// parseHosts reads a comma separated list of bare host names, lowercase.
func parseHosts(name, raw string) ([]string, error) {
	if strings.TrimSpace(raw) == "" {
		return nil, nil
	}
	var out []string
	for _, item := range strings.Split(raw, ",") {
		h := strings.ToLower(strings.TrimSpace(item))
		if !hostName.MatchString(h) {
			return nil, fmt.Errorf("%s must be a comma separated list of host names, without scheme, port or path (got %q)", name, strings.TrimSpace(item))
		}
		out = append(out, h)
	}
	return out, nil
}

// ParseEnv reads and validates the OAuth switches of the environment; it refuses a value that would silently change the policy.
func ParseEnv(lookup func(string) (string, bool)) (Config, error) {
	get := func(name string) string { v, _ := lookup(name); return v }
	var errs []error
	keep := func(v bool, err error) bool {
		errs = append(errs, err)
		return v
	}
	cfg := Config{ClientIdleDays: 90, DCRRedirectHosts: defaultRedirectHosts}
	cfg.Enabled = keep(parseSwitch("CTXFLOW_OAUTH", get("CTXFLOW_OAUTH")))
	cfg.CIMD = keep(parseSwitch("CTXFLOW_OAUTH_CIMD", get("CTXFLOW_OAUTH_CIMD")))
	cfg.DCR = keep(parseSwitch("CTXFLOW_OAUTH_DCR", get("CTXFLOW_OAUTH_DCR")))
	var err error
	cfg.CIMDHosts, err = parseHosts("CTXFLOW_OAUTH_CIMD_HOSTS", get("CTXFLOW_OAUTH_CIMD_HOSTS"))
	errs = append(errs, err)
	if _, set := lookup("CTXFLOW_OAUTH_REDIRECT_HOSTS"); set {
		cfg.DCRRedirectHosts, err = parseHosts("CTXFLOW_OAUTH_REDIRECT_HOSTS", get("CTXFLOW_OAUTH_REDIRECT_HOSTS"))
		errs = append(errs, err)
	}
	if idle := strings.TrimSpace(get("CTXFLOW_OAUTH_CLIENT_IDLE_DAYS")); idle != "" {
		n, convErr := strconv.Atoi(idle)
		if convErr != nil || n < 1 || n > 3650 {
			errs = append(errs, fmt.Errorf("CTXFLOW_OAUTH_CLIENT_IDLE_DAYS must be a whole number of days from 1 to 3650 (got %q)", idle))
		} else {
			cfg.ClientIdleDays = n
		}
	}
	return cfg, errors.Join(errs...)
}

// Identity is the issuer and the one protected resource of the instance.
type Identity struct {
	Issuer      string
	MCPResource string
	base        string
}

// NewIdentity returns the identity of the instance served at baseURL (BETTER_AUTH_URL).
func NewIdentity(baseURL string) Identity {
	base := strings.TrimRight(baseURL, "/")
	return Identity{Issuer: base + "/api/auth", MCPResource: base + "/api/v1/mcp", base: base}
}

// Base is the public origin of the instance.
func (i Identity) Base() string { return i.base }

// ResourceMetadataURL is the address of the protected resource document of the MCP endpoint (RFC 9728).
func (i Identity) ResourceMetadataURL() string {
	return i.base + "/.well-known/oauth-protected-resource/api/v1/mcp"
}

// Challenge is the WWW-Authenticate value of a refused MCP request: it points at the resource metadata, and names
// invalid_token when a token was sent and refused. With OAuth off it is a plain Bearer challenge.
func Challenge(enabled bool, id Identity, tokenSent bool) string {
	if !enabled {
		return "Bearer"
	}
	value := `Bearer resource_metadata="` + id.ResourceMetadataURL() + `"`
	if tokenSent {
		value = `Bearer error="invalid_token", resource_metadata="` + id.ResourceMetadataURL() + `"`
	}
	return value
}

// Hash is the storage hash of a token, a code or a client secret: SHA-256, base64url without padding.
func Hash(value string) string {
	sum := sha256.Sum256([]byte(value))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

// Alphabets of generated values.
const (
	Letters      = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ"
	Alphanumeric = Letters + "0123456789"
)

// Random returns n random characters of alphabet.
func Random(n int, alphabet string) (string, error) {
	out := make([]byte, n)
	limit := big.NewInt(int64(len(alphabet)))
	for i := range out {
		v, err := rand.Int(rand.Reader, limit)
		if err != nil {
			return "", fmt.Errorf("random: %w", err)
		}
		out[i] = alphabet[v.Int64()]
	}
	return string(out), nil
}

func symmetricKey(secret string) []byte {
	sum := sha256.Sum256([]byte(secret))
	return sum[:]
}

var envelope = regexp.MustCompile(`^\$ba\$\d+\$`)

// Decrypt reads the output of better-auth symmetricEncrypt: hex(nonce24 || ciphertext), optionally `$ba$<v>$` prefixed.
func Decrypt(secret, data string) (string, error) {
	data = envelope.ReplaceAllString(data, "")
	raw, err := hex.DecodeString(data)
	if err != nil {
		return "", fmt.Errorf("decrypt: %w", err)
	}
	aead, err := chacha20poly1305.NewX(symmetricKey(secret))
	if err != nil {
		return "", fmt.Errorf("decrypt: %w", err)
	}
	if len(raw) < aead.NonceSize() {
		return "", errors.New("decrypt: ciphertext too short")
	}
	plain, err := aead.Open(nil, raw[:aead.NonceSize()], raw[aead.NonceSize():], nil)
	if err != nil {
		return "", fmt.Errorf("decrypt: %w", err)
	}
	return string(plain), nil
}

// Encrypt is the inverse of Decrypt (no envelope, as better-auth writes with a string secret).
func Encrypt(secret, data string) (string, error) {
	aead, err := chacha20poly1305.NewX(symmetricKey(secret))
	if err != nil {
		return "", fmt.Errorf("encrypt: %w", err)
	}
	nonce := make([]byte, aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return "", fmt.Errorf("encrypt: %w", err)
	}
	return hex.EncodeToString(aead.Seal(nonce, nonce, []byte(data), nil)), nil
}

// Refusal is an error of the OAuth wire (RFC 6749 5.2): a status, an error code and a description. Challenge asks for
// a WWW-Authenticate header with that value.
type Refusal struct {
	Status      int
	Code        string
	Description string
	Challenge   string
}

// Error implements error.
func (r *Refusal) Error() string { return r.Code + ": " + r.Description }

// refuse is a 400 refusal.
func refuse(code, description string) *Refusal {
	return &Refusal{Status: 400, Code: code, Description: description}
}

// AuthServerMetadata is the RFC 8414 document of the server: the document of @better-auth/oauth-provider
// (metadata.ts authServerMetadata) without what this server does not serve (see trimAuthServerMetadata in the
// TypeScript server).
func AuthServerMetadata(id Identity, cfg Config) map[string]any {
	// private_key_jwt stays only when CIMD is on: a CIMD client may publish keys, a dynamic or CLI client never has any
	// (trimAuthServerMetadata in the TypeScript server).
	methods := []string{"none", "client_secret_basic", "client_secret_post"}
	if cfg.CIMD {
		methods = append(methods, "private_key_jwt")
	}
	doc := map[string]any{
		"scopes_supported":                               supportedScopes,
		"issuer":                                         id.Issuer,
		"authorization_endpoint":                         id.Issuer + "/oauth2/authorize",
		"token_endpoint":                                 id.Issuer + "/oauth2/token",
		"jwks_uri":                                       id.Issuer + "/jwks",
		"revocation_endpoint":                            id.Issuer + "/oauth2/revoke",
		"response_types_supported":                       []string{"code"},
		"response_modes_supported":                       []string{"query"},
		"grant_types_supported":                          []string{"authorization_code", "refresh_token"},
		"token_endpoint_auth_methods_supported":          methods,
		"revocation_endpoint_auth_methods_supported":     methods[1:],
		"code_challenge_methods_supported":               []string{"S256"},
		"authorization_response_iss_parameter_supported": true,
		"subject_types_supported":                        []string{"public"},
	}
	if cfg.DCR {
		doc["registration_endpoint"] = id.Issuer + "/oauth2/register"
	}
	if cfg.CIMD {
		doc["client_id_metadata_document_supported"] = true
		doc["token_endpoint_auth_signing_alg_values_supported"] = assertionAlgorithms
		doc["revocation_endpoint_auth_signing_alg_values_supported"] = assertionAlgorithms
	}
	return doc
}

// ProtectedResourceMetadata is the RFC 9728 document of the MCP endpoint.
func ProtectedResourceMetadata(id Identity) map[string]any {
	return map[string]any{
		"resource":                 id.MCPResource,
		"authorization_servers":    []string{id.Issuer},
		"scopes_supported":         []string{ScopeMCP},
		"bearer_methods_supported": []string{"header"},
	}
}

// Claims are what the server reads from a verified access token.
type Claims struct {
	UserID, ClientID, OrganizationID string
	Scopes                           []string
}

// PublicAddr reports whether addr is a public, routable address: none of the loopback, private, link-local,

// MaxAge is the cache lifetime a response allows (Cache-Control max-age), or def when it names none.
func MaxAge(cacheControl string, def time.Duration) time.Duration {
	for _, part := range strings.Split(cacheControl, ",") {
		k, v, _ := strings.Cut(strings.TrimSpace(part), "=")
		if strings.EqualFold(k, "max-age") {
			if n, err := strconv.Atoi(strings.Trim(v, `"`)); err == nil && n >= 0 {
				return time.Duration(n) * time.Second
			}
		}
		if strings.EqualFold(k, "no-store") || strings.EqualFold(k, "no-cache") {
			return 0
		}
	}
	return def
}

// CIMDMetadata is the `metadata` of a document client: how long its document may be kept (Cache-Control max-age of the
// response, at most CIMDDefaultTTL), in seconds.
func CIMDMetadata(ttl time.Duration) []byte {
	return []byte(`{"cimd_ttl":` + strconv.Itoa(int(min(ttl, CIMDDefaultTTL).Seconds())) + `}`)
}

// CIMDTTL reads the lifetime a document client was stored with; CIMDDefaultTTL when it names none.
func CIMDTTL(metadata []byte) time.Duration {
	var m struct {
		TTL *int `json:"cimd_ttl"`
	}
	if json.Unmarshal(metadata, &m) != nil || m.TTL == nil || *m.TTL < 0 {
		return CIMDDefaultTTL
	}
	return min(time.Duration(*m.TTL)*time.Second, CIMDDefaultTTL)
}

// ParsePrompt reads the `prompt` parameter as the authorization query schema of @better-auth/oauth-provider does
// (authorizationPromptSchema): space separated values from none, consent, login, create and select_account, at least
// one, and none alone. The error text is the one of the plugin.
func ParsePrompt(raw string) (map[string]bool, error) {
	set := map[string]bool{}
	for _, token := range strings.Split(raw, " ") {
		token = strings.TrimSpace(token)
		switch token {
		case "":
		case "none", "consent", "login", "create", "select_account":
			set[token] = true
		default:
			return nil, fmt.Errorf("prompt: unsupported prompt value: %s", token)
		}
	}
	switch {
	case len(set) == 0:
		return nil, errors.New("prompt: prompt must include at least one value")
	case set["none"] && len(set) > 1:
		return nil, errors.New("prompt: prompt=none cannot be combined with other prompt values")
	}
	return set, nil
}

// ParseMaxAge reads `max_age` (maxAgeSchema): a non-negative whole number of seconds.
func ParseMaxAge(raw string) (int, error) {
	n, err := strconv.Atoi(strings.TrimSpace(raw))
	if err != nil || n < 0 {
		return 0, errors.New("max_age: max_age must be a non-negative integer")
	}
	return n, nil
}

// WithinMaxAge is isWithinMaxAge of the plugin: true when no more than maxAge seconds passed since the user signed in.
func WithinMaxAge(signedIn time.Time, maxAge int, now time.Time) bool {
	return maxAge != 0 && now.Sub(signedIn) <= time.Duration(maxAge)*time.Second
}
