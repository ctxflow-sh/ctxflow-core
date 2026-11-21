#!/bin/sh
# Bootstraps the roles on the first start of an empty volume, as the compose superuser.
# ctxflow: owner of the database and its tables, runs migrations; NOSUPERUSER NOBYPASSRLS.
# ctxflow_app: used by the app; owns nothing; its grants come from the migrations.
# ctxflow_key_resolver: NOLOGIN BYPASSRLS, owns the API key lookup function only.
# ctxflow_chain_scanner: NOLOGIN BYPASSRLS, owns the pending-chains function of the normalizer only.
set -eu
psql -v ON_ERROR_STOP=1 \
  -v owner_password="${CTXFLOW_OWNER_PASSWORD:-ctxflow}" \
  -v app_password="${CTXFLOW_APP_PASSWORD:-ctxflow_app}" \
  --username "$POSTGRES_USER" --dbname "$POSTGRES_DB" <<'SQL'
CREATE ROLE ctxflow LOGIN NOSUPERUSER NOBYPASSRLS NOCREATEDB NOCREATEROLE PASSWORD :'owner_password';
ALTER DATABASE ctxflow OWNER TO ctxflow;
CREATE ROLE ctxflow_app NOLOGIN NOSUPERUSER NOBYPASSRLS NOCREATEDB NOCREATEROLE;
ALTER ROLE ctxflow_app LOGIN PASSWORD :'app_password';
-- Owner of ctxflow_resolve_api_key (migration 0004): the only BYPASSRLS role, no login, SELECT on a few api_key columns.
-- Only a superuser can create it; the owner is a member so the migration can hand the function over.
CREATE ROLE ctxflow_key_resolver NOLOGIN BYPASSRLS NOSUPERUSER NOCREATEDB NOCREATEROLE;
GRANT ctxflow_key_resolver TO ctxflow WITH INHERIT FALSE, SET TRUE;
-- Owner of ctxflow_pending_chains (migration 0010): chain keys whose ledger is ahead of the normalizer cursor.
CREATE ROLE ctxflow_chain_scanner NOLOGIN BYPASSRLS NOSUPERUSER NOCREATEDB NOCREATEROLE;
GRANT ctxflow_chain_scanner TO ctxflow WITH INHERIT FALSE, SET TRUE;
SQL
