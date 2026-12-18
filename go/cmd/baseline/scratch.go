package main

import (
	"bytes"
	"context"
	"database/sql"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	_ "github.com/jackc/pgx/v5/stdlib" // registers the "pgx" driver
)

// scratch is a disposable database with the roles of docker/initdb/01-roles.sh.
type scratch struct {
	cfg   config
	name  string
	admin *sql.DB // the superuser, on the postgres database
}

// newScratch creates the database and its roles. Call drop when done.
func newScratch(ctx context.Context, cfg config, admin *sql.DB, label string) (*scratch, error) {
	s := &scratch{cfg: cfg, name: fmt.Sprintf("ctxflow_baseline_%d_%s", os.Getpid(), label), admin: admin}
	if _, err := admin.ExecContext(ctx, "CREATE DATABASE "+s.name); err != nil {
		return nil, fmt.Errorf("create database %s: %w", s.name, err)
	}
	adminURL, err := withLogin(cfg.adminURL, "", "", s.name)
	if err != nil {
		return nil, err
	}
	script, err := rolesScript(cfg.repo)
	if err != nil {
		return s, err
	}
	// The script comes in on stdin: the command line stays constant.
	cmd := exec.CommandContext(ctx, "sh", "-s")
	cmd.Stdin = bytes.NewReader(script)
	cmd.Env = append(os.Environ(), "CTXFLOW_ADMIN_URL="+adminURL, "CTXFLOW_DB="+s.name,
		"CTXFLOW_OWNER_PASSWORD="+cfg.ownerPassword, "CTXFLOW_APP_PASSWORD="+cfg.appPassword)
	if _, err := output(cmd); err != nil {
		return s, fmt.Errorf("bootstrap-roles: %w", err)
	}
	return s, nil
}

func (s *scratch) drop() {
	_, _ = s.admin.ExecContext(context.WithoutCancel(context.Background()), "DROP DATABASE IF EXISTS "+s.name+" WITH (FORCE)")
}

// ownerURL is the URL of the owner role (ctxflow) on the scratch database.
func (s *scratch) ownerURL() string {
	u, _ := withLogin(s.cfg.adminURL, "ctxflow", s.cfg.ownerPassword, s.name)
	return u
}

// adminDBURL is the URL of the superuser on the scratch database.
func (s *scratch) adminDBURL() string {
	u, _ := withLogin(s.cfg.adminURL, "", "", s.name)
	return u
}

// rolesScript reads docker/initdb/01-roles.sh.
func rolesScript(repo string) ([]byte, error) {
	root, err := os.OpenRoot(filepath.Join(repo, "docker", "initdb"))
	if err != nil {
		return nil, fmt.Errorf("open docker/initdb: %w", err)
	}
	defer func() { _ = root.Close() }()
	return root.ReadFile("01-roles.sh")
}

// libpqEnv returns the environment that points pg_dump at rawURL as a plain database (no argument carries it).
func libpqEnv(rawURL string) ([]string, error) {
	u, err := url.Parse(rawURL)
	if err != nil {
		return nil, fmt.Errorf("database URL: %w", err)
	}
	password, _ := u.User.Password()
	env := append(os.Environ(), "PGHOST="+u.Hostname(), "PGUSER="+u.User.Username(), "PGDATABASE="+strings.TrimPrefix(u.Path, "/"))
	if port := u.Port(); port != "" {
		env = append(env, "PGPORT="+port)
	}
	if password != "" {
		env = append(env, "PGPASSWORD="+password)
	}
	return env, nil
}

// dump returns the normalized pg_dump of the database without the bookkeeping of either migrator. Schema is dumped as
// the owner; data (there should be none) as the superuser, because of row level security.
func (s *scratch) dump(ctx context.Context, dataOnly bool) (string, error) {
	var cmd *exec.Cmd
	target := s.ownerURL()
	if dataOnly {
		target = s.adminDBURL()
		cmd = exec.CommandContext(ctx, "pg_dump", "--data-only", "--exclude-schema=drizzle", "--exclude-table=goose_db_version")
	} else {
		cmd = exec.CommandContext(ctx, "pg_dump", "--schema-only", "--exclude-schema=drizzle", "--exclude-table=goose_db_version")
	}
	env, err := libpqEnv(target)
	if err != nil {
		return "", err
	}
	cmd.Env = env
	out, err := output(cmd)
	if err != nil {
		return "", err
	}
	return normalize(out), nil
}

// catalog lists owners, ACLs, RLS flags and default privileges straight from the catalog, with the ACL items sorted
// (pg_dump hides the grantor of a grant, and the order of the items depends on the order of the grants).
func (s *scratch) catalog(ctx context.Context) (string, error) {
	db, err := sql.Open("pgx", s.adminDBURL())
	if err != nil {
		return "", err
	}
	defer func() { _ = db.Close() }()
	const q = `
WITH ns AS (SELECT oid, nspname FROM pg_namespace WHERE nspname IN ('public', 'licensing')),
acl(oid, kind, name, owner, a, extra) AS (
  SELECT p.oid, 'function', p.oid::regprocedure::text, pg_get_userbyid(p.proowner), p.proacl, '' FROM pg_proc p JOIN ns ON ns.oid = p.pronamespace
  UNION ALL SELECT c.oid, 'relation', c.oid::regclass::text, pg_get_userbyid(c.relowner), c.relacl,
      c.relkind::text || ' rls=' || c.relrowsecurity || '/' || c.relforcerowsecurity
    FROM pg_class c JOIN ns ON ns.oid = c.relnamespace WHERE c.relname NOT LIKE 'goose_db_version%'
  UNION ALL SELECT n.oid, 'schema', n.nspname, pg_get_userbyid(n.nspowner), n.nspacl, '' FROM pg_namespace n WHERE n.nspname IN ('public', 'licensing')
  UNION ALL SELECT t.oid, 'type', t.oid::regtype::text, pg_get_userbyid(t.typowner), t.typacl, '' FROM pg_type t JOIN ns ON ns.oid = t.typnamespace WHERE t.typtype IN ('d', 'e', 'c') AND t.typrelid = 0
  UNION ALL SELECT d.oid, 'default-acl', coalesce(d.defaclnamespace::regnamespace::text, '*') || ' ' || d.defaclobjtype::text, pg_get_userbyid(d.defaclrole), d.defaclacl, ''
    FROM pg_default_acl d
  UNION ALL SELECT a.attrelid, 'column', a.attrelid::regclass::text || '.' || a.attname, '', a.attacl, ''
    FROM pg_attribute a JOIN pg_class c ON c.oid = a.attrelid JOIN ns ON ns.oid = c.relnamespace WHERE a.attacl IS NOT NULL
)
SELECT kind || ' ' || name || ' owner=' || owner || ' ' || extra || ' acl=' ||
  coalesce((SELECT string_agg(x::text, ',' ORDER BY x::text) FROM unnest(a) x), '-')
FROM acl ORDER BY 1`
	rows, err := db.QueryContext(ctx, q)
	if err != nil {
		return "", fmt.Errorf("read catalog ACLs: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var b strings.Builder
	for rows.Next() {
		var line string
		if err := rows.Scan(&line); err != nil {
			return "", err
		}
		b.WriteString(line + "\n")
	}
	return b.String(), rows.Err()
}

// appPrivileges lists the privileges of the app role on the goose version table, sorted.
func (s *scratch) appPrivileges(ctx context.Context) (string, error) {
	db, err := sql.Open("pgx", s.adminDBURL())
	if err != nil {
		return "", err
	}
	defer func() { _ = db.Close() }()
	rows, err := db.QueryContext(ctx, `SELECT c.relname || ' ' || a.privilege_type
		FROM pg_class c, aclexplode(c.relacl) a
		WHERE c.relname IN ('goose_db_version', 'goose_db_version_id_seq') AND a.grantee = 'ctxflow_app'::regrole
		ORDER BY 1`)
	if err != nil {
		return "", err
	}
	defer func() { _ = rows.Close() }()
	var b strings.Builder
	for rows.Next() {
		var line string
		if err := rows.Scan(&line); err != nil {
			return "", err
		}
		b.WriteString(line + "\n")
	}
	return b.String(), rows.Err()
}
