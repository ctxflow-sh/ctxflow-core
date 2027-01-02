// SPDX-License-Identifier: LicenseRef-ctxflow-SUL

package sso

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"golang.org/x/oauth2"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/auth"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/apierr"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/db"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/oidcdiscovery"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/oidcrp"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/randx"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/secretbox"
)

const (
	// stateLifetime is how long the person has to sign in at the provider.
	stateLifetime = 10 * time.Minute
	// statePrefix keeps the states of this flow apart from those of the other sign-ins.
	statePrefix = "sso-state:"
	// providerPrefix is the start of the provider id of an identity; the organization follows. The account id is
	// "<issuer>#<sub>", so another issuer means other identities.
	providerPrefix = "sso:"
	secretLength   = 32
)

// The error codes of the callback.
const (
	codeFailed          = "sso_failed"
	codeEmailNotCovered = "sso_email_not_covered"
	codeNotAvailable    = "sso_not_available"
)

// Accounts is what a sign-in needs of the accounts of the instance.
type Accounts interface {
	KeepState(ctx context.Context, identifier, value string, lifetime time.Duration) error
	TakeState(ctx context.Context, identifier string) (value string, found bool, err error)
	SignInFederated(ctx context.Context, in auth.FederatedSignIn) (auth.NewSession, error)
}

// Members adds the person to the organization.
type Members interface {
	EnsureMember(ctx context.Context, tx db.Unscoped, organizationID, userID, role string) error
}

// SignIn holds the sign-in of the members of an organization with its identity provider.
type SignIn struct {
	*Service
	accounts Accounts
	members  Members
}

// NewSignIn returns the sign-in on the configuration that s holds.
func NewSignIn(s *Service, accounts Accounts, members Members) *SignIn {
	return &SignIn{Service: s, accounts: accounts, members: members}
}

// signInState is what the start remembers until the callback.
type signInState struct {
	TenantID     string `json:"tenantId"`
	CallbackURL  string `json:"callbackURL"`
	ErrorURL     string `json:"errorURL,omitempty"`
	CodeVerifier string `json:"codeVerifier"`
	Nonce        string `json:"nonce"`
}

// signInError is a refusal of the callback: the code the browser is sent back with, and why (logged, never sent).
type signInError struct {
	code  string
	cause error
}

func (e *signInError) Error() string { return e.code + ": " + e.cause.Error() }

func (e *signInError) Unwrap() error { return e.cause }

func refusedBecause(code, cause string) error {
	return &signInError{code: code, cause: errors.New(cause)}
}

func notAvailable() error { return apierr.New(apierr.SSONotAvailable, "") }

// provider reads the discovery document of the connection and returns this application as its client.
func (s *SignIn) provider(ctx context.Context, connection SsoConnection) (oidcrp.Client, error) {
	document, err := oidcdiscovery.Fetch(ctx, connection.Issuer, s.cfg.PrivateIDP, plainHTTPIssuer)
	if err != nil {
		return oidcrp.Client{}, err
	}
	// The id_token must name the stored issuer.
	document.Issuer = connection.Issuer
	return oidcrp.Client{Provider: document, ClientID: connection.ClientID, RedirectURL: s.RedirectURI(), AllowPrivate: s.cfg.PrivateIDP}, nil
}

// Begin stores the state of a sign-in of email with the provider of the organization of next, and returns the
// address to send the browser to and the state that goes in a cookie too.
func (s *SignIn) Begin(ctx context.Context, email string, next signInState) (authURL, state string, err error) {
	connection, found, err := SignInConnection(ctx, s.pool, next.TenantID)
	if err == nil && !found {
		err = notAvailable()
	}
	if err != nil {
		return "", "", err
	}
	client, err := s.provider(ctx, connection)
	if err != nil {
		s.logger.Info("sso discovery failed", "tenant", next.TenantID, "error", err.Error())
		return "", "", apierr.New(apierr.SSODiscoveryFailed, "")
	}
	if state, err = randx.String(secretLength, randx.Alphanumeric); err != nil {
		return "", "", err
	}
	if next.Nonce, err = randx.String(secretLength, randx.Alphanumeric); err != nil {
		return "", "", err
	}
	next.CodeVerifier = oauth2.GenerateVerifier()
	value, err := json.Marshal(next)
	if err != nil {
		return "", "", fmt.Errorf("encode sso state: %w", err)
	}
	if err := s.accounts.KeepState(ctx, stateIdentifier(state), string(value), stateLifetime); err != nil {
		return "", "", err
	}
	return client.AuthCodeURL(state, next.Nonce, next.CodeVerifier, email), state, nil
}

func stateIdentifier(state string) string { return statePrefix + secretbox.SHA256Base64(state) }

// takeSignInState consumes the state of a callback: once, and only while it lives.
func (s *SignIn) takeSignInState(ctx context.Context, state string) (signInState, error) {
	var out signInState
	if state == "" {
		return out, refusedBecause(codeFailed, "no state")
	}
	value, found, err := s.accounts.TakeState(ctx, stateIdentifier(state))
	if err != nil {
		return out, err
	}
	if !found || json.Unmarshal([]byte(value), &out) != nil {
		return signInState{}, refusedBecause(codeFailed, "unknown, used or expired state")
	}
	return out, nil
}

// Complete exchanges the code of a callback, checks the id_token and signs the person in.
func (s *SignIn) Complete(ctx context.Context, st signInState, code string, from auth.ClientInfo) (auth.NewSession, error) {
	connection, found, err := SignInConnection(ctx, s.pool, st.TenantID)
	if err != nil {
		return auth.NewSession{}, err
	}
	if !found {
		return auth.NewSession{}, refusedBecause(codeNotAvailable, "no enabled connection of a live organization")
	}
	claims, err := s.claims(ctx, connection, st, code)
	if err != nil {
		return auth.NewSession{}, err
	}
	return s.signIn(ctx, connection, claims, from)
}

func (s *SignIn) claims(ctx context.Context, connection SsoConnection, st signInState, code string) (oidcrp.Claims, error) {
	secret, ok := secretbox.Decrypt(connection.ClientSecretSealed, s.cfg.AuthSecret)
	if !ok {
		return oidcrp.Claims{}, errors.New("open the client secret of the sso connection")
	}
	client, err := s.provider(ctx, connection)
	if err != nil {
		return oidcrp.Claims{}, &signInError{code: codeFailed, cause: err}
	}
	client.ClientSecret = secret
	claims, err := client.SignIn(ctx, code, st.CodeVerifier, st.Nonce, time.Now())
	if err != nil {
		return oidcrp.Claims{}, &signInError{code: codeFailed, cause: err}
	}
	return claims, nil
}

func (s *SignIn) signIn(ctx context.Context, connection SsoConnection, claims oidcrp.Claims, from auth.ClientInfo) (auth.NewSession, error) {
	if !auth.ValidEmail(claims.Email) {
		return auth.NewSession{}, refusedBecause(codeEmailNotCovered, "no usable email in the id_token")
	}
	tenantID := connection.TenantID
	session, err := s.accounts.SignInFederated(ctx, auth.FederatedSignIn{
		ProviderID: providerPrefix + tenantID, Subject: connection.Issuer + "#" + claims.Subject,
		Email: strings.ToLower(claims.Email), Name: claims.Name, OrganizationID: tenantID, Client: from,
		Covers: func(ctx context.Context, tx db.Unscoped, email string) (bool, error) {
			return Covers(ctx, tx, tenantID, email)
		},
		Enroll: func(ctx context.Context, tx db.Unscoped, userID string) error {
			return s.members.EnsureMember(ctx, tx, tenantID, userID, connection.DefaultRole)
		},
	})
	switch {
	case errors.Is(err, auth.ErrEmailNotCovered):
		return auth.NewSession{}, &signInError{code: codeEmailNotCovered, cause: err}
	case errors.Is(err, auth.ErrMembershipRefused):
		return auth.NewSession{}, &signInError{code: codeFailed, cause: err}
	}
	return session, err
}
