//go:build integration

package integration

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// EmptyInstance is a database with no user in it, as a fresh instance has.
type EmptyInstance struct {
	// AppURL and AdminURL are the URLs of the app role and of the superuser on the copy.
	AppURL   string
	AdminURL string
}

// postgresErrorObjectInUse is SQLSTATE 55006: the template database has connections.
const postgresErrorObjectInUse = "55006"

// NewEmptyInstance copies the test database into a new one with no user in it, as a fresh instance is, and drops
// the copy when the test ends. The copy cannot be made while anyone is connected to the template, so make it before
// you start a server on the template (or between servers); servers of an earlier file may still be closing their
// connections, so it waits for them (no connection is ever terminated).
func NewEmptyInstance(t testing.TB) EmptyInstance {
	t.Helper()
	ctx := context.Background()
	u, err := url.Parse(AdminURL)
	if err != nil {
		t.Fatalf("empty instance: %v", err)
	}
	template := strings.TrimPrefix(u.Path, "/")
	name := "empty_" + strings.ReplaceAll(uuid.NewString(), "-", "")[:12]
	maintenance, err := pgx.Connect(ctx, onDatabase(AdminURL, "postgres"))
	if err != nil {
		t.Fatalf("empty instance: %v", err)
	}
	defer func() { _ = maintenance.Close(ctx) }()
	for attempt := 1; ; attempt++ {
		_, err = maintenance.Exec(ctx, fmt.Sprintf("create database %s template %s", name, template))
		var pgErr *pgconn.PgError
		if err == nil {
			break
		}
		if !errors.As(err, &pgErr) || pgErr.Code != postgresErrorObjectInUse || attempt >= 40 {
			t.Fatalf("empty instance: %v", err)
		}
		time.Sleep(500 * time.Millisecond)
	}
	t.Cleanup(func() { dropDatabase(name) })
	// The template can hold what other files seeded: the copy starts without users.
	copyConn, err := pgx.Connect(ctx, onDatabase(AdminURL, name))
	if err != nil {
		t.Fatalf("empty instance: %v", err)
	}
	defer func() { _ = copyConn.Close(ctx) }()
	// Only in the copy: the owner rule would refuse to remove the members of organizations that earlier files seeded.
	for _, stmt := range []string{`alter table member disable trigger member_keep_owner`, `delete from "user"`} {
		if _, err := copyConn.Exec(ctx, stmt); err != nil {
			t.Fatalf("empty instance: %v", err)
		}
	}
	return EmptyInstance{AppURL: onDatabase(AppURL, name), AdminURL: onDatabase(AdminURL, name)}
}

// dropDatabase removes a database, forcing its connections closed.
func dropDatabase(name string) {
	ctx := context.Background()
	conn, err := pgx.Connect(ctx, onDatabase(AdminURL, "postgres"))
	if err != nil {
		return
	}
	defer func() { _ = conn.Close(ctx) }()
	_, _ = conn.Exec(ctx, fmt.Sprintf("drop database if exists %s with (force)", name))
}
