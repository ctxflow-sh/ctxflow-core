package versioncheck

import (
	"context"
	"fmt"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/db"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/lookup"
)

// takeTurn takes the turn of the next request and returns the id to send and when the following one is due; false when
// no request is due. pingID is the id of a new row.
func takeTurn(ctx context.Context, tx db.Unscoped, pingID string) (ClaimTurnRow, bool, error) {
	row, err := New(db.Q(tx)).ClaimTurn(ctx, pingID)
	return lookup.Found(row, err, "take the version check turn")
}

// saveAnswer stores a valid answer about version.
func saveAnswer(ctx context.Context, tx db.Unscoped, pingID, version string, answer []byte) error {
	if err := New(db.Q(tx)).StoreAnswer(ctx, StoreAnswerParams{PingID: pingID, Version: &version, Answer: answer}); err != nil {
		return fmt.Errorf("save the version check answer: %w", err)
	}
	return nil
}

// postpone moves the next turn to at least wait from now and returns when it is due; due, the time before the call,
// when it cannot.
func postpone(ctx context.Context, tx db.Unscoped, pingID string, wait time.Duration, due time.Time) (time.Time, error) {
	next, err := New(db.Q(tx)).DelayNextCheck(ctx, DelayNextCheckParams{PingID: pingID, Seconds: wait.Seconds()})
	if err != nil {
		return due, fmt.Errorf("postpone the version check: %w", err)
	}
	return next, nil
}

// readState returns the next turn and the outcome of the last valid check; zero and nil fields when there is none.
func readState(ctx context.Context, tx db.Unscoped) (GetStateRow, error) {
	row, err := New(db.Q(tx)).GetState(ctx)
	row, _, err = lookup.Found(row, err, "read the version check")
	return row, err
}
