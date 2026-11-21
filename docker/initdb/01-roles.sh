#!/bin/sh
# Bootstraps the roles on the first start of an empty volume, as the compose superuser.
# ctxflow: owner of the database and its tables, runs migrations; NOSUPERUSER NOBYPASSRLS.
# ctxflow_app: used by the app; owns nothing; its grants come from the migrations.
set -eu
psql -v ON_ERROR_STOP=1 \
  -v owner_password="${CTXFLOW_OWNER_PASSWORD:-ctxflow}" \
  -v app_password="${CTXFLOW_APP_PASSWORD:-ctxflow_app}" \
  --username "$POSTGRES_USER" --dbname "$POSTGRES_DB" <<'SQL'
CREATE ROLE ctxflow LOGIN NOSUPERUSER NOBYPASSRLS NOCREATEDB NOCREATEROLE PASSWORD :'owner_password';
ALTER DATABASE ctxflow OWNER TO ctxflow;
CREATE ROLE ctxflow_app NOLOGIN NOSUPERUSER NOBYPASSRLS NOCREATEDB NOCREATEROLE;
ALTER ROLE ctxflow_app LOGIN PASSWORD :'app_password';
SQL
