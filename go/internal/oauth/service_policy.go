package oauth

import (
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"net/url"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
)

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
	// IssuedAt is when the query was signed (zero when it says none).
	IssuedAt time.Time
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
	if ms, err := strconv.ParseInt(v.Get(paramIssued), 10, 64); err == nil {
		out.IssuedAt = time.UnixMilli(ms)
	}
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
	// Jwks is the key set text and JwksURI its address, for a private_key_jwt client (at most one is set).
	Jwks, JwksURI *string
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

var dotSegment = regexp.MustCompile(`(?i)/(?:\.|%2e)(?:\.|%2e)?(?:/|$|#|\?)`)

// ValidateClientIDURL is validateClientIdUrl of @better-auth/cimd: the client id of a metadata document client must be an
// https address with an explicit authority and path, no dot segments, fragment or credentials, on a public host. The
// text of the error is the one of the plugin.
func ValidateClientIDURL(raw string) (*url.URL, error) {
	if dotSegment.MatchString(raw) {
		return nil, errors.New("client_id URL MUST NOT contain dot segments")
	}
	if strings.Contains(raw, "#") {
		return nil, errors.New("client_id URL MUST NOT contain a fragment")
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme == "" {
		return nil, errors.New("client_id is not a valid URL")
	}
	if u.Scheme != "https" {
		return nil, errors.New("client_id URL must use HTTPS")
	}
	rest, ok := cutPrefixFold(raw, "https://")
	if !ok || strings.Contains(raw, `\`) {
		return nil, errors.New("client_id URL MUST use an explicit HTTPS authority form")
	}
	at := strings.IndexAny(rest, "/?#")
	switch {
	case at == 0:
		return nil, errors.New("client_id URL MUST use an explicit HTTPS authority form")
	case at < 0 || rest[at] != '/':
		return nil, errors.New("client_id URL MUST contain an explicit path component")
	case u.User != nil:
		return nil, errors.New("client_id URL MUST NOT contain credentials")
	case !publicHostName(u.Hostname()):
		return nil, errors.New("client_id URL must not target a private or reserved address")
	}
	return u, nil
}

func cutPrefixFold(s, prefix string) (string, bool) {
	if len(s) < len(prefix) || !strings.EqualFold(s[:len(prefix)], prefix) {
		return "", false
	}
	return s[len(prefix):], true
}

// CIMDClientURL is ValidateClientIDURL as a yes or no.
func CIMDClientURL(raw string) (*url.URL, bool) {
	u, err := ValidateClientIDURL(raw)
	return u, err == nil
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
	// TTL is how long the document may be kept, from the Cache-Control of its response.
	TTL time.Duration
}

// checkDCRMethods refuses the grants, the auth method and the key material a dynamic client may not use.
func checkDCRMethods(body map[string]any) ([]string, *Refusal) {
	if m, ok := body["token_endpoint_auth_method"]; ok && m != "none" {
		return nil, refuse("invalid_client_metadata", `only public clients register themselves: token_endpoint_auth_method must be "none"`)
	}
	for _, key := range dcrForbidden {
		if _, ok := body[key]; ok {
			return nil, refuse("invalid_client_metadata", key+" is not accepted in a dynamic registration")
		}
	}
	g, ok := body["grant_types"]
	if !ok {
		return []string{"authorization_code"}, nil
	}
	list, isList := stringList(g)
	if !isList || len(list) == 0 || slices.ContainsFunc(list, func(s string) bool { return s != "authorization_code" && s != "refresh_token" }) {
		return nil, refuse("invalid_client_metadata", "grant_types may only be authorization_code and refresh_token")
	}
	return list, nil
}

// checkDCRRedirects refuses a redirect list that is empty, long or not allowed.
func checkDCRRedirects(body map[string]any, httpsHosts []string) ([]string, *Refusal) {
	redirects, ok := stringList(body["redirect_uris"])
	if !ok || len(redirects) == 0 || len(redirects) > maxRedirectURIs {
		return nil, refuse("invalid_redirect_uri", fmt.Sprintf("redirect_uris must list from 1 to %d URIs", maxRedirectURIs))
	}
	if slices.ContainsFunc(redirects, func(r string) bool { return !allowedDCRRedirect(r, httpsHosts) }) {
		return nil, refuse("invalid_redirect_uri", "a redirect URI must be http on localhost, 127.0.0.1 or [::1] (any port), or https on a host this server allows")
	}
	return redirects, nil
}

// checkDCRTexts refuses text fields that are too long or not text, and returns them by name.
func checkDCRTexts(body map[string]any) (map[string]*string, *Refusal) {
	texts := map[string]*string{}
	for key, limit := range dcrTextLimits {
		v, ok := body[key]
		if !ok {
			continue
		}
		s, isText := v.(string)
		if !isText {
			return nil, refuse("invalid_client_metadata", key+" must be a string")
		}
		if len(s) > limit {
			return nil, refuse("invalid_client_metadata", fmt.Sprintf("%s is longer than %d characters", key, limit))
		}
		texts[key] = &s
	}
	return texts, nil
}

func checkDCRContacts(body map[string]any) ([]string, *Refusal) {
	c, ok := body["contacts"]
	if !ok {
		return nil, nil
	}
	list, isList := stringList(c)
	if !isList || len(list) > maxContacts || slices.ContainsFunc(list, func(s string) bool { return len(s) > maxContactLen }) {
		return nil, refuse("invalid_client_metadata", fmt.Sprintf("contacts lists at most %d values of %d characters", maxContacts, maxContactLen))
	}
	return list, nil
}

func checkDCRScope(body map[string]any) *Refusal {
	s, _ := body["scope"].(string)
	for _, sc := range strings.Fields(s) {
		if !slices.Contains(supportedScopes, sc) {
			return refuse("invalid_client_metadata", "scope "+sc+" is not allowed")
		}
	}
	return nil
}

// applicationType is native when a redirect is plain http (a loopback), else web, unless the request says.
func applicationType(body map[string]any, redirects []string) string {
	if t, ok := body["application_type"].(string); ok && (t == "web" || t == "native") {
		return t
	}
	for _, r := range redirects {
		if u, _ := url.Parse(r); u != nil && u.Scheme == "http" {
			return "native"
		}
	}
	return "web"
}

// LimitDynamicRegistration checks the body of a dynamic registration (RFC 7591) and returns the client to store:
// only public clients, only the code and refresh grants, a redirect that allowedDCRRedirect accepts, no key
// material, and bounded text. `metadata` is dropped, so a client cannot claim to come from the CLI.
func LimitDynamicRegistration(body map[string]any, httpsHosts []string) (NewClient, *Refusal) {
	grants, refusal := checkDCRMethods(body)
	if refusal != nil {
		return NewClient{}, refusal
	}
	redirects, refusal := checkDCRRedirects(body, httpsHosts)
	if refusal != nil {
		return NewClient{}, refusal
	}
	texts, refusal := checkDCRTexts(body)
	if refusal != nil {
		return NewClient{}, refusal
	}
	contacts, refusal := checkDCRContacts(body)
	if refusal != nil {
		return NewClient{}, refusal
	}
	if refusal := checkDCRScope(body); refusal != nil {
		return NewClient{}, refusal
	}
	appType := applicationType(body, redirects)
	return NewClient{
		Name: texts["client_name"], URI: texts["client_uri"], Icon: texts["logo_uri"], TOS: texts["tos_uri"], Policy: texts["policy_uri"],
		SoftwareID: texts["software_id"], SoftwareVersion: texts["software_version"], Contacts: contacts,
		RedirectURIs: redirects, GrantTypes: grants, ResponseTypes: []string{"code"}, Scopes: slices.Clone(supportedScopes),
		AuthMethod: "none", AppType: &appType,
	}, nil
}

// cimdLinks reads the link fields of a document as validateCimdMetadata of @better-auth/cimd does: a string, http or
// https, no credentials, a public host.
func cimdLinks(body map[string]any) (map[string]*string, error) {
	links := map[string]*string{}
	for _, key := range []string{"client_uri", "logo_uri", "tos_uri", "policy_uri"} {
		v, ok := body[key]
		if !ok {
			continue
		}
		s, isText := v.(string)
		if !isText {
			return nil, errors.New(key + " must be a string")
		}
		u, err := url.Parse(s)
		switch {
		case err != nil || u.Scheme == "":
			return nil, errors.New(key + " is not a valid URL")
		case u.Scheme != "https" && u.Scheme != "http":
			return nil, errors.New(key + " must use HTTP(S)")
		case u.User != nil:
			return nil, errors.New(key + " must not contain credentials")
		case !publicHostName(u.Hostname()):
			return nil, errors.New(key + " must not point to a private or reserved address")
		}
		links[key] = &s
	}
	return links, nil
}

// cimdForbidden are the fields a metadata document must not carry (CIMD_FORBIDDEN_SERVER_FIELD_NAMES of
// @better-auth/oauth-provider, plus the back-channel logout fields of validateCimdMetadata).
var cimdForbidden = []string{"disabled", "client_secret", "client_secret_expires_at", "client_id_issued_at", "skip_consent",
	"enable_end_session", "require_pkce", "reference_id", "user_id", "resources", "clientSecret", "clientDiscoveryId", "skipConsent",
	"enableEndSession", "requirePKCE", "referenceId", "userId", "clientId", "applicationType", "tokenEndpointAuthMethod", "redirectUris",
	"postLogoutRedirectUris", "grantTypes", "responseTypes", "scopes", "expiresAt", "createdAt", "updatedAt", "softwareId",
	"softwareVersion", "softwareStatement", "backchannelLogoutUri", "backchannelLogoutSessionRequired", "jwksUri", "dpopBoundAccessTokens",
	"subjectType", "backchannel_logout_uri", "backchannel_logout_session_required"}

// cimdScopes keeps the scopes of the document that the server supports; a document with none gets all of them.
func cimdScopes(body map[string]any) []string {
	s, _ := body["scope"].(string)
	var keep []string
	for _, sc := range strings.Fields(s) {
		if slices.Contains(supportedScopes, sc) {
			keep = append(keep, sc)
		}
	}
	if len(keep) == 0 {
		return slices.Clone(supportedScopes)
	}
	return keep
}

// checkCIMDMethod refuses what validateCimdMetadata refuses for token_endpoint_auth_method: a shared secret, or a value
// other than none and private_key_jwt.
func checkCIMDMethod(body map[string]any) (string, error) {
	m, ok := body["token_endpoint_auth_method"].(string)
	if !ok {
		return "none", nil
	}
	switch m {
	case "none", "private_key_jwt":
		return m, nil
	case "client_secret_post", "client_secret_basic", "client_secret_jwt":
		return "", fmt.Errorf("symmetric auth method %q is prohibited for Client ID Metadata Document clients", m)
	}
	return "", errors.New(`token_endpoint_auth_method must be "none" or "private_key_jwt" for Client ID Metadata Document clients`)
}

// cimdKeys reads jwks and jwks_uri of a document the way validateCimdMetadata and checkOAuthClient of the plugins do.
// A key set is stored as text, an address as is. trustedOrigin is the origin of this server; an address must be on it or
// on the origin of the client id.
func cimdKeys(clientID string, body map[string]any, method, trustedOrigin string) (jwks, jwksURI *string, err error) {
	rawSet, hasSet := body["jwks"]
	rawURI, hasURI := body["jwks_uri"]
	if method == "private_key_jwt" && !hasSet && !hasURI {
		return nil, nil, errors.New("private_key_jwt requires either jwks or jwks_uri in the metadata document")
	}
	if hasSet {
		if err := ValidatePublicClientJwks(rawSet); err != nil {
			return nil, nil, errors.New("jwks must contain only structurally valid public keys")
		}
		text, err := json.Marshal(rawSet)
		if err != nil {
			return nil, nil, err
		}
		set := string(text)
		jwks = &set
	}
	if !hasURI {
		return jwks, nil, nil
	}
	raw, _ := rawURI.(string)
	if err := checkKeysURI(raw, clientID, trustedOrigin); err != nil {
		return nil, nil, err
	}
	if hasSet {
		return nil, nil, refuse("invalid_client_metadata", "jwks and jwks_uri are mutually exclusive")
	}
	return nil, &raw, nil
}

// checkKeysURI is the jwks_uri checks of validateCimdMetadata (credentials, fragment) and of checkOAuthClient (https, a
// public host, this server's origin or the one of the client id).
func checkKeysURI(raw, clientID, trustedOrigin string) error {
	u, err := url.Parse(raw)
	switch {
	case err != nil || u.Scheme == "":
		return errors.New("jwks_uri must be a valid URL")
	case u.User != nil:
		return errors.New("jwks_uri must not contain credentials")
	case strings.Contains(raw, "#"):
		return errors.New("jwks_uri must not contain a fragment")
	case u.Scheme != "https":
		return refuse("invalid_client_metadata", "jwks_uri must use HTTPS")
	case !publicHostName(u.Hostname()):
		return refuse("invalid_client_metadata", "jwks_uri must not point to a private or reserved address")
	}
	if id, err := url.Parse(clientID); err == nil && originOf(u) == originOf(id) || originOf(u) == trustedOrigin {
		return nil
	}
	return refuse("invalid_client_metadata", "jwks_uri must belong to a trusted origin or the Client ID Metadata Document origin")
}

// originText is the origin of an address given as text, or "" when it does not parse.
func originText(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	return originOf(u)
}

// originOf is scheme://host[:port] of an address, lowercase, without the default port.
func originOf(u *url.URL) string {
	host := strings.ToLower(u.Hostname())
	if strings.Contains(host, ":") {
		host = "[" + host + "]"
	}
	port := u.Port()
	if port == "" || (port == "443" && u.Scheme == "https") || (port == "80" && u.Scheme == "http") {
		return u.Scheme + "://" + host
	}
	return u.Scheme + "://" + host + ":" + port
}

// ParseCIMDDocument validates the document published at clientID the way validateCimdMetadata of @better-auth/cimd does
// with the profile mcp-2026-07-28, in the same order and with the same messages, and then the redirect addresses and the
// keys the way the plugin registers a client. private_key_jwt is accepted with a key set or its address.
func ParseCIMDDocument(clientID, trustedOrigin string, body map[string]any) (CIMDDocument, error) {
	for field := range body {
		if slices.Contains(cimdForbidden, field) {
			return CIMDDocument{}, fmt.Errorf("metadata document MUST NOT contain %q", field)
		}
	}
	if id, _ := body["client_id"].(string); id != clientID {
		return CIMDDocument{}, fmt.Errorf("client_id %q does not match the metadata document URL", fmt.Sprint(body["client_id"]))
	}
	name, _ := body["client_name"].(string)
	if strings.TrimSpace(name) == "" {
		return CIMDDocument{}, errors.New("client_name must be a non-empty string")
	}
	method, err := checkCIMDMethod(body)
	if err != nil {
		return CIMDDocument{}, err
	}
	jwks, jwksURI, err := cimdKeys(clientID, body, method, trustedOrigin)
	if err != nil {
		return CIMDDocument{}, err
	}
	const redirectsMessage = "redirect_uris must be a non-empty array of absolute HTTP(S) or private-use URIs"
	redirects, ok := stringList(body["redirect_uris"])
	if !ok || len(redirects) == 0 || slices.ContainsFunc(redirects, func(r string) bool { return !IsAbsoluteRedirectURI(r) }) {
		return CIMDDocument{}, errors.New(redirectsMessage)
	}
	links, err := cimdLinks(body)
	if err != nil {
		return CIMDDocument{}, err
	}
	for _, r := range redirects {
		if err := ValidateNativeRedirect(r); err != nil {
			return CIMDDocument{}, refuse("invalid_redirect_uri", err.Error())
		}
	}
	grants := []string{"authorization_code"}
	if g, found := stringList(body["grant_types"]); found && len(g) > 0 {
		grants = g
	}
	contacts, _ := stringList(body["contacts"])
	return CIMDDocument{NewClient: NewClient{
		Name: &name, URI: links["client_uri"], Icon: links["logo_uri"], TOS: links["tos_uri"], Policy: links["policy_uri"],
		Contacts: contacts, RedirectURIs: redirects, GrantTypes: grants, ResponseTypes: []string{"code"}, Scopes: cimdScopes(body), AuthMethod: method, Jwks: jwks, JwksURI: jwksURI,
	}}, nil
}
