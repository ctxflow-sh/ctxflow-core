package oauth

import (
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/go-jose/go-jose/v4"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/auth"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/apierr"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/db"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/jobs"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/randx"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/ratewindow"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/txmode"
)

// FetchKind says what a Fetcher reads: the metadata document of a client, or its key set.
type FetchKind int

// The things a Fetcher reads.
const (
	FetchDocument FetchKind = iota
	FetchJWKS
)

// Fetcher reads the metadata document or the key set of a client from its address: the body (at most CIMDMaxBytes for a
// document, jwksMaxBytes for a key set) and how long the response lets it be kept. The transport (HTTP) is the
// caller's, so the service stays free of it.
type Fetcher func(ctx context.Context, rawURL string, kind FetchKind) (body []byte, maxAge time.Duration, err error)

// Session is the signed-in user of an authorization request.
type Session struct {
	ID                   string
	UserID               string
	ActiveOrganizationID string
	CreatedAt            time.Time
	EmailVerified        bool
}

// Service holds the use cases of the OAuth module.
type Service struct {
	pool   *db.Pool
	cfg    Config
	id     Identity
	secret string
	log    *slog.Logger
	now    func() time.Time
	fetch  Fetcher
	// docs are the metadata documents a test registered (the test build route), by client id.
	docs sync.Map
	// failedDocs are the metadata documents whose last fetch failed, by client id: they are not fetched again for
	// documentRetryAfter.
	failedDocs sync.Map
	// keySets are the key sets read from the jwks_uri of private_key_jwt clients.
	keySets keysCache
	// apiRate limits the API requests of each user and client.
	apiRate *ratewindow.Window[grantee]

	mu       sync.Mutex
	keys     []signKey
	keysRead time.Time
	// kidReload is when a token with an unknown key id last forced a read of the keys.
	kidReload time.Time
}

// grantee is who an API request with an access token is counted for: a user with one client.
type grantee struct{ userID, clientID string }

// apiRateMaxGrantees bounds the memory of the rate limit.
const apiRateMaxGrantees = 100_000

// kidReloadCooldown is the least time between two forced reads of the keys caused by unknown key ids, so a client that
// sends tokens with made-up ids cannot make a database read of every request.
const kidReloadCooldown = 30 * time.Second

// claimKidReload says whether an unknown key id may force a read of the keys now, and if so starts the cooldown.
func (s *Service) claimKidReload() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	if !s.kidReload.IsZero() && now.Sub(s.kidReload) < kidReloadCooldown {
		return false
	}
	s.kidReload = now
	return true
}

// NewService returns a Service for the instance identified by id; secret is CTXFLOW_AUTH_SECRET.
func NewService(pool *db.Pool, cfg Config, id Identity, secret string, fetch Fetcher, log *slog.Logger) *Service {
	return &Service{
		pool: pool, cfg: cfg, id: id, secret: secret, fetch: fetch, log: log, now: time.Now,
		apiRate: ratewindow.New[grantee](auth.KeyRateWindow, auth.KeyRateMax, apiRateMaxGrantees, time.Now),
	}
}

// RegisterTestDocument makes the metadata document of a client id answer from memory (the test build route).
func (s *Service) RegisterTestDocument(clientID string, document []byte) {
	s.docs.Store(clientID, document)
	s.failedDocs.Delete(clientID)
}

func (s *Service) read(ctx context.Context, fn func(context.Context, db.Unscoped) error) error {
	return db.WithoutTenant(ctx, s.pool, txmode.Snapshot, fn)
}

func (s *Service) write(ctx context.Context, fn func(context.Context, db.Unscoped) error) error {
	return db.WithoutTenant(ctx, s.pool, txmode.ReadWrite, fn)
}

// ---- signing keys ----------------------------------------------------------------------------------------------

// keyGrace is how long a rotated key stays published (the default of the jwt plugin).
const keyGrace = 30 * 24 * time.Hour

type signKey struct {
	id        string
	alg       string
	createdAt time.Time
	expiresAt *time.Time
	publicJWK map[string]any
	pub       ed25519.PublicKey
	priv      ed25519.PrivateKey
}

func (k signKey) published(now time.Time) bool {
	return k.expiresAt == nil || k.expiresAt.Add(keyGrace).After(now)
}

func (k signKey) usable(now time.Time) bool {
	return k.alg == "EdDSA" && (k.expiresAt == nil || k.expiresAt.After(now))
}

func (s *Service) parseKey(row ListKeysRow) (signKey, error) {
	k := signKey{id: row.ID, alg: "EdDSA", createdAt: row.CreatedAt, expiresAt: row.ExpiresAt}
	if row.Alg != nil {
		k.alg = *row.Alg
	}
	if err := json.Unmarshal([]byte(row.PublicKey), &k.publicJWK); err != nil {
		return k, fmt.Errorf("public key %s: %w", row.ID, err)
	}
	var pub jose.JSONWebKey
	if err := pub.UnmarshalJSON([]byte(row.PublicKey)); err != nil {
		return k, fmt.Errorf("public key %s: %w", row.ID, err)
	}
	if p, ok := pub.Key.(ed25519.PublicKey); ok {
		k.pub = p
	}
	var hexText string
	if err := json.Unmarshal([]byte(row.PrivateKey), &hexText); err != nil {
		return k, fmt.Errorf("private key %s: %w", row.ID, err)
	}
	plain, err := Decrypt(s.secret, hexText)
	if err != nil {
		return k, fmt.Errorf("private key %s: %w", row.ID, err)
	}
	var priv jose.JSONWebKey
	if err := priv.UnmarshalJSON([]byte(plain)); err != nil {
		return k, fmt.Errorf("private key %s: %w", row.ID, err)
	}
	p, ok := priv.Key.(ed25519.PrivateKey)
	if !ok {
		return k, fmt.Errorf("key %s is not an Ed25519 key", row.ID)
	}
	k.priv = p
	if k.pub == nil {
		k.pub, _ = p.Public().(ed25519.PublicKey)
	}
	return k, nil
}

// loadKeys returns the keys of the jwks table, newest first, read at most every 20 seconds unless force is set.
func (s *Service) loadKeys(ctx context.Context, force bool) ([]signKey, error) {
	s.mu.Lock()
	if !force && s.keys != nil && s.now().Sub(s.keysRead) < 20*time.Second {
		defer s.mu.Unlock()
		return s.keys, nil
	}
	s.mu.Unlock() // not held across the read: two readers may both read, and the later store wins
	var rows []ListKeysRow
	if err := s.read(ctx, func(ctx context.Context, tx db.Unscoped) (err error) {
		rows, err = listKeysTx(ctx, tx)
		return err
	}); err != nil {
		return nil, err
	}
	keys := make([]signKey, 0, len(rows))
	for _, r := range rows {
		k, err := s.parseKey(r)
		if err != nil {
			return nil, err
		}
		keys = append(keys, k)
	}
	s.mu.Lock()
	s.keys, s.keysRead = keys, s.now()
	s.mu.Unlock()
	return keys, nil
}

// signingKey returns the newest usable key, creating the first one when the table has none (as the jwt plugin does).
func (s *Service) signingKey(ctx context.Context) (signKey, error) {
	keys, err := s.loadKeys(ctx, false)
	if err != nil {
		return signKey{}, err
	}
	for _, k := range keys {
		if k.usable(s.now()) {
			return k, nil
		}
	}
	if err := s.createKey(ctx); err != nil {
		return signKey{}, err
	}
	keys, err = s.loadKeys(ctx, true)
	if err != nil {
		return signKey{}, err
	}
	for _, k := range keys {
		if k.usable(s.now()) {
			return k, nil
		}
	}
	return signKey{}, errors.New("no signing key")
}

func (s *Service) createKey(ctx context.Context) error {
	pub, priv, err := ed25519.GenerateKey(nil)
	if err != nil {
		return fmt.Errorf("generate key: %w", err)
	}
	pubJWK, err := json.Marshal(map[string]string{"crv": "Ed25519", "x": base64URL(pub), "kty": "OKP"})
	if err != nil {
		return fmt.Errorf("encode key: %w", err)
	}
	privJWK, err := json.Marshal(map[string]string{"crv": "Ed25519", "d": base64URL(priv.Seed()), "x": base64URL(pub), "kty": "OKP"})
	if err != nil {
		return fmt.Errorf("encode key: %w", err)
	}
	enc, err := Encrypt(s.secret, string(privJWK))
	if err != nil {
		return err
	}
	stored, err := json.Marshal(enc) // the stored value is a JSON string of the hex
	if err != nil {
		return fmt.Errorf("encode key: %w", err)
	}
	id, err := randx.String(32, randx.Alphanumeric)
	if err != nil {
		return err
	}
	return s.write(ctx, func(ctx context.Context, tx db.Unscoped) error {
		return insertKeyTx(ctx, tx, InsertKeyParams{ID: id, PublicKey: string(pubJWK), PrivateKey: string(stored)})
	})
}

// JWKS is the body of GET /api/auth/jwks, in the shape the jwt plugin writes it.
func (s *Service) JWKS(ctx context.Context) (map[string]any, error) {
	if _, err := s.signingKey(ctx); err != nil {
		return nil, err
	}
	keys, err := s.loadKeys(ctx, false)
	if err != nil {
		return nil, err
	}
	out := []map[string]any{}
	for _, key := range slices.Backward(keys) {
		if !key.published(s.now()) {
			continue
		}
		doc := map[string]any{}
		maps.Copy(doc, key.publicJWK)
		doc["alg"], doc["kid"] = key.alg, key.id
		out = append(out, doc)
	}
	return map[string]any{"keys": out}, nil
}

func (s *Service) signJWT(ctx context.Context, claims map[string]any) (string, error) {
	key, err := s.signingKey(ctx)
	if err != nil {
		return "", err
	}
	payload, err := json.Marshal(claims)
	if err != nil {
		return "", fmt.Errorf("encode token: %w", err)
	}
	signer, err := jose.NewSigner(jose.SigningKey{Algorithm: jose.EdDSA, Key: jose.JSONWebKey{Key: key.priv, KeyID: key.id}},
		(&jose.SignerOptions{}).WithType(JWTType))
	if err != nil {
		return "", fmt.Errorf("sign token: %w", err)
	}
	signed, err := signer.Sign(payload)
	if err != nil {
		return "", fmt.Errorf("sign token: %w", err)
	}
	out, err := signed.CompactSerialize()
	if err != nil {
		return "", fmt.Errorf("sign token: %w", err)
	}
	return out, nil
}

// ---- access tokens on the MCP endpoint and on the API ---------------------------------------------------------------------------

// VerifyAccessToken returns the claims of an access token this server issued: signed with one of its keys, EdDSA,
// type at+jwt, this issuer, addressed to resource, not expired, with an authorized party, a subject and an
// organization. UNAUTHORIZED for any token that fails; UNAVAILABLE when the keys cannot be read.
func (s *Service) VerifyAccessToken(ctx context.Context, token, resource string) (Claims, error) {
	jws, err := jose.ParseSignedCompact(token, []jose.SignatureAlgorithm{jose.EdDSA})
	if err != nil || len(jws.Signatures) != 1 {
		return Claims{}, apierr.NewUnauthorized()
	}
	header := jws.Signatures[0].Header
	if typ, _ := header.ExtraHeaders[jose.HeaderType].(string); typ != JWTType {
		return Claims{}, apierr.NewUnauthorized()
	}
	payload, err := s.verifySignature(ctx, jws, header.KeyID)
	if err != nil {
		return Claims{}, err
	}
	var c struct {
		Iss   string `json:"iss"`
		Aud   any    `json:"aud"`
		Sub   string `json:"sub"`
		Azp   string `json:"azp"`
		Org   string `json:"org"`
		Scope string `json:"scope"`
		Cid   string `json:"consent_id"`
		Exp   *int64 `json:"exp"`
		Nbf   *int64 `json:"nbf"`
	}
	if json.Unmarshal(payload, &c) != nil || c.Iss != s.id.Issuer || c.Sub == "" || c.Azp == "" || c.Exp == nil {
		return Claims{}, apierr.NewUnauthorized()
	}
	now := s.now().Unix()
	if *c.Exp <= now || (c.Nbf != nil && *c.Nbf > now) || !audienceHas(c.Aud, resource) || c.Org == "" {
		return Claims{}, apierr.NewUnauthorized()
	}
	return Claims{
		UserID: c.Sub, ClientID: c.Azp, OrganizationID: c.Org, ConsentID: c.Cid, Scopes: splitScopes(c.Scope),
		ExpiresAt: time.Unix(*c.Exp, 0),
	}, nil
}

func audienceHas(aud any, want string) bool {
	switch v := aud.(type) {
	case string:
		return v == want
	case []any:
		return slices.Contains(v, any(want))
	}
	return false
}

func (s *Service) verifySignature(ctx context.Context, jws *jose.JSONWebSignature, kid string) ([]byte, error) {
	unavailable := func(err error) error {
		s.log.Error("oauth: signing keys unreadable", "error", err.Error())
		return apierr.New(apierr.Unavailable, "The signing keys cannot be read")
	}
	for attempt := range 2 {
		// The second pass is a forced read, for a key another node just created; it is limited, so an unknown key id
		// fails at once while the cooldown lasts.
		if attempt == 1 && !s.claimKidReload() {
			break
		}
		keys, err := s.loadKeys(ctx, attempt == 1)
		if err != nil {
			return nil, unavailable(err)
		}
		for _, k := range keys {
			if k.id != kid || !k.published(s.now()) || k.pub == nil {
				continue
			}
			payload, err := jws.Verify(k.pub)
			if err != nil {
				return nil, apierr.NewUnauthorized()
			}
			return payload, nil
		}
	}
	return nil, apierr.NewUnauthorized()
}

// ResolveOAuthBearer returns the caller an OAuth access token stands for on the MCP endpoint (onMCP) or else on the
// API. The token must be addressed to the resource of that surface and carry its scope (FORBIDDEN otherwise). It is
// checked against the database now, on every request (the token is only a signed claim that lives 15 minutes): the
// consent the token was issued under (user, client, organization) still exists, covers the scope and its client is not
// disabled (UNAUTHORIZED otherwise: revoking the consent ends the access at once); the user is still a member of the
// organization, which is not deleted (FORBIDDEN otherwise). The role is the one of the membership now. On the API, a
// user and client over their rate limit are refused (*auth.RateLimitError) before the database is read.
func (s *Service) ResolveOAuthBearer(ctx context.Context, token string, onMCP bool) (auth.Principal, error) {
	surface := s.id.surface(onMCP)
	claims, err := s.VerifyAccessToken(ctx, token, surface.Resource)
	if err != nil {
		return auth.Principal{}, err
	}
	if !slices.Contains(claims.Scopes, surface.Scope) {
		return auth.Principal{}, apierr.NewForbidden("The token does not carry the scope of the API")
	}
	if !onMCP && !s.apiRate.Allow(grantee{claims.UserID, claims.ClientID}) {
		return auth.Principal{}, &auth.RateLimitError{RetryAfter: auth.RetryAfterSeconds(s.now(), auth.KeyRateWindow)}
	}
	var p auth.Principal
	err = s.read(ctx, func(ctx context.Context, tx db.Unscoped) error {
		if err := requireLiveConsent(ctx, tx, claims, surface.Scope); err != nil {
			return err
		}
		var err error
		p, err = principalOf(ctx, tx, claims)
		return err
	})
	return p, err
}

// requireLiveConsent is UNAUTHORIZED when the consent behind the token is gone or no longer covers scope. A consent
// given after a revocation is another one: it does not bring back the tokens of the one before.
func requireLiveConsent(ctx context.Context, tx db.Unscoped, c Claims, scope string) error {
	consent, err := liveConsentTx(ctx, tx, c.UserID, c.ClientID, c.OrganizationID)
	if errors.Is(err, errGone) || (err == nil && !stands(consent, c.ConsentID, scope)) {
		return apierr.NewUnauthorized()
	}
	return err
}

// stands is true when the live consent covers scope and is the one with id (any, when id is empty).
func stands(c liveConsent, id, scope string) bool {
	return (id == "" || id == c.ID) && slices.Contains(c.Scopes, scope)
}

// principalOf builds the caller from the membership of the user in the organization of the token, now.
func principalOf(ctx context.Context, tx db.Unscoped, c Claims) (auth.Principal, error) {
	m, err := membershipOfTx(ctx, tx, c.UserID, c.OrganizationID)
	if errors.Is(err, errGone) {
		return auth.Principal{}, apierr.NewForbidden("Not a member of the organization of this token")
	}
	if err != nil {
		return auth.Principal{}, err
	}
	if m.Deleted {
		return auth.Principal{}, apierr.NewForbidden("This organization was deleted")
	}
	role, ok := auth.ParseRole(m.Role)
	if !ok {
		return auth.Principal{}, apierr.NewForbidden("")
	}
	return auth.Principal{
		Actor: auth.ActorUser, ActorID: c.UserID, TenantID: c.OrganizationID, Role: role, CredentialID: c.ClientID, ExpiresAt: c.ExpiresAt, EmailVerified: m.EmailVerified,
	}, nil
}

// ---- consents ----------------------------------------------------------------------------------------------------

// RevokeConsent revokes a consent of the user: the access ends at the next request and the refresh tokens of that
// client and organization are deleted. NOT_FOUND when the user has no such consent.
func (s *Service) RevokeConsent(ctx context.Context, userID, consentID string) error {
	return s.write(ctx, func(ctx context.Context, tx db.Unscoped) error {
		ok, err := deleteConsentWithTokensTx(ctx, tx, userID, consentID)
		if err != nil {
			return err
		}
		if !ok {
			return apierr.NewNotFound("")
		}
		return nil
	})
}

// Organization is an organization of the user, with their role there.
type Organization struct{ ID, Name, Role string }

// ConsentClient is what the consent page shows about the client of a request.
type ConsentClient struct {
	ClientID, Name        string
	Origin                Origin
	Host                  *string
	RedirectsBound        bool
	RedirectURIRegistered bool
	Organizations         []Organization
}

// ConsentClientOf reads the client of an authorization request for the consent page. NOT_FOUND when the client does
// not exist or is disabled.
func (s *Service) ConsentClientOf(ctx context.Context, userID, clientID string, redirectURI *string) (ConsentClient, error) {
	var out ConsentClient
	err := s.read(ctx, func(ctx context.Context, tx db.Unscoped) error {
		c, err := clientByIDTx(ctx, tx, clientID)
		if errors.Is(err, errGone) || (err == nil && c.Disabled) {
			return apierr.NewNotFound("")
		}
		if err != nil {
			return err
		}
		origin := OriginOf(c.ClientDiscoveryID, c.Metadata)
		name := c.ClientID
		if c.Name != nil {
			name = *c.Name
		}
		orgs, err := liveMembershipsTx(ctx, tx, userID)
		if err != nil {
			return err
		}
		out = ConsentClient{
			ClientID: c.ClientID, Name: name, Origin: origin, Host: ClientIDHost(c.ClientID, origin),
			RedirectsBound:        RedirectsBound(c.ClientID, origin, c.RedirectUris),
			RedirectURIRegistered: redirectURI == nil || RedirectRegistered(c.RedirectUris, *redirectURI),
			Organizations:         make([]Organization, len(orgs)),
		}
		for i, o := range orgs {
			out.Organizations[i] = Organization(o)
		}
		return nil
	})
	return out, err
}

// ConnectedApp is an app the user approved for an organization.
type ConnectedApp struct {
	ID, ClientName   string
	Origin           Origin
	Host             *string
	RedirectsBound   bool
	OrganizationID   *string
	OrganizationName *string
	ApprovedAt       time.Time
	LastUsedAt       *time.Time
}

// ListConnectedApps returns the apps the user approved, newest first.
func (s *Service) ListConnectedApps(ctx context.Context, userID string) ([]ConnectedApp, error) {
	var rows []consentListing
	err := s.read(ctx, func(ctx context.Context, tx db.Unscoped) (err error) {
		rows, err = listConsentsTx(ctx, tx, userID)
		return err
	})
	out := make([]ConnectedApp, len(rows))
	for i, r := range rows {
		origin := OriginOf(r.ClientDiscoveryID, r.Metadata)
		name := r.ClientID
		if r.Name != nil {
			name = *r.Name
		}
		out[i] = ConnectedApp{
			ID: r.ID, ClientName: name, Origin: origin, Host: ClientIDHost(r.ClientID, origin),
			RedirectsBound: RedirectsBound(r.ClientID, origin, r.RedirectUris),
			OrganizationID: r.OrganizationID, OrganizationName: r.OrganizationName, ApprovedAt: r.CreatedAt, LastUsedAt: r.LastUsed,
		}
	}
	return out, err
}

// ---- sweep -------------------------------------------------------------------------------------------------------

// SweepJob is the name of the job that deletes what the OAuth server leaves behind.
const SweepJob = "auth:sweep"

const (
	sweepBatchSize = 500
	sweepMaxBatch  = 20
	refreshGrace   = 7 * 24 * time.Hour
)

// SweepResult is what one run of the sweep deleted.
type SweepResult struct{ Verifications, RefreshTokens, AccessTokens, Assertions, Clients int64 }

// Sweep deletes, in batches, expired codes, expired access tokens, refresh tokens expired for over a week, spent
// client assertions, and the clients that registered themselves and went unused for the idle period.
func (s *Service) Sweep(ctx context.Context) (SweepResult, error) {
	var total SweepResult
	now := s.now()
	idle := now.Add(-time.Duration(s.cfg.ClientIdleDays) * 24 * time.Hour)
	for range sweepMaxBatch {
		var b sweepBatch
		err := s.write(ctx, func(ctx context.Context, tx db.Unscoped) (err error) {
			b, err = sweepOnceTx(ctx, tx, now, now.Add(-refreshGrace), idle, sweepBatchSize)
			return err
		})
		if err != nil {
			return total, err
		}
		total.Verifications += b.verifications
		total.RefreshTokens += b.refresh
		total.AccessTokens += b.access
		total.Assertions += b.assertions
		total.Clients += b.clients
		if max(b.verifications, b.refresh, b.access, b.assertions, b.clients) < sweepBatchSize {
			break
		}
	}
	if total != (SweepResult{}) {
		s.log.Info("oauth.sweep", "verifications", total.Verifications, "refreshTokens", total.RefreshTokens,
			"accessTokens", total.AccessTokens, "assertions", total.Assertions, "clients", total.Clients)
	}
	return total, nil
}

// RegisterJob adds the sweep to runner, to run at most once an hour.
func (s *Service) RegisterJob(runner *jobs.Runner) error {
	return runner.Register(jobs.Job{Name: SweepJob, Interval: time.Hour, Run: func(ctx context.Context) error {
		_, err := s.Sweep(ctx)
		return err
	}})
}

func splitScopes(s string) []string { return strings.Fields(s) }

func base64URL(b []byte) string { return base64.RawURLEncoding.EncodeToString(b) }
