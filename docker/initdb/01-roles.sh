#!/bin/sh
# Creates the four roles. Idempotent: roles that exist are kept, passwords and grants are re-applied.
# Used by the compose initdb (first start of an empty volume, as the compose superuser) and by the
# image command `bootstrap-roles` (with CTXFLOW_ADMIN_URL).
# ctxflow: owner of the database and its tables, runs migrations; NOSUPERUSER NOBYPASSRLS.
# ctxflow_app: used by the app; owns nothing; its grants come from the migrations.
# ctxflow_key_resolver: NOLOGIN BYPASSRLS, owns the API key lookup function only.
# ctxflow_chain_scanner: NOLOGIN BYPASSRLS, owns the pending-chains function of the normalizer only.
# Connection: CTXFLOW_ADMIN_URL (a postgres:// URL) when set, else POSTGRES_USER and POSTGRES_DB plus the libpq variables.
set -eu

run_psql() {
  if [ -n "${CTXFLOW_ADMIN_URL:-}" ]; then
    psql "$CTXFLOW_ADMIN_URL" "$@"
  else
    psql --username "$POSTGRES_USER" --dbname "$POSTGRES_DB" "$@"
  fi
}

err=$(mktemp)
trap 'rm -f "$err"' EXIT
if ! run_psql -v ON_ERROR_STOP=1 \
  -v owner_password="${CTXFLOW_OWNER_PASSWORD:-ctxflow}" \
  -v app_password="${CTXFLOW_APP_PASSWORD:-ctxflow_app}" <<'SQL' 2>"$err"
SELECT 'CREATE ROLE ctxflow LOGIN NOSUPERUSER NOBYPASSRLS NOCREATEDB NOCREATEROLE'
  WHERE NOT EXISTS (SELECT FROM pg_roles WHERE rolname = 'ctxflow') \gexec
ALTER ROLE ctxflow LOGIN PASSWORD :'owner_password';
SELECT format('ALTER DATABASE %I OWNER TO ctxflow', current_database()) \gexec
SELECT 'CREATE ROLE ctxflow_app NOLOGIN NOSUPERUSER NOBYPASSRLS NOCREATEDB NOCREATEROLE'
  WHERE NOT EXISTS (SELECT FROM pg_roles WHERE rolname = 'ctxflow_app') \gexec
ALTER ROLE ctxflow_app LOGIN PASSWORD :'app_password';
-- Owner of ctxflow_resolve_api_key (migration 0004): the only BYPASSRLS role, no login, SELECT on a few api_key columns.
-- Only a superuser can create it; the owner is a member so the migration can hand the function over.
SELECT 'CREATE ROLE ctxflow_key_resolver NOLOGIN BYPASSRLS NOSUPERUSER NOCREATEDB NOCREATEROLE'
  WHERE NOT EXISTS (SELECT FROM pg_roles WHERE rolname = 'ctxflow_key_resolver') \gexec
GRANT ctxflow_key_resolver TO ctxflow WITH INHERIT FALSE, SET TRUE;
-- Owner of ctxflow_pending_chains (migration 0010): chain keys whose ledger is ahead of the normalizer cursor.
SELECT 'CREATE ROLE ctxflow_chain_scanner NOLOGIN BYPASSRLS NOSUPERUSER NOCREATEDB NOCREATEROLE'
  WHERE NOT EXISTS (SELECT FROM pg_roles WHERE rolname = 'ctxflow_chain_scanner') \gexec
GRANT ctxflow_chain_scanner TO ctxflow WITH INHERIT FALSE, SET TRUE;
SQL
then
  cat "$err" >&2
  if grep -qi 'bypassrls\|permission denied\|must be superuser' "$err"; then
    echo "bootstrap-roles: the admin user cannot create the roles (BYPASSRLS needs a superuser)." >&2
    echo "  Use a superuser in CTXFLOW_ADMIN_URL. On managed Postgres without superuser, ask the provider for a user that can create BYPASSRLS roles, or create the roles by hand (see the README, Database roles)." >&2
  fi
  exit 1
fi
cat "$err" >&2
echo "bootstrap-roles: roles ready (ctxflow, ctxflow_app, ctxflow_key_resolver, ctxflow_chain_scanner)."
