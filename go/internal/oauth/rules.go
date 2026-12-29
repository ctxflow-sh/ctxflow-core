// Package oauth is the OAuth 2.1 authorization server for MCP clients and for the built-in command line client, on the existing tables
// of the OAuth clients, signing keys and tokens (existing ones stay valid):
// authorize, consent, token, revoke and the signing keys; client registration (dynamic and by metadata document);
// the discovery documents; the consent screens; and the check of an access token on the MCP endpoint and on the API.
package oauth

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"golang.org/x/crypto/chacha20poly1305"
)

// The scopes of the server, the lifetimes of its tokens and the paths of its pages.
const (
	ScopeMCP = "mcp"
	// ScopeAPI opens the REST API; only the built-in client has it.
	ScopeAPI     = "api"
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

// supportedScopes are what a registered client may have and what the server metadata lists. ScopeAPI is not one of
// them: it belongs to the built-in client alone.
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
	// ConfirmEmail is true when the instance can mail: a user who has not confirmed the email may not approve a client.
	ConfirmEmail bool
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
	for item := range strings.SplitSeq(raw, ",") {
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

// Identity is the issuer and the protected resources of the instance.
type Identity struct {
	Issuer      string
	MCPResource string
	APIResource string
	base        string
}

// NewIdentity returns the identity of the instance served at baseURL (CTXFLOW_BASE_URL).
func NewIdentity(baseURL string) Identity {
	base := strings.TrimRight(baseURL, "/")
	return Identity{Issuer: base + "/api/auth", MCPResource: base + "/api/v1/mcp", APIResource: base + "/api/v1", base: base}
}

// Surface is a protected resource of the instance and the scope that opens it.
type Surface struct{ Resource, Scope string }

// accessScope is the scope a grant for resources needs in its consent: the one of the API when the API is one of
// them, else the one of the MCP endpoint.
func (i Identity) accessScope(resources []string) string {
	return i.surface(!slices.Contains(resources, i.APIResource)).Scope
}

// surface is the MCP endpoint (onMCP) or else the API.
func (i Identity) surface(onMCP bool) Surface {
	if onMCP {
		return Surface{i.MCPResource, ScopeMCP}
	}
	return Surface{i.APIResource, ScopeAPI}
}

// Base is the public origin of the instance.
func (i Identity) Base() string { return i.base }

// ResourceMetadataURL is the address of the protected resource document (RFC 9728) of the MCP endpoint (onMCP) or
// else of the API.
func (i Identity) ResourceMetadataURL(onMCP bool) string {
	return i.base + "/.well-known/oauth-protected-resource" + strings.TrimPrefix(i.surface(onMCP).Resource, i.base)
}

// Challenge is the WWW-Authenticate value of a refused request of the MCP endpoint (onMCP) or of the API: it points at
// the resource metadata, and names invalid_token when a token was sent and refused. With OAuth off it is a plain
// Bearer challenge.
func Challenge(enabled bool, id Identity, onMCP, tokenSent bool) string {
	if !enabled {
		return "Bearer"
	}
	value := `resource_metadata="` + id.ResourceMetadataURL(onMCP) + `"`
	if tokenSent {
		value = `error="invalid_token", ` + value
	}
	return "Bearer " + value
}

func symmetricKey(secret string) []byte {
	sum := sha256.Sum256([]byte(secret))
	return sum[:]
}

var envelope = regexp.MustCompile(`^\$ba\$\d+\$`)

// Decrypt reads the stored form of a secret: hex(nonce24 || ciphertext). Secrets stored by older releases carry a version prefix, which is dropped.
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

// Encrypt is the inverse of Decrypt (no envelope).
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

// RefusalError is an error of the OAuth wire (RFC 6749 5.2): a status, an error code and a description. Challenge asks for
// a WWW-Authenticate header with that value.
type RefusalError struct {
	Status      int
	Code        string
	Description string
	Challenge   string
}

// Error implements error.
func (r *RefusalError) Error() string { return r.Code + ": " + r.Description }

// refuse is a 400 refusal.
func refuse(code, description string) *RefusalError {
	return &RefusalError{Status: 400, Code: code, Description: description}
}

// AuthServerMetadata is the RFC 8414 authorization server metadata document, with only what this server serves.
func AuthServerMetadata(id Identity, cfg Config) map[string]any {
	// private_key_jwt stays only when CIMD is on: a CIMD client may publish keys, a dynamic or CLI client never has any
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

// ProtectedResourceMetadata is the RFC 9728 document of one protected resource.
func ProtectedResourceMetadata(id Identity, s Surface) map[string]any {
	return map[string]any{
		"resource":                 s.Resource,
		"authorization_servers":    []string{id.Issuer},
		"scopes_supported":         []string{s.Scope},
		"bearer_methods_supported": []string{"header"},
	}
}

// Claims are what the server reads from a verified access token.
type Claims struct {
	UserID, ClientID, OrganizationID string
	// ConsentID is the consent the token was issued under; empty for a token that names none.
	ConsentID string
	Scopes    []string
	ExpiresAt time.Time
}

// MaxAge is the cache lifetime a response allows (Cache-Control max-age), or def when it names none.
func MaxAge(cacheControl string, def time.Duration) time.Duration {
	for part := range strings.SplitSeq(cacheControl, ",") {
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

// ParsePrompt reads the `prompt` parameter of the authorization request: space separated values from none, consent,
// login, create and select_account, at least one, and none alone. The error text is part of the wire clients see.
func ParsePrompt(raw string) (map[string]bool, error) {
	set := map[string]bool{}
	for token := range strings.SplitSeq(raw, " ") {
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
