// Package oauth is the OAuth 2.1 authorization server for MCP clients, on the tables of the better-auth
// oauth-provider and jwt plugins (so the TypeScript and the Go server share one database and one set of tokens):
// authorize, consent, token, revoke and the signing keys; client registration (dynamic and by metadata document);
// the discovery documents; the consent screens; and the check of an access token on the MCP endpoint.
package oauth

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"math/big"
	"net/netip"
	"net/url"
	"regexp"
	"slices"
	"sort"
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

// ParseEnv reads and validates the OAuth switches of the environment; it refuses a value that would silently change the policy.
func ParseEnv(lookup func(string) (string, bool)) (Config, error) {
	get := func(name string) string { v, _ := lookup(name); return v }
	var errs []error
	sw := func(name string) bool {
		switch strings.ToLower(strings.TrimSpace(get(name))) {
		case "", "on":
			return true
		case "off":
			return false
		}
		errs = append(errs, fmt.Errorf("%s must be \"on\" or \"off\" (got %q)", name, get(name)))
		return true
	}
	hosts := func(name string, def []string, set bool) []string {
		raw := strings.TrimSpace(get(name))
		if !set || raw == "" {
			if set {
				return nil
			}
			return def
		}
		var out []string
		for _, item := range strings.Split(raw, ",") {
			h := strings.ToLower(strings.TrimSpace(item))
			if u, err := url.Parse("https://" + h); h == "" || err != nil || u.Host != h {
				errs = append(errs, fmt.Errorf("%s must be a comma separated list of host names, without scheme, port or path (got %q)", name, strings.TrimSpace(item)))
				continue
			}
			out = append(out, h)
		}
		return out
	}
	cfg := Config{ClientIdleDays: 90}
	cfg.Enabled, cfg.CIMD, cfg.DCR = sw("CTXFLOW_OAUTH"), sw("CTXFLOW_OAUTH_CIMD"), sw("CTXFLOW_OAUTH_DCR")
	cfg.CIMDHosts = hosts("CTXFLOW_OAUTH_CIMD_HOSTS", nil, true)
	_, redirectSet := lookup("CTXFLOW_OAUTH_REDIRECT_HOSTS")
	cfg.DCRRedirectHosts = hosts("CTXFLOW_OAUTH_REDIRECT_HOSTS", defaultRedirectHosts, redirectSet)
	if idle := strings.TrimSpace(get("CTXFLOW_OAUTH_CLIENT_IDLE_DAYS")); idle != "" {
		n, err := strconv.Atoi(idle)
		if err != nil || n < 1 || n > 3650 {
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

// Signed query: the authorization parameters, an expiry, the time it was signed and a mark that the post-login step
// is done for one session, with an HMAC over the canonical text. It is the state of the flow between the pages, so
// the server keeps none.
const (
	paramSig      = "sig"
	paramExp      = "exp"
	paramIssued   = "ba_iat"
	paramPostDone = "ba_pl"
)

func canonical(v url.Values) string {
	keys := make([]string, 0, len(v))
	for k := range v {
		if k != paramSig {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	var parts []string
	for _, k := range keys {
		for _, item := range v[k] {
			parts = append(parts, url.QueryEscape(k)+"="+url.QueryEscape(item))
		}
	}
	return strings.Join(parts, "&")
}

func mac(secret, text string) string {
	h := hmac.New(sha256.New, []byte(secret))
	h.Write([]byte(text))
	return base64.StdEncoding.EncodeToString(h.Sum(nil))
}

// SignQuery returns the encoded signed query of the authorization parameters; postDoneFor is the session id for
// which the post-login step is done ("" for none).
func SignQuery(secret string, params url.Values, postDoneFor string, now time.Time) string {
	v := url.Values{}
	for k, items := range params {
		if k != paramSig && k != paramExp && k != paramIssued && k != paramPostDone {
			v[k] = slices.Clone(items)
		}
	}
	v.Set(paramExp, strconv.FormatInt(now.Add(codeTTL).Unix(), 10))
	v.Set(paramIssued, strconv.FormatInt(now.UnixMilli(), 10))
	if postDoneFor != "" {
		v.Set(paramPostDone, postDoneFor)
	}
	v.Set(paramSig, mac(secret, canonical(v)))
	return v.Encode()
}

// SignedQuery is a verified query: the authorization parameters and the session the post-login step was done for.
type SignedQuery struct {
	Params      url.Values
	PostDoneFor string
}

// VerifyQuery checks the signature and the expiry of a signed query.
func VerifyQuery(secret, raw string, now time.Time) (SignedQuery, bool) {
	v, err := url.ParseQuery(raw)
	if err != nil {
		return SignedQuery{}, false
	}
	sig := v.Get(paramSig)
	if sig == "" || subtle.ConstantTimeCompare([]byte(sig), []byte(mac(secret, canonical(v)))) != 1 {
		return SignedQuery{}, false
	}
	exp, err := strconv.ParseInt(v.Get(paramExp), 10, 64)
	if err != nil || exp < now.Unix() {
		return SignedQuery{}, false
	}
	out := SignedQuery{Params: url.Values{}, PostDoneFor: v.Get(paramPostDone)}
	for k, items := range v {
		if k != paramSig && k != paramExp && k != paramIssued && k != paramPostDone {
			out.Params[k] = items
		}
	}
	return out, true
}

// Redirect addresses of the clients.

func isLoopbackHost(h string) bool {
	return h == "localhost" || h == "[::1]" || regexp.MustCompile(`^127(\.\d{1,3}){3}$`).MatchString(h)
}

func hostOf(u *url.URL) string {
	if strings.Contains(u.Hostname(), ":") {
		return "[" + u.Hostname() + "]"
	}
	return u.Hostname()
}

// RedirectRegistered reports whether redirect is one the client registered: an exact match, or the same loopback
// address and path on another port (RFC 8252 section 7.3).
func RedirectRegistered(registered []string, redirect string) bool {
	if slices.Contains(registered, redirect) {
		return true
	}
	target, err := url.Parse(redirect)
	if err != nil || target.Scheme != "http" || !isLoopbackHost(hostOf(target)) {
		return false
	}
	for _, r := range registered {
		known, err := url.Parse(r)
		if err == nil && known.Scheme == "http" && hostOf(known) == hostOf(target) && known.Path == target.Path && known.RawQuery == target.RawQuery {
			return true
		}
	}
	return false
}

// Origin is how a client got registered.
type Origin string

// The origins of a client.
const (
	OriginCIMD Origin = "cimd"
	OriginCLI  Origin = "cli"
	OriginDCR  Origin = "dcr"
)

// OriginOf tells how a stored client registered: by its discovery id, by the CLI mark in its metadata, or itself.
func OriginOf(discoveryID *string, metadata []byte) Origin {
	if discoveryID != nil {
		return OriginCIMD
	}
	if strings.Contains(strings.ReplaceAll(string(metadata), " ", ""), `"registration":"cli"`) {
		return OriginCLI
	}
	return OriginDCR
}

// ClientIDHost is the host of a CIMD client id (what "verified by domain" vouches for); nil for another client.
func ClientIDHost(clientID string, o Origin) *string {
	if o != OriginCIMD {
		return nil
	}
	u, err := url.Parse(clientID)
	if err != nil {
		return nil
	}
	return &u.Host
}

// RedirectsBound reports whether every redirect of a CIMD client is on the origin of its client id (loopback http
// excepted); true for any other client.
func RedirectsBound(clientID string, o Origin, redirects []string) bool {
	if o != OriginCIMD {
		return true
	}
	c, err := url.Parse(clientID)
	if err != nil {
		return false
	}
	for _, r := range redirects {
		u, err := url.Parse(r)
		if err != nil {
			return false
		}
		if u.Scheme == "http" && isLoopbackHost(hostOf(u)) {
			continue
		}
		if u.Scheme != c.Scheme || u.Host != c.Host {
			return false
		}
	}
	return true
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

// DCRInput is the body of a registration request, as far as the rules read it.
type DCRInput struct {
	Raw map[string]any
}

var dcrForbidden = []string{"jwks", "jwks_uri", "software_statement", "backchannel_logout_uri", "backchannel_logout_session_required",
	"post_logout_redirect_uris", "subject_type", "dpop_bound_access_tokens"}

var dcrTextLimits = map[string]int{"client_name": maxTextLength, "software_id": maxTextLength, "software_version": maxTextLength,
	"client_uri": maxURILength, "logo_uri": maxURILength, "tos_uri": maxURILength, "policy_uri": maxURILength}

func stringList(v any) ([]string, bool) {
	items, ok := v.([]any)
	if !ok {
		return nil, false
	}
	out := make([]string, len(items))
	for i, item := range items {
		s, ok := item.(string)
		if !ok {
			return nil, false
		}
		out[i] = s
	}
	return out, true
}

func allowedDCRRedirect(raw string, httpsHosts []string) bool {
	u, err := url.Parse(raw)
	if err != nil || u.User != nil || strings.Contains(raw, "#") {
		return false
	}
	switch u.Scheme {
	case "http":
		h := hostOf(u)
		return h == "localhost" || h == "127.0.0.1" || h == "[::1]"
	case "https":
		return u.Port() == "" && slices.Contains(httpsHosts, u.Hostname())
	}
	return false
}

// NewClient is a client to store.
type NewClient struct {
	Name, URI, Icon, TOS, Policy, SoftwareID, SoftwareVersion *string
	Contacts                                                  []string
	RedirectURIs, GrantTypes, ResponseTypes, Scopes           []string
	AuthMethod                                                string
	AppType                                                   *string
}

// LimitDynamicRegistration checks the body of a dynamic registration (RFC 7591) and returns the client to store:
// only public clients, only the code and refresh grants, a redirect that allowedDCRRedirect accepts, no key
// material, and bounded text. `metadata` is dropped, so a client cannot claim to come from the CLI.
func LimitDynamicRegistration(body map[string]any, httpsHosts []string) (NewClient, *Refusal) {
	bad := func(code, text string) (NewClient, *Refusal) { return NewClient{}, refuse(code, text) }
	if m, ok := body["token_endpoint_auth_method"]; ok && m != "none" {
		return bad("invalid_client_metadata", `only public clients register themselves: token_endpoint_auth_method must be "none"`)
	}
	for _, key := range dcrForbidden {
		if _, ok := body[key]; ok {
			return bad("invalid_client_metadata", key+" is not accepted in a dynamic registration")
		}
	}
	grants := []string{"authorization_code"}
	if g, ok := body["grant_types"]; ok {
		list, ok := stringList(g)
		if !ok || len(list) == 0 || slices.ContainsFunc(list, func(s string) bool { return s != "authorization_code" && s != "refresh_token" }) {
			return bad("invalid_client_metadata", "grant_types may only be authorization_code and refresh_token")
		}
		grants = list
	}
	redirects, ok := stringList(body["redirect_uris"])
	if !ok || len(redirects) == 0 || len(redirects) > maxRedirectURIs {
		return bad("invalid_redirect_uri", fmt.Sprintf("redirect_uris must list from 1 to %d URIs", maxRedirectURIs))
	}
	if slices.ContainsFunc(redirects, func(r string) bool { return !allowedDCRRedirect(r, httpsHosts) }) {
		return bad("invalid_redirect_uri", "a redirect URI must be http on localhost, 127.0.0.1 or [::1] (any port), or https on a host this server allows")
	}
	texts := map[string]*string{}
	for key, limit := range dcrTextLimits {
		if v, ok := body[key]; ok {
			s, isText := v.(string)
			if !isText {
				return bad("invalid_client_metadata", key+" must be a string")
			}
			if len(s) > limit {
				return bad("invalid_client_metadata", fmt.Sprintf("%s is longer than %d characters", key, limit))
			}
			texts[key] = &s
		}
	}
	var contacts []string
	if c, ok := body["contacts"]; ok {
		list, isList := stringList(c)
		if !isList || len(list) > maxContacts || slices.ContainsFunc(list, func(s string) bool { return len(s) > maxContactLen }) {
			return bad("invalid_client_metadata", fmt.Sprintf("contacts lists at most %d values of %d characters", maxContacts, maxContactLen))
		}
		contacts = list
	}
	if s, ok := body["scope"].(string); ok {
		for _, sc := range strings.Fields(s) {
			if !slices.Contains(supportedScopes, sc) {
				return bad("invalid_client_metadata", "scope "+sc+" is not allowed")
			}
		}
	}
	appType := "web"
	for _, r := range redirects {
		if u, _ := url.Parse(r); u != nil && u.Scheme == "http" {
			appType = "native"
		}
	}
	if t, ok := body["application_type"].(string); ok && (t == "web" || t == "native") {
		appType = t
	}
	return NewClient{
		Name: texts["client_name"], URI: texts["client_uri"], Icon: texts["logo_uri"], TOS: texts["tos_uri"], Policy: texts["policy_uri"],
		SoftwareID: texts["software_id"], SoftwareVersion: texts["software_version"], Contacts: contacts,
		RedirectURIs: redirects, GrantTypes: grants, ResponseTypes: []string{"code"}, Scopes: slices.Clone(supportedScopes),
		AuthMethod: "none", AppType: &appType,
	}, nil
}

// AuthServerMetadata is the RFC 8414 document of the server.
func AuthServerMetadata(id Identity, cfg Config) map[string]any {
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
// shared, documentation, benchmarking, multicast or reserved ranges.
func PublicAddr(addr netip.Addr) bool {
	addr = addr.Unmap()
	if !addr.IsValid() || addr.IsLoopback() || addr.IsPrivate() || addr.IsLinkLocalUnicast() || addr.IsLinkLocalMulticast() ||
		addr.IsInterfaceLocalMulticast() || addr.IsMulticast() || addr.IsUnspecified() {
		return false
	}
	for _, p := range nonPublic {
		if p.Contains(addr) {
			return false
		}
	}
	return true
}

var nonPublic = func() []netip.Prefix {
	var out []netip.Prefix
	for _, s := range []string{"0.0.0.0/8", "100.64.0.0/10", "192.0.0.0/24", "192.0.2.0/24", "198.18.0.0/15", "198.51.100.0/24",
		"203.0.113.0/24", "240.0.0.0/4", "255.255.255.255/32", "64:ff9b::/96", "100::/64", "2001:db8::/32", "2001::/23", "2002::/16", "fec0::/10"} {
		out = append(out, netip.MustParsePrefix(s))
	}
	return out
}()

// CIMDClientURL checks the client id of a metadata document client: https, no credentials, no fragment, an explicit
// path without dot segments and a public host (never a name of the local network, nor a private address).
func CIMDClientURL(raw string) (*url.URL, bool) {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.User != nil || u.Fragment != "" || strings.Contains(raw, "#") || u.Host == "" {
		return nil, false
	}
	if u.Path == "" || u.Path == "/" {
		return nil, false
	}
	for _, seg := range strings.Split(u.EscapedPath(), "/") {
		if seg == "." || seg == ".." || strings.EqualFold(seg, "%2e") || strings.EqualFold(seg, "%2e%2e") {
			return nil, false
		}
	}
	if !publicHostName(u.Hostname()) {
		return nil, false
	}
	return u, true
}

func publicHostName(host string) bool {
	h := strings.ToLower(strings.TrimSuffix(host, "."))
	if h == "" || h == "localhost" || strings.HasSuffix(h, ".localhost") || strings.HasSuffix(h, ".local") ||
		strings.HasSuffix(h, ".internal") || !strings.Contains(h, ".") && !strings.Contains(h, ":") {
		return false
	}
	if addr, err := netip.ParseAddr(h); err == nil {
		return PublicAddr(addr)
	}
	return true
}

// CIMDDocument is the metadata document of a client, validated.
type CIMDDocument struct {
	NewClient
}

// ParseCIMDDocument validates the document published at clientID (profile mcp-2026-07-28): the same client id, a
// name, redirects, a method that needs no shared secret, and public https or http addresses for its links.
func ParseCIMDDocument(clientID string, body map[string]any) (CIMDDocument, error) {
	if id, _ := body["client_id"].(string); id != clientID {
		return CIMDDocument{}, errors.New("client_id of the document differs from its URL")
	}
	name, _ := body["client_name"].(string)
	if strings.TrimSpace(name) == "" {
		return CIMDDocument{}, errors.New("client_name is required")
	}
	redirects, ok := stringList(body["redirect_uris"])
	if !ok || len(redirects) == 0 {
		return CIMDDocument{}, errors.New("redirect_uris is required")
	}
	method := "none"
	if m, ok := body["token_endpoint_auth_method"]; ok {
		method, _ = m.(string)
		if method != "none" && method != "private_key_jwt" {
			return CIMDDocument{}, errors.New("token_endpoint_auth_method must be none or private_key_jwt")
		}
	}
	for _, key := range []string{"client_secret", "client_secret_expires_at"} {
		if _, ok := body[key]; ok {
			return CIMDDocument{}, errors.New(key + " is not allowed in a metadata document")
		}
	}
	links := map[string]*string{}
	for _, key := range []string{"client_uri", "logo_uri", "tos_uri", "policy_uri"} {
		v, ok := body[key]
		if !ok {
			continue
		}
		s, _ := v.(string)
		u, err := url.Parse(s)
		if err != nil || (u.Scheme != "https" && u.Scheme != "http") || !publicHostName(u.Hostname()) {
			return CIMDDocument{}, errors.New(key + " must be an http or https address on a public host")
		}
		links[key] = &s
	}
	grants := []string{"authorization_code"}
	if g, ok := stringList(body["grant_types"]); ok && len(g) > 0 {
		grants = g
	}
	scopes := slices.Clone(supportedScopes)
	if s, ok := body["scope"].(string); ok && strings.TrimSpace(s) != "" {
		var keep []string
		for _, sc := range strings.Fields(s) {
			if slices.Contains(supportedScopes, sc) {
				keep = append(keep, sc)
			}
		}
		if len(keep) > 0 {
			scopes = keep
		}
	}
	var contacts []string
	if c, ok := stringList(body["contacts"]); ok {
		contacts = c
	}
	return CIMDDocument{NewClient{
		Name: &name, URI: links["client_uri"], Icon: links["logo_uri"], TOS: links["tos_uri"], Policy: links["policy_uri"],
		Contacts: contacts, RedirectURIs: redirects, GrantTypes: grants, ResponseTypes: []string{"code"}, Scopes: scopes, AuthMethod: method,
	}}, nil
}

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
