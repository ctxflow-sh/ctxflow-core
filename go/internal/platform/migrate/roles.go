package migrate

import (
	"context"
	_ "embed" // roles.sql
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// The variables `ctxflow bootstrap-roles` reads.
const (
	// AdminURLVar is the connection of the admin (a superuser, or a role with CREATEROLE and BYPASSRLS). When it is not
	// set the libpq environment (PGHOST, PGUSER, PGPASSWORD, PGDATABASE, ...) names the connection.
	AdminURLVar = "CTXFLOW_ADMIN_URL"
	// OwnerLoginVar and AppLoginVar name the variables with the passwords given to the roles ctxflow and ctxflow_app.
	OwnerLoginVar = "CTXFLOW_OWNER_PASSWORD"
	AppLoginVar   = "CTXFLOW_APP_PASSWORD"
	// DatabaseNameVar is the database the roles are made for; the admin connection must point at it.
	DatabaseNameVar = "CTXFLOW_DB"
	// defaultDatabaseName is the database when DatabaseNameVar is not set.
	defaultDatabaseName = "ctxflow"
)

// rolesSQL is the whole bootstrap, one script (docker/initdb/01-roles.sh carries the same text). It reads its inputs
// from the settings ctxflow.owner_password, ctxflow.app_password and ctxflow.target_db.
//
//go:embed roles.sql
var rolesSQL string

// roleNames are the roles the admin may not be.
var roleNames = []string{"ctxflow", "ctxflow_app", "ctxflow_key_resolver", "ctxflow_chain_scanner", "ctxflow_purger"}

const rolesPermissionHint = `bootstrap-roles: the admin user cannot create or alter the roles.
  The admin must be a superuser, or (PostgreSQL 16+) have CREATEROLE and BYPASSRLS (the roles ctxflow_key_resolver, ctxflow_chain_scanner and ctxflow_purger are BYPASSRLS) and the ADMIN OPTION on the existing ctxflow roles (the creator has it), plus CREATEDB to hand the database over, and CREATEDB or REPLICATION when an existing ctxflow role has that attribute and it has to be removed. A managed Postgres owner role often has CREATEROLE, CREATEDB and BYPASSRLS. Otherwise create the roles by hand (see the README, Database roles).`

// BootstrapRoles is `ctxflow bootstrap-roles`: it creates the five roles of ctxflow and hands the database to the
// owner, in one transaction (a failure leaves nothing half-applied). It can run again: the attributes, passwords and
// grants are set to the same values each time. Passwords travel as bound values and are never written to out.
func BootstrapRoles(ctx context.Context, getenv func(string) string, out io.Writer) (err error) {
	ownerPassword, appPassword := getenv(OwnerLoginVar), getenv(AppLoginVar)
	if ownerPassword == "" || appPassword == "" {
		return fmt.Errorf("bootstrap-roles: %s and %s are required", OwnerLoginVar, AppLoginVar)
	}
	target := strings.TrimSpace(getenv(DatabaseNameVar))
	if target == "" {
		target = defaultDatabaseName
	}
	url := strings.TrimSpace(getenv(AdminURLVar))
	secrets := []string{url, ownerPassword, appPassword}
	defer func() { err = redact(err, secrets) }()

	cfg, err := pgx.ParseConfig(url)
	if err != nil {
		return errors.New("bootstrap-roles: the admin connection is not valid (check " + AdminURLVar + " or the PG* variables)")
	}
	conn, err := pgx.ConnectConfig(ctx, cfg)
	if err != nil {
		return fmt.Errorf("bootstrap-roles: cannot connect with the admin connection: %w", err)
	}
	defer func() { _ = conn.Close(context.WithoutCancel(ctx)) }()

	if err := checkAdminConnection(ctx, conn, target); err != nil {
		return err
	}
	if err := applyRoles(ctx, conn, ownerPassword, appPassword, target); err != nil {
		return err
	}
	_, _ = fmt.Fprintf(out, "bootstrap-roles: roles ready (%s), database '%s' owned by ctxflow.\n", strings.Join(roleNames, ", "), target)
	return nil
}

// checkAdminConnection stops when the connection points at another database than target or the admin is a ctxflow role.
func checkAdminConnection(ctx context.Context, conn *pgx.Conn, target string) error {
	var db, admin string
	if err := conn.QueryRow(ctx, "SELECT current_database(), current_user").Scan(&db, &admin); err != nil {
		return fmt.Errorf("bootstrap-roles: cannot connect with the admin connection: %w", err)
	}
	if db != target {
		return fmt.Errorf("bootstrap-roles: the admin connection points at database '%s', not '%s'. Create '%s' first and put it in %s (or set %s)",
			db, target, target, AdminURLVar, DatabaseNameVar)
	}
	if slices.Contains(roleNames, admin) {
		return fmt.Errorf("bootstrap-roles: the admin user must not be '%s': use a different role (a superuser, or CREATEROLE + BYPASSRLS)", admin)
	}
	return nil
}

// applyRoles runs roles.sql in one transaction. The inputs reach it as settings that live until the commit.
func applyRoles(ctx context.Context, conn *pgx.Conn, ownerPassword, appPassword, target string) error {
	tx, err := conn.Begin(ctx)
	if err != nil {
		return fmt.Errorf("bootstrap-roles: %w", err)
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
	for _, in := range [][2]string{
		{"ctxflow.owner_password", ownerPassword},
		{"ctxflow.app_password", appPassword},
		{"ctxflow.target_db", target},
	} {
		if _, err := tx.Exec(ctx, "SELECT set_config($1, $2, true)", in[0], in[1]); err != nil {
			return fmt.Errorf("bootstrap-roles: %w", err)
		}
	}
	// No arguments: the simple protocol, so that the file may hold many statements.
	if _, err := tx.Exec(ctx, rolesSQL); err != nil {
		return rolesError(err)
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("bootstrap-roles: %w", err)
	}
	return nil
}

// rolesError is the error of the script: our own messages (prefix "bootstrap-roles:") say what is wrong; any other
// permission problem gets the general rule.
func rolesError(err error) error {
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) {
		return fmt.Errorf("bootstrap-roles: %w", err)
	}
	if strings.HasPrefix(pgErr.Message, "bootstrap-roles:") {
		return errors.New(pgErr.Message)
	}
	msg := strings.ToLower(pgErr.Message)
	for _, marker := range []string{"bypassrls", "permission denied", "must be superuser", "must have"} {
		if strings.Contains(msg, marker) {
			return fmt.Errorf("bootstrap-roles: %s\n%s", pgErr.Message, rolesPermissionHint)
		}
	}
	return fmt.Errorf("bootstrap-roles: %s", pgErr.Message)
}

// minRedactLen is the shortest secret that redact removes from a message.
const minRedactLen = 8

// redact removes every secret from the text of err.
func redact(err error, secrets []string) error {
	if err == nil {
		return nil
	}
	text := err.Error()
	for _, s := range secrets {
		// A short secret, or one equal to a role name (the dev password `ctxflow`), would mangle the message.
		if len(s) >= minRedactLen && !slices.Contains(roleNames, s) {
			text = strings.ReplaceAll(text, s, "<redacted>")
		}
	}
	return errors.New(text)
}
