package oidcrp

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/go-jose/go-jose/v4/jwt"
)

const (
	// clockSkew is how far the clock of the provider may be from ours.
	clockSkew = 60 * time.Second
	// maxSubject is the longest subject that OpenID Connect allows.
	maxSubject = 255
)

// Claims is what a checked id_token says about the person.
type Claims struct {
	Subject, Email, Name string
}

// idToken is the payload of an id_token.
type idToken struct {
	jwt.Claims
	Nonce           string `json:"nonce"`
	AuthorizedParty string `json:"azp"`
	Email           string `json:"email"`
	Name            string `json:"name"`
}

// expected is what the id_token of one sign-in must say.
type expected struct {
	Issuer, ClientID, Nonce string
	Now                     time.Time
}

// parseClaims reads the payload of a signed id_token and checks it.
func parseClaims(payload []byte, want expected) (Claims, error) {
	var t idToken
	if err := json.Unmarshal(payload, &t); err != nil {
		return Claims{}, fmt.Errorf("decode the id_token: %w", err)
	}
	if err := t.check(want); err != nil {
		return Claims{}, fmt.Errorf("check the id_token: %w", err)
	}
	return Claims{Subject: t.Subject, Email: t.Email, Name: t.Name}, nil
}

func (t idToken) check(want expected) error {
	if t.Expiry == nil || t.IssuedAt == nil {
		return errors.New("exp or iat is missing")
	}
	if t.Subject == "" || len(t.Subject) > maxSubject {
		return errors.New("sub is missing or too long")
	}
	if want.Nonce == "" || t.Nonce != want.Nonce {
		return errors.New("nonce does not match")
	}
	if err := t.checkAudience(want.ClientID); err != nil {
		return err
	}
	// Issuer, exp, iat and nbf, with the allowed skew.
	return t.ValidateWithLeeway(jwt.Expected{Issuer: want.Issuer, Time: want.Now}, clockSkew)
}

// checkAudience wants the client in aud, and as azp when there is one or when aud has several.
func (t idToken) checkAudience(clientID string) error {
	if !slices.Contains(t.Audience, clientID) {
		return errors.New("aud lacks the client")
	}
	if (len(t.Audience) > 1 || t.AuthorizedParty != "") && t.AuthorizedParty != clientID {
		return errors.New("azp is not the client")
	}
	return nil
}
