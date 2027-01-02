package auth

import (
	"context"
	"errors"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/db"
)

// KeepState stores what a sign-in remembers until its callback, under an identifier that names its flow.
func (s *Accounts) KeepState(ctx context.Context, identifier, value string, lifetime time.Duration) error {
	id, err := NewID()
	if err != nil {
		return err
	}
	now := s.now()
	return s.write(ctx, func(ctx context.Context, tx db.Unscoped) error {
		return storeVerification(ctx, tx, id, identifier, value, now.Add(lifetime), now)
	})
}

// TakeState consumes what KeepState stored, once; found is false when there is none or it expired.
func (s *Accounts) TakeState(ctx context.Context, identifier string) (value string, found bool, err error) {
	err = s.write(ctx, func(ctx context.Context, tx db.Unscoped) error {
		taken, err := takeVerification(ctx, tx, identifier)
		if errors.Is(err, errGone) {
			return nil // the consumption of an expired row is committed
		}
		value, found = taken, err == nil
		return err
	})
	return value, found, err
}
