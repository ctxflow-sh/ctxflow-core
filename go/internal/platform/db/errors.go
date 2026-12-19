package db

import (
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// ErrNoRows is returned by a single-row query (sqlc :one, CollectOne) that found nothing. It is pgx's error,
// re-exported so that repos do not import pgx.
var ErrNoRows = pgx.ErrNoRows

// uniqueViolation is the SQLSTATE of a unique constraint violation.
const uniqueViolation = "23505"

// UniqueViolation reports whether err is a unique constraint violation and, when it is, the name of the constraint.
func UniqueViolation(err error) (constraint string, ok bool) {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == uniqueViolation {
		return pgErr.ConstraintName, true
	}
	return "", false
}

// ErrorCode is the SQLSTATE of a database error, or "" when err is not one. A database function that raises with a
// chosen ERRCODE (the erasure functions do) is told apart by it.
func ErrorCode(err error) string {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		return pgErr.Code
	}
	return ""
}

// lastOwnerConstraint is the constraint the member_keep_owner trigger raises when a change would leave an
// organization without an owner.
const lastOwnerConstraint = "member_keep_owner"

// checkViolation is the SQLSTATE of a check violation.
const checkViolation = "23514"

// LastOwnerViolation reports whether err is the database refusing a change that would leave an organization without an
// owner.
func LastOwnerViolation(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == checkViolation && pgErr.ConstraintName == lastOwnerConstraint
}

// IsStatementTimeout reports whether err is Postgres cancelling a statement that ran past statement_timeout.
func IsStatementTimeout(err error) bool { return ErrorCode(err) == "57014" }

// IsAcquireTimeout reports whether err is a request that waited AcquireTimeout for a free connection of the pool.
func IsAcquireTimeout(err error) bool { return errors.Is(err, ErrAcquireTimeout) }

// Wrap names what failed: err prefixed with what, or nil when err is nil.
func Wrap(err error, what string) error {
	if err != nil {
		return fmt.Errorf("%s: %w", what, err)
	}
	return nil
}
