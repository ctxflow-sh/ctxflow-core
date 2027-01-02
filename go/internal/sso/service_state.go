package sso

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/license"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/secretbox"
)

// stateLifetime is how long the person has to sign in at the provider.
const stateLifetime = 10 * time.Minute

// stateStore keeps the single-use values of the sign-ins.
type stateStore interface {
	KeepState(ctx context.Context, key, value string, lifetime time.Duration) error
	TakeState(ctx context.Context, key string) (value string, found bool, err error)
}

// signInState is what the start remembers until the callback, besides the organization.
type signInState struct {
	CallbackURL  string `json:"callbackURL"`
	ErrorURL     string `json:"errorURL,omitempty"`
	CodeVerifier string `json:"codeVerifier"`
	Nonce        string `json:"nonce"`
}

// storedState is the stored form of a state.
type storedState struct {
	TenantID string `json:"tenantId"`
	signInState
}

// keepSignInState stores the sign-in that state names, of the organization org.
func keepSignInState(ctx context.Context, store stateStore, state string, org license.Organization, st signInState) error {
	value, err := json.Marshal(storedState{TenantID: org.ID(), signInState: st})
	if err != nil {
		return fmt.Errorf("encode sso state: %w", err)
	}
	return store.KeepState(ctx, secretbox.SHA256Base64(state), string(value), stateLifetime)
}

// takeSignInState consumes a state: once, and only while it lives. found is false for any other.
func takeSignInState(ctx context.Context, store stateStore, state string) (org license.Organization, st signInState, found bool, err error) {
	if state == "" {
		return org, st, false, nil
	}
	value, found, err := store.TakeState(ctx, secretbox.SHA256Base64(state))
	var stored storedState
	if err != nil || !found || json.Unmarshal([]byte(value), &stored) != nil {
		return org, st, false, err
	}
	return license.OrganizationOf(stored.TenantID), stored.signInState, true, nil
}
