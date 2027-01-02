// Package oidcrp is the relying party of the OpenID Connect authorization code flow with PKCE: the authorization URL,
// the code exchange and the check of the id_token. Every connection to the provider goes through package egress.
package oidcrp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"time"

	"github.com/go-jose/go-jose/v4"
	"golang.org/x/oauth2"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/oidcdiscovery"
)

const (
	timeout      = 10 * time.Second
	maxJWKSBytes = 1 << 20
)

// asymmetric are the signature algorithms that are accepted at all: never "none" and never a shared-secret one.
var asymmetric = []jose.SignatureAlgorithm{
	jose.RS256, jose.RS384, jose.RS512, jose.PS256, jose.PS384, jose.PS512, jose.ES256, jose.ES384, jose.ES512, jose.EdDSA,
}

// Client is this application as a client of one provider.
type Client struct {
	Provider                            oidcdiscovery.Metadata
	ClientID, ClientSecret, RedirectURL string
	// AllowPrivate lets the provider be on a private or loopback address.
	AllowPrivate bool
	// Cache holds the keys of the provider between sign-ins.
	Cache *Cache
}

func (c Client) config() *oauth2.Config {
	style := oauth2.AuthStyleInHeader
	methods := c.Provider.TokenAuthMethods
	if !slices.Contains(methods, "client_secret_basic") && slices.Contains(methods, "client_secret_post") {
		style = oauth2.AuthStyleInParams
	}
	return &oauth2.Config{
		ClientID: c.ClientID, ClientSecret: c.ClientSecret, RedirectURL: c.RedirectURL,
		Scopes:   []string{"openid", "email", "profile"},
		Endpoint: oauth2.Endpoint{AuthURL: c.Provider.AuthorizationEndpoint, TokenURL: c.Provider.TokenEndpoint, AuthStyle: style},
	}
}

// AuthCodeURL is where the browser goes to sign in. The challenge of verifier is S256.
func (c Client) AuthCodeURL(state, nonce, verifier, loginHint string) string {
	return c.config().AuthCodeURL(state, oauth2.S256ChallengeOption(verifier),
		oauth2.SetAuthURLParam("nonce", nonce), oauth2.SetAuthURLParam("login_hint", loginHint))
}

// SignIn exchanges the code and returns the claims of the id_token, checked against nonce at the time now.
func (c Client) SignIn(ctx context.Context, code, verifier, nonce string, now time.Time) (Claims, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	raw, err := c.exchange(ctx, code, verifier)
	if err != nil {
		return Claims{}, err
	}
	payload, err := c.verified(ctx, raw)
	if err != nil {
		return Claims{}, err
	}
	return parseClaims(payload, expected{Issuer: c.Provider.Issuer, ClientID: c.ClientID, Nonce: nonce, Now: now})
}

// exchange trades the code for the id_token. The error never quotes the answer of the provider, which may hold tokens.
func (c Client) exchange(ctx context.Context, code, verifier string) (string, error) {
	ctx = context.WithValue(ctx, oauth2.HTTPClient, oidcdiscovery.HTTPClient(c.AllowPrivate))
	token, err := c.config().Exchange(ctx, code, oauth2.VerifierOption(verifier))
	if refused, ok := errors.AsType[*oauth2.RetrieveError](err); ok {
		return "", fmt.Errorf("exchange the code: the provider answered %d %q", refused.Response.StatusCode, refused.ErrorCode)
	}
	if err != nil {
		return "", fmt.Errorf("exchange the code: %w", err)
	}
	raw, ok := token.Extra("id_token").(string)
	if !ok || raw == "" {
		return "", errors.New("exchange the code: no id_token in the answer")
	}
	return raw, nil
}

// algorithms are the asymmetric algorithms that the discovery document lists.
func (c Client) algorithms() []jose.SignatureAlgorithm {
	return slices.DeleteFunc(slices.Clone(asymmetric), func(a jose.SignatureAlgorithm) bool {
		return !slices.Contains(c.Provider.SigningAlgorithms, string(a))
	})
}

// verified is the payload of the id_token whose signature a key of the provider confirms.
func (c Client) verified(ctx context.Context, raw string) ([]byte, error) {
	algorithms := c.algorithms()
	if len(algorithms) == 0 {
		return nil, errors.New("the provider lists no asymmetric signing algorithm")
	}
	signed, err := jose.ParseSignedCompact(raw, algorithms)
	if err != nil {
		return nil, fmt.Errorf("read the id_token: %w", err)
	}
	kid := signed.Signatures[0].Protected.KeyID
	keys, err := c.keysFor(ctx, kid)
	if err != nil {
		return nil, err
	}
	for _, key := range keys.Keys {
		if (kid != "" && key.KeyID != kid) || !key.IsPublic() || (key.Use != "" && key.Use != "sig") {
			continue
		}
		if payload, err := signed.Verify(key.Key); err == nil {
			return payload, nil
		}
	}
	return nil, errors.New("no key of the provider confirms the signature of the id_token")
}

// keys reads the JWKS of the provider.
func (c Client) keys(ctx context.Context) (jose.JSONWebKeySet, error) {
	var keys jose.JSONWebKeySet
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.Provider.JWKSURI, nil)
	if err != nil {
		return keys, fmt.Errorf("build the keys request: %w", err)
	}
	req.Header.Set("Accept", "application/json")
	res, err := oidcdiscovery.HTTPClient(c.AllowPrivate).Do(req)
	if err != nil {
		return keys, fmt.Errorf("read the keys: %w", err)
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode != http.StatusOK {
		return keys, fmt.Errorf("read the keys: status %d", res.StatusCode)
	}
	if err := json.NewDecoder(io.LimitReader(res.Body, maxJWKSBytes)).Decode(&keys); err != nil {
		return keys, fmt.Errorf("decode the keys: %w", err)
	}
	return keys, nil
}
