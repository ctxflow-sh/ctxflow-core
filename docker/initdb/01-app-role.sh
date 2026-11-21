#!/bin/sh
# Creates the application role before the migrations run (first start of an empty volume only).
# The role is LOGIN, NOBYPASSRLS and owns nothing; its grants come from the migrations.
set -eu
psql -v ON_ERROR_STOP=1 -v app_password="${CTXFLOW_APP_PASSWORD:-ctxflow_app}" \
  --username "$POSTGRES_USER" --dbname "$POSTGRES_DB" <<'SQL'
CREATE ROLE ctxflow_app LOGIN NOBYPASSRLS NOSUPERUSER NOCREATEDB NOCREATEROLE PASSWORD :'app_password';
SQL
