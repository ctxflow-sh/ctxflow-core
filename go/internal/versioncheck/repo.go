package versioncheck

import (
	"context"
	"fmt"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/db"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/lookup"
)

// state is the stored outcome of the last valid check. Its fields are nil until there is one.
type state struct {
	checkedAt      *time.Time
	checkedVersion *string
	answer         []byte
}

// takeTurn takes the turn of the next request and returns the id to send; false when no request is due. pingID is the
// id of a new row.
func takeTurn(ctx context.Context, tx db.Unscoped, pingID string) (string, bool, error) {
	id, err := New(db.Q(tx)).ClaimTurn(ctx, pingID)
	return lookup.Found(id, err, "take the version check turn")
}

// saveAnswer stores a valid answer about version.
func saveAnswer(ctx context.Context, tx db.Unscoped, pingID, version string, answer []byte) error {
	if err := New(db.Q(tx)).StoreAnswer(ctx, StoreAnswerParams{PingID: pingID, Version: &version, Answer: answer}); err != nil {
		return fmt.Errorf("save the version check answer: %w", err)
	}
	return nil
}

// postpone moves the next turn to at least wait from now.
func postpone(ctx context.Context, tx db.Unscoped, pingID string, wait time.Duration) error {
	if err := New(db.Q(tx)).DelayNextCheck(ctx, DelayNextCheckParams{PingID: pingID, Seconds: wait.Seconds()}); err != nil {
		return fmt.Errorf("postpone the version check: %w", err)
	}
	return nil
}

// readState returns the stored outcome; the zero state when no check ran.
func readState(ctx context.Context, tx db.Unscoped) (state, error) {
	row, err := New(db.Q(tx)).GetState(ctx)
	row, found, err := lookup.Found(row, err, "read the version check")
	if !found {
		return state{}, err
	}
	return state{checkedAt: row.CheckedAt, checkedVersion: row.CheckedVersion, answer: row.Answer}, nil
}
