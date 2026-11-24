#!/bin/sh
# Creates the four roles and the owner of the database. Idempotent: roles that exist are kept, then their
# attributes, passwords and grants are set again to the exact values below.
# Used by the compose initdb (first start of an empty volume, as the compose superuser) and by the
# image command `bootstrap-roles` (with CTXFLOW_ADMIN_URL).
# ctxflow: owner of the database and its tables, runs migrations; NOSUPERUSER NOBYPASSRLS.
# ctxflow_app: used by the app; owns nothing; its grants come from the migrations.
# ctxflow_key_resolver: NOLOGIN BYPASSRLS, owns the API key lookup function only.
# ctxflow_chain_scanner: NOLOGIN BYPASSRLS, owns the pending-chains function of the normalizer only.
# Connection: the libpq environment (PGHOST, PGPORT, PGUSER, PGPASSWORD, PGDATABASE, PGSSLMODE; preferred,
# nothing in argv), or CTXFLOW_ADMIN_URL (a postgres:// URL, passwords %-encoded; visible in argv), or
# POSTGRES_USER and POSTGRES_DB plus the libpq variables (compose initdb). The database must exist and be the one the connection points at.
# Variables: CTXFLOW_DB (target database, default POSTGRES_DB or ctxflow), CTXFLOW_OWNER_PASSWORD and
# CTXFLOW_APP_PASSWORD (required with CTXFLOW_ADMIN_URL; dev defaults otherwise). Needs psql 15+ (\getenv):
# secrets go through the environment, never argv.
set -eu

fail() {
  echo "bootstrap-roles: $*" >&2
  exit 1
}

run_psql() {
  if [ -n "${CTXFLOW_ADMIN_URL:-}" ]; then
    psql "$CTXFLOW_ADMIN_URL" "$@"
  elif [ -n "${POSTGRES_USER:-}" ]; then
    psql --username "$POSTGRES_USER" --dbname "${POSTGRES_DB:-$POSTGRES_USER}" "$@"
  else
    # libpq environment (PGHOST, PGPORT, PGUSER, PGPASSWORD, PGDATABASE, PGSSLMODE): no secret in argv.
    psql "$@"
  fi
}

if [ -n "${CTXFLOW_ADMIN_URL:-}" ] || [ -z "${POSTGRES_USER:-}" ]; then
  # Production path: never fall back to a guessable password.
  : "${CTXFLOW_OWNER_PASSWORD:?bootstrap-roles: CTXFLOW_OWNER_PASSWORD is required}"
  : "${CTXFLOW_APP_PASSWORD:?bootstrap-roles: CTXFLOW_APP_PASSWORD is required}"
fi
CTXFLOW_OWNER_PASSWORD="${CTXFLOW_OWNER_PASSWORD:-ctxflow}"
CTXFLOW_APP_PASSWORD="${CTXFLOW_APP_PASSWORD:-ctxflow_app}"
CTXFLOW_DB="${CTXFLOW_DB:-${POSTGRES_DB:-ctxflow}}"
export CTXFLOW_OWNER_PASSWORD CTXFLOW_APP_PASSWORD CTXFLOW_DB

if ! who=$(run_psql -Atq -c "SELECT current_database() || ' ' || current_user" 2>&1); then
  fail "cannot connect with the admin connection: $who"
fi
db="${who% *}"
admin="${who#* }"
[ "$db" = "$CTXFLOW_DB" ] || fail "the admin connection points at database '$db', not '$CTXFLOW_DB'. Create '$CTXFLOW_DB' first and put it in CTXFLOW_ADMIN_URL (or set CTXFLOW_DB)."
case "$admin" in
  ctxflow | ctxflow_app | ctxflow_key_resolver | ctxflow_chain_scanner)
    fail "the admin user must not be '$admin': use a different role (a superuser)." ;;
esac

if ! out=$(run_psql -v ON_ERROR_STOP=1 2>&1 <<'SQL'
\getenv owner_password CTXFLOW_OWNER_PASSWORD
\getenv app_password CTXFLOW_APP_PASSWORD
\getenv target_db CTXFLOW_DB
SELECT 'CREATE ROLE ctxflow' WHERE NOT EXISTS (SELECT FROM pg_roles WHERE rolname = 'ctxflow') \gexec
ALTER ROLE ctxflow LOGIN NOBYPASSRLS NOCREATEDB NOCREATEROLE PASSWORD :'owner_password';
-- PUBLIC has TEMPORARY on every database (migration 0002 revokes it; a restored database needs it again). Before the hand-over: a non-superuser admin may only revoke while it owns the database.
SELECT format('REVOKE TEMPORARY ON DATABASE %I FROM PUBLIC', :'target_db') \gexec
-- A non-superuser admin (managed Postgres: CREATEROLE + BYPASSRLS) needs SET on the role to hand the database over,
-- and to inherit it to read the tables for pg_dump (BYPASSRLS skips policies, not table privileges).
-- (A repeated GRANT leaves the options of an existing grant as they are, so replace it.)
SELECT format('REVOKE ctxflow FROM %1$I; GRANT ctxflow TO %1$I WITH INHERIT TRUE, SET TRUE', current_user)
  WHERE NOT (SELECT rolsuper FROM pg_roles WHERE rolname = current_user) \gexec
SELECT format('ALTER DATABASE %I OWNER TO ctxflow', :'target_db') \gexec
SELECT 'CREATE ROLE ctxflow_app' WHERE NOT EXISTS (SELECT FROM pg_roles WHERE rolname = 'ctxflow_app') \gexec
ALTER ROLE ctxflow_app LOGIN NOBYPASSRLS NOCREATEDB NOCREATEROLE PASSWORD :'app_password';
-- Owner of ctxflow_resolve_api_key (migration 0004): the only BYPASSRLS role, no login, SELECT on a few api_key columns.
-- Only a superuser can create it; the owner is a member so the migration can hand the function over.
SELECT 'CREATE ROLE ctxflow_key_resolver' WHERE NOT EXISTS (SELECT FROM pg_roles WHERE rolname = 'ctxflow_key_resolver') \gexec
ALTER ROLE ctxflow_key_resolver NOLOGIN BYPASSRLS NOCREATEDB NOCREATEROLE;
GRANT ctxflow_key_resolver TO ctxflow WITH INHERIT FALSE, SET TRUE;
-- Owner of ctxflow_pending_chains (migration 0010): chain keys whose ledger is ahead of the normalizer cursor.
SELECT 'CREATE ROLE ctxflow_chain_scanner' WHERE NOT EXISTS (SELECT FROM pg_roles WHERE rolname = 'ctxflow_chain_scanner') \gexec
ALTER ROLE ctxflow_chain_scanner NOLOGIN BYPASSRLS NOCREATEDB NOCREATEROLE;
GRANT ctxflow_chain_scanner TO ctxflow WITH INHERIT FALSE, SET TRUE;
-- A non-superuser admin also needs SET on the two function owners to restore a dump (ALTER FUNCTION ... OWNER TO).
SELECT format('REVOKE %1$I FROM %2$I; GRANT %1$I TO %2$I WITH INHERIT FALSE, SET TRUE', r, current_user)
  FROM unnest(ARRAY['ctxflow_key_resolver', 'ctxflow_chain_scanner']) AS r
  WHERE NOT (SELECT rolsuper FROM pg_roles WHERE rolname = current_user) \gexec
-- NOSUPERUSER on an existing role: only a superuser may issue it (PG16+ refuses it from CREATEROLE even when it changes
-- nothing). Roles are created NOSUPERUSER, so a non-superuser admin only has to check that none was made a superuser.
SELECT format('ALTER ROLE %I NOSUPERUSER', r)
  FROM unnest(ARRAY['ctxflow', 'ctxflow_app', 'ctxflow_key_resolver', 'ctxflow_chain_scanner']) AS r
  WHERE (SELECT rolsuper FROM pg_roles WHERE rolname = current_user) \gexec
DO $$ BEGIN
  IF EXISTS (SELECT FROM pg_roles WHERE rolsuper AND rolname IN ('ctxflow', 'ctxflow_app', 'ctxflow_key_resolver', 'ctxflow_chain_scanner')) THEN
    RAISE EXCEPTION 'one of the ctxflow roles is a SUPERUSER and the admin cannot change it';
  END IF;
END $$;
SQL
); then
  echo "$out" >&2
  if echo "$out" | grep -qi 'bypassrls\|permission denied\|must be superuser'; then
    echo "bootstrap-roles: the admin user cannot create the roles (BYPASSRLS needs a superuser)." >&2
    echo "  Use a superuser in CTXFLOW_ADMIN_URL. On managed Postgres without superuser, ask the provider for a user that can create BYPASSRLS roles, or create the roles by hand (see the README, Database roles)." >&2
  fi
  exit 1
fi
echo "$out"
echo "bootstrap-roles: roles ready (ctxflow, ctxflow_app, ctxflow_key_resolver, ctxflow_chain_scanner), database '$CTXFLOW_DB' owned by ctxflow."
