#!/bin/sh
# Creates the four roles and the owner of the database. Idempotent: roles that exist are kept, then their
# attributes, passwords and grants are set again to the exact values below.
# Used by the compose initdb (first start of an empty volume, as the compose superuser) and by the
# image command `bootstrap-roles` (with CTXFLOW_ADMIN_URL).
# Everything runs in one transaction (psql --single-transaction): a failure leaves nothing half-applied.
# Admin: a superuser, or (PostgreSQL 16+) a role with CREATEROLE and BYPASSRLS, plus CREATEDB when a ctxflow role
# has CREATEDB and REPLICATION when one has REPLICATION (a non-superuser may only change attributes it has itself).
# CREATEDB is also needed to hand the database over to ctxflow (ALTER DATABASE OWNER), unless ctxflow owns it already.
# Final state, checked at the end: no ctxflow role is SUPERUSER, CREATEDB, CREATEROLE or REPLICATION; the memberships
# ctxflow -> ctxflow_key_resolver / ctxflow_chain_scanner are INHERIT false, SET true, ADMIN false.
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
    fail "the admin user must not be '$admin': use a different role (a superuser, or CREATEROLE + BYPASSRLS)." ;;
esac

ROLES="'ctxflow', 'ctxflow_app', 'ctxflow_key_resolver', 'ctxflow_chain_scanner'"

if ! out=$(run_psql -v ON_ERROR_STOP=1 --single-transaction 2>&1 <<SQL
\set VERBOSITY terse
\getenv owner_password CTXFLOW_OWNER_PASSWORD
\getenv app_password CTXFLOW_APP_PASSWORD
\getenv target_db CTXFLOW_DB
-- 1. Preflight: stop before any change when the admin cannot bring a role to the wanted attributes.
-- A non-superuser (PG16+) can only change CREATEDB, REPLICATION and BYPASSRLS if it has that attribute itself, and
-- cannot touch SUPERUSER at all. These are the attributes that are not changed when they are already right.
DO \$\$
DECLARE
  adm pg_roles%ROWTYPE;
  r pg_roles%ROWTYPE;
  n text;
  want_bypass boolean;
  problems text[] := ARRAY[]::text[];
BEGIN
  SELECT * INTO adm FROM pg_roles WHERE rolname = current_user;
  FOREACH n IN ARRAY ARRAY[$ROLES] LOOP
    want_bypass := n IN ('ctxflow_key_resolver', 'ctxflow_chain_scanner');
    SELECT * INTO r FROM pg_roles WHERE rolname = n;
    IF NOT FOUND THEN
      IF NOT (adm.rolsuper OR adm.rolcreaterole) THEN
        problems := problems || format('role %s is missing and the admin has no CREATEROLE to create it', n);
      END IF;
      IF want_bypass AND NOT (adm.rolsuper OR adm.rolbypassrls) THEN
        problems := problems || format('role %s needs BYPASSRLS and the admin has no BYPASSRLS to give it', n);
      END IF;
      CONTINUE;
    END IF;
    IF r.rolsuper AND NOT adm.rolsuper THEN
      problems := problems || format('role %s is a SUPERUSER; only a superuser can change that', n);
    END IF;
    IF r.rolreplication AND NOT (adm.rolsuper OR adm.rolreplication) THEN
      problems := problems || format('role %s has REPLICATION; the admin needs REPLICATION (or superuser) to remove it', n);
    END IF;
    IF r.rolcreatedb AND NOT (adm.rolsuper OR adm.rolcreatedb) THEN
      problems := problems || format('role %s has CREATEDB; the admin needs CREATEDB (or superuser) to remove it', n);
    END IF;
    IF r.rolbypassrls <> want_bypass AND NOT (adm.rolsuper OR adm.rolbypassrls) THEN
      problems := problems || format('role %s has BYPASSRLS = %s, wanted %s; the admin needs BYPASSRLS (or superuser) to change it', n, r.rolbypassrls, want_bypass);
    END IF;
  END LOOP;
  -- Handing the database over: a non-superuser needs CREATEDB to change its owner (not needed when ctxflow owns it already).
  IF NOT (adm.rolsuper OR adm.rolcreatedb)
     AND (SELECT pg_get_userbyid(datdba) FROM pg_database WHERE datname = current_database()) <> 'ctxflow' THEN
    problems := problems || format('the database %s is not owned by ctxflow and the admin has no CREATEDB to hand it over (run ALTER DATABASE %s OWNER TO ctxflow as its owner or a superuser, or give the admin CREATEDB)', current_database(), current_database());
  END IF;
  -- A non-superuser can only revoke the grants it made itself.
  IF NOT adm.rolsuper THEN
    FOR n IN SELECT format('%s granted by %s', roleid::regrole, pg_get_userbyid(grantor)) FROM pg_auth_members
             WHERE roleid IN (SELECT oid FROM pg_roles WHERE rolname IN ('ctxflow_key_resolver', 'ctxflow_chain_scanner'))
               AND member IN (SELECT oid FROM pg_roles WHERE rolname = 'ctxflow')
               AND grantor <> adm.oid AND (admin_option OR inherit_option) LOOP
      problems := problems || format('membership ctxflow -> %s has ADMIN or INHERIT and only that grantor (or a superuser) can revoke it', n);
    END LOOP;
  END IF;
  IF cardinality(problems) > 0 THEN
    RAISE EXCEPTION E'bootstrap-roles: the admin "%" cannot apply the roles. Nothing was changed.\n  - %', current_user, array_to_string(problems, E'\n  - ');
  END IF;
END \$\$;
-- 2. Create the missing roles (plain: the attributes are set below).
SELECT format('CREATE ROLE %I', n) FROM unnest(ARRAY[$ROLES]) AS n
  WHERE NOT EXISTS (SELECT FROM pg_roles WHERE rolname = n) \gexec
-- 3. Attributes. Only what differs is altered (PG16+: even a no-op change of CREATEDB, REPLICATION or BYPASSRLS needs the
-- attribute on the admin). ctxflow and ctxflow_app: LOGIN NOBYPASSRLS; the two function owners: NOLOGIN BYPASSRLS.
-- All four: NOSUPERUSER NOCREATEDB NOCREATEROLE NOREPLICATION.
DO \$\$
DECLARE
  r pg_roles%ROWTYPE;
  want_bypass boolean;
  want_login boolean;
  clauses text;
BEGIN
  FOR r IN SELECT * FROM pg_roles WHERE rolname IN ($ROLES) ORDER BY rolname LOOP
    want_bypass := r.rolname IN ('ctxflow_key_resolver', 'ctxflow_chain_scanner');
    want_login := r.rolname IN ('ctxflow', 'ctxflow_app');
    clauses := concat_ws(' ',
      CASE WHEN r.rolsuper THEN 'NOSUPERUSER' END,
      CASE WHEN r.rolreplication THEN 'NOREPLICATION' END,
      CASE WHEN r.rolcreatedb THEN 'NOCREATEDB' END,
      CASE WHEN r.rolcreaterole THEN 'NOCREATEROLE' END,
      CASE WHEN r.rolbypassrls <> want_bypass THEN CASE WHEN want_bypass THEN 'BYPASSRLS' ELSE 'NOBYPASSRLS' END END,
      CASE WHEN r.rolcanlogin <> want_login THEN CASE WHEN want_login THEN 'LOGIN' ELSE 'NOLOGIN' END END);
    IF clauses <> '' THEN
      EXECUTE format('ALTER ROLE %I %s', r.rolname, clauses);
    END IF;
  END LOOP;
END \$\$;
ALTER ROLE ctxflow PASSWORD :'owner_password';
ALTER ROLE ctxflow_app PASSWORD :'app_password';
-- PUBLIC has TEMPORARY on every database (migration 0002 revokes it; a restored database needs it again). Before the hand-over: a non-superuser admin may only revoke while it owns the database.
SELECT format('REVOKE TEMPORARY ON DATABASE %I FROM PUBLIC', :'target_db') \gexec
-- A non-superuser admin (managed Postgres: CREATEROLE + BYPASSRLS) needs SET on the role to hand the database over,
-- and to inherit it to read the tables for pg_dump (BYPASSRLS skips policies, not table privileges).
-- (A repeated GRANT leaves the options of an existing grant as they are, so replace it.)
SELECT format('REVOKE ctxflow FROM %1\$I; GRANT ctxflow TO %1\$I WITH INHERIT TRUE, SET TRUE', current_user)
  WHERE NOT (SELECT rolsuper FROM pg_roles WHERE rolname = current_user) \gexec
-- (Skipped when ctxflow owns it already: a non-superuser needs CREATEDB to change the owner of a database.)
SELECT format('ALTER DATABASE %I OWNER TO ctxflow', :'target_db')
  WHERE (SELECT pg_get_userbyid(datdba) FROM pg_database WHERE datname = :'target_db') <> 'ctxflow' \gexec
-- 4. Memberships of the owner in the two function owners (migrations 0004 and 0010 hand the functions over): INHERIT false,
-- SET true, ADMIN false. Replace the grant, and drop an ADMIN OPTION that another grantor may have given.
DO \$\$
DECLARE
  r text;
  g record;
BEGIN
  FOREACH r IN ARRAY ARRAY['ctxflow_key_resolver', 'ctxflow_chain_scanner'] LOOP
    FOR g IN SELECT pg_get_userbyid(grantor) AS grantor FROM pg_auth_members
             WHERE roleid = r::regrole AND member = 'ctxflow'::regrole AND admin_option LOOP
      EXECUTE format('REVOKE ADMIN OPTION FOR %I FROM ctxflow GRANTED BY %I', r, g.grantor);
    END LOOP;
    EXECUTE format('REVOKE %I FROM ctxflow', r);
    EXECUTE format('GRANT %I TO ctxflow WITH ADMIN FALSE, INHERIT FALSE, SET TRUE', r);
  END LOOP;
END \$\$;
-- A non-superuser admin also needs SET on the two function owners to restore a dump (ALTER FUNCTION ... OWNER TO).
SELECT format('REVOKE %1\$I FROM %2\$I; GRANT %1\$I TO %2\$I WITH INHERIT FALSE, SET TRUE', r, current_user)
  FROM unnest(ARRAY['ctxflow_key_resolver', 'ctxflow_chain_scanner']) AS r
  WHERE NOT (SELECT rolsuper FROM pg_roles WHERE rolname = current_user) \gexec
-- 5. Verify the end state; a failure rolls everything back.
DO \$\$
DECLARE
  problems text[] := ARRAY[]::text[];
  r pg_roles%ROWTYPE;
  want_bypass boolean;
  want_login boolean;
  m text;
BEGIN
  FOR r IN SELECT * FROM pg_roles WHERE rolname IN ($ROLES) LOOP
    want_bypass := r.rolname IN ('ctxflow_key_resolver', 'ctxflow_chain_scanner');
    want_login := r.rolname IN ('ctxflow', 'ctxflow_app');
    IF r.rolsuper OR r.rolcreatedb OR r.rolcreaterole OR r.rolreplication
       OR r.rolbypassrls <> want_bypass OR r.rolcanlogin <> want_login THEN
      problems := problems || format('role %s has the wrong attributes', r.rolname);
    END IF;
  END LOOP;
  FOREACH m IN ARRAY ARRAY['ctxflow_key_resolver', 'ctxflow_chain_scanner'] LOOP
    IF NOT EXISTS (SELECT FROM pg_auth_members WHERE roleid = m::regrole AND member = 'ctxflow'::regrole)
       OR NOT EXISTS (SELECT FROM pg_auth_members WHERE roleid = m::regrole AND member = 'ctxflow'::regrole AND set_option)
       OR EXISTS (SELECT FROM pg_auth_members WHERE roleid = m::regrole AND member = 'ctxflow'::regrole
                  AND (admin_option OR inherit_option)) THEN
      problems := problems || format('membership ctxflow -> %s is not INHERIT false, SET true, ADMIN false', m);
    END IF;
  END LOOP;
  IF cardinality(problems) > 0 THEN
    RAISE EXCEPTION E'bootstrap-roles: end state check failed. Nothing was changed.\n  - %', array_to_string(problems, E'\n  - ');
  END IF;
END \$\$;
SQL
); then
  echo "$out" >&2
  # Our own messages (prefix "bootstrap-roles:") already say what is wrong; add the general rule for anything else.
  if ! echo "$out" | grep -q 'bootstrap-roles:' && echo "$out" | grep -qi 'bypassrls\|permission denied\|must be superuser\|must have'; then
    echo "bootstrap-roles: the admin user cannot create or alter the roles." >&2
    echo "  The admin must be a superuser, or (PostgreSQL 16+) have CREATEROLE and BYPASSRLS (the roles ctxflow_key_resolver and ctxflow_chain_scanner are BYPASSRLS), plus CREATEDB or REPLICATION when an existing ctxflow role has that attribute and it has to be removed. Neon's neondb_owner has CREATEROLE, CREATEDB and BYPASSRLS. Otherwise create the roles by hand (see the README, Database roles)." >&2
  fi
  exit 1
fi
echo "$out"
echo "bootstrap-roles: roles ready (ctxflow, ctxflow_app, ctxflow_key_resolver, ctxflow_chain_scanner), database '$CTXFLOW_DB' owned by ctxflow."
