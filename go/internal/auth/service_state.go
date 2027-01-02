package auth

import (
	"context"
	"errors"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/db"
)

// statePrefix is the namespace of KeepState in the verification table. Whatever key a caller gives, the row is never a
// magic link, a password reset, an email confirmation or the state of a social sign-in (which holds no colon).
const statePrefix = "sso-state:"

// KeepState stores what a single sign-on remembers until its callback, under a key of the caller.
func (s *Accounts) KeepState(ctx context.Context, key, value string, lifetime time.Duration) error {
	id, err := NewID()
	if err != nil {
		return err
	}
	now := s.now()
	return s.write(ctx, func(ctx context.Context, tx db.Unscoped) error {
		return storeVerification(ctx, tx, id, statePrefix+key, value, now.Add(lifetime), now)
	})
}

// TakeState consumes what KeepState stored, once; found is false when there is none or it expired.
func (s *Accounts) TakeState(ctx context.Context, key string) (value string, found bool, err error) {
	err = s.write(ctx, func(ctx context.Context, tx db.Unscoped) error {
		taken, err := takeVerification(ctx, tx, statePrefix+key)
		if errors.Is(err, errGone) {
			return nil // the consumption of an expired row is committed
		}
		value, found = taken, err == nil
		return err
	})
	return value, found, err
}
