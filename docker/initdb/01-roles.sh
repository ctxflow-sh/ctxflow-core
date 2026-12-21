#!/bin/sh
# Creates the five roles (the owner of the database among them). Idempotent: roles that exist are kept, then their
# attributes, passwords and grants are set again to the exact values below.
# Used by the compose initdb (first start of an empty volume, as the compose superuser) and by the
# image command `bootstrap-roles` (with CTXFLOW_ADMIN_URL).
# The SQL is the same as `ctxflow bootstrap-roles` runs (go/internal/platform/migrate/roles.sql; a Go test keeps the two equal).
# Everything runs in one transaction (psql --single-transaction): a failure leaves nothing half-applied.
# Admin: a superuser, or (PostgreSQL 16+) a role with CREATEROLE and BYPASSRLS, plus CREATEDB when a ctxflow role
# has CREATEDB and REPLICATION when one has REPLICATION (a non-superuser may only change attributes it has itself).
# CREATEDB is also needed to hand the database over to ctxflow (ALTER DATABASE OWNER), unless ctxflow owns it already.
# Final state, checked at the end: no ctxflow role is SUPERUSER, CREATEDB, CREATEROLE or REPLICATION; the memberships
# ctxflow -> ctxflow_key_resolver / ctxflow_chain_scanner / ctxflow_purger are INHERIT false, SET true, ADMIN false.
# ctxflow: owner of the database and its tables, runs migrations; NOSUPERUSER NOBYPASSRLS.
# ctxflow_app: used by the app; owns nothing; its grants come from the migrations.
# ctxflow_key_resolver: NOLOGIN BYPASSRLS, owns the API key lookup function only.
# ctxflow_chain_scanner: NOLOGIN BYPASSRLS, owns the chain-scan function of the span rebuild only.
# ctxflow_purger: NOLOGIN BYPASSRLS, owns the functions that delete evidence: the purge of deleted environments, projects and organizations and the ledger retention trim.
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
  ctxflow | ctxflow_app | ctxflow_key_resolver | ctxflow_chain_scanner | ctxflow_purger)
    fail "the admin user must not be '$admin': use a different role (a superuser, or CREATEROLE + BYPASSRLS)." ;;
esac

if ! out=$(run_psql -v ON_ERROR_STOP=1 --single-transaction 2>&1 <<'SQL'
\getenv owner_password CTXFLOW_OWNER_PASSWORD
\getenv app_password CTXFLOW_APP_PASSWORD
\getenv target_db CTXFLOW_DB
SELECT set_config('ctxflow.owner_password', :'owner_password', true) AS _owner,
       set_config('ctxflow.app_password', :'app_password', true) AS _app,
       set_config('ctxflow.target_db', :'target_db', true) AS _db \gset
-- The rest is go/internal/platform/migrate/roles.sql, word for word (the command `ctxflow bootstrap-roles` runs it).
-- Creates the five roles of ctxflow and hands the database to the owner. One transaction, idempotent. Single source of the
-- SQL: `ctxflow bootstrap-roles` runs this file; docker/initdb/01-roles.sh carries the same text after a psql prelude
-- (a test keeps them equal). Plain SQL, no psql meta-commands. Inputs, set as transaction-local settings by the caller
-- before this file runs: ctxflow.owner_password, ctxflow.app_password, ctxflow.target_db.
SELECT set_config('ctxflow.roles', '{ctxflow,ctxflow_app,ctxflow_key_resolver,ctxflow_chain_scanner,ctxflow_purger}', true),
       set_config('ctxflow.fn_owners', '{ctxflow_key_resolver,ctxflow_chain_scanner,ctxflow_purger}', true);
-- 1. Preflight: stop before any change when the admin cannot bring a role to the wanted attributes.
-- A non-superuser (PG16+) can only change CREATEDB, REPLICATION and BYPASSRLS if it has that attribute itself, cannot
-- touch SUPERUSER at all, and can only alter a role it has ADMIN OPTION on (the creator has it).
DO $$
DECLARE
  adm pg_roles%ROWTYPE;
  r pg_roles%ROWTYPE;
  n text;
  want_bypass boolean;
  problems text[] := ARRAY[]::text[];
BEGIN
  SELECT * INTO adm FROM pg_roles WHERE rolname = current_user;
  FOREACH n IN ARRAY current_setting('ctxflow.roles')::text[] LOOP
    want_bypass := n = ANY (current_setting('ctxflow.fn_owners')::text[]);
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
    IF NOT adm.rolsuper AND NOT pg_has_role(current_user, n, 'MEMBER WITH ADMIN OPTION') THEN
      problems := problems || format('the admin has no ADMIN OPTION on role %s (only its creator has it; as a superuser: GRANT %s TO %I WITH ADMIN OPTION)', n, n, current_user);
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
  -- A non-superuser can only revoke the grants it made itself (a superuser revokes any, naming the grantor).
  IF NOT adm.rolsuper THEN
    FOR n IN SELECT format('%s granted by %s', roleid::regrole, pg_get_userbyid(grantor)) FROM pg_auth_members
             WHERE roleid = ANY (SELECT oid FROM pg_roles WHERE rolname = ANY (current_setting('ctxflow.fn_owners')::text[]))
               AND member IN (SELECT oid FROM pg_roles WHERE rolname = 'ctxflow')
               AND grantor <> adm.oid AND (admin_option OR inherit_option) LOOP
      problems := problems || format('membership ctxflow -> %s has ADMIN or INHERIT and only that grantor (or a superuser) can revoke it', n);
    END LOOP;
  END IF;
  IF cardinality(problems) > 0 THEN
    RAISE EXCEPTION E'bootstrap-roles: the admin "%" cannot apply the roles. Nothing was changed.\n  - %', current_user, array_to_string(problems, E'\n  - ');
  END IF;
END $$;
-- 2. Create the missing roles (plain: the attributes are set below).
DO $$
DECLARE
  n text;
BEGIN
  FOREACH n IN ARRAY current_setting('ctxflow.roles')::text[] LOOP
    IF NOT EXISTS (SELECT FROM pg_roles WHERE rolname = n) THEN
      EXECUTE format('CREATE ROLE %I', n);
    END IF;
  END LOOP;
END $$;
-- 3. Attributes. Only what differs is altered (PG16+: even a no-op change of CREATEDB, REPLICATION or BYPASSRLS needs the
-- attribute on the admin). ctxflow and ctxflow_app: LOGIN NOBYPASSRLS; the three function owners: NOLOGIN BYPASSRLS.
-- All five: NOSUPERUSER NOCREATEDB NOCREATEROLE NOREPLICATION.
DO $$
DECLARE
  r pg_roles%ROWTYPE;
  want_bypass boolean;
  want_login boolean;
  clauses text;
BEGIN
  FOR r IN SELECT * FROM pg_roles WHERE rolname = ANY (current_setting('ctxflow.roles')::text[]) ORDER BY rolname LOOP
    want_bypass := r.rolname = ANY (current_setting('ctxflow.fn_owners')::text[]);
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
END $$;
DO $$
BEGIN
  EXECUTE format('ALTER ROLE ctxflow PASSWORD %L', current_setting('ctxflow.owner_password'));
  EXECUTE format('ALTER ROLE ctxflow_app PASSWORD %L', current_setting('ctxflow.app_password'));
END $$;
-- A non-superuser admin (managed Postgres: CREATEROLE + BYPASSRLS) needs SET on the role to hand the database over,
-- and to inherit it to read the tables for pg_dump (BYPASSRLS skips policies, not table privileges), and SET on the function
-- owners to restore a dump (ALTER FUNCTION ... OWNER TO). A repeated GRANT keeps the options of an existing
-- grant, so its own grant is replaced (revoked only when it exists: no warning on a fresh start).
DO $$
DECLARE
  r text;
  adm oid := (SELECT oid FROM pg_roles WHERE rolname = current_user);
BEGIN
  IF (SELECT rolsuper FROM pg_roles WHERE oid = adm) THEN
    RETURN;
  END IF;
  FOREACH r IN ARRAY ARRAY['ctxflow'] || current_setting('ctxflow.fn_owners')::text[] LOOP
    IF EXISTS (SELECT FROM pg_auth_members WHERE roleid = r::regrole AND member = adm AND grantor = adm) THEN
      EXECUTE format('REVOKE %I FROM %I', r, current_user);
    END IF;
    IF r = 'ctxflow' THEN
      EXECUTE format('GRANT %I TO %I WITH INHERIT TRUE, SET TRUE', r, current_user);
    ELSE
      EXECUTE format('GRANT %I TO %I WITH INHERIT FALSE, SET TRUE', r, current_user);
    END IF;
  END LOOP;
END $$;
-- (Skipped when ctxflow owns it already: a non-superuser needs CREATEDB to change the owner of a database.)
DO $$
BEGIN
  IF (SELECT pg_get_userbyid(datdba) FROM pg_database WHERE datname = current_setting('ctxflow.target_db')) <> 'ctxflow' THEN
    EXECUTE format('ALTER DATABASE %I OWNER TO ctxflow', current_setting('ctxflow.target_db'));
  END IF;
END $$;
-- PUBLIC has TEMPORARY on every database (migration 0002 revokes it; a restored database needs it again). After the hand-over: a non-superuser admin revokes as a member of the owner (INHERIT, granted above).
DO $$
BEGIN
  EXECUTE format('REVOKE TEMPORARY ON DATABASE %I FROM PUBLIC', current_setting('ctxflow.target_db'));
END $$;
-- 4. Memberships of the owner in the three function owners (migrations 0004, 0010 and 0074 hand the functions over): INHERIT false,
-- SET true, ADMIN false. Every existing grant is replaced; a superuser revokes grants of any grantor (GRANTED BY names it),
-- a non-superuser only its own (the preflight refused the others when they carry ADMIN or INHERIT).
DO $$
DECLARE
  r text;
  g record;
  is_super boolean := (SELECT rolsuper FROM pg_roles WHERE rolname = current_user);
BEGIN
  FOREACH r IN ARRAY current_setting('ctxflow.fn_owners')::text[] LOOP
    FOR g IN SELECT pg_get_userbyid(grantor) AS grantor FROM pg_auth_members
             WHERE roleid = r::regrole AND member = 'ctxflow'::regrole
               AND (is_super OR grantor = (SELECT oid FROM pg_roles WHERE rolname = current_user)) LOOP
      EXECUTE format('REVOKE %I FROM ctxflow GRANTED BY %I', r, g.grantor);
    END LOOP;
    EXECUTE format('GRANT %I TO ctxflow WITH ADMIN FALSE, INHERIT FALSE, SET TRUE', r);
  END LOOP;
END $$;
-- 5. Verify the end state; a failure rolls everything back.
DO $$
DECLARE
  problems text[] := ARRAY[]::text[];
  r pg_roles%ROWTYPE;
  want_bypass boolean;
  want_login boolean;
  m text;
  adm pg_roles%ROWTYPE;
BEGIN
  SELECT * INTO adm FROM pg_roles WHERE rolname = current_user;
  FOR r IN SELECT * FROM pg_roles WHERE rolname = ANY (current_setting('ctxflow.roles')::text[]) LOOP
    want_bypass := r.rolname = ANY (current_setting('ctxflow.fn_owners')::text[]);
    want_login := r.rolname IN ('ctxflow', 'ctxflow_app');
    IF r.rolsuper OR r.rolcreatedb OR r.rolcreaterole OR r.rolreplication
       OR r.rolbypassrls <> want_bypass OR r.rolcanlogin <> want_login THEN
      problems := problems || format('role %s has the wrong attributes', r.rolname);
    END IF;
  END LOOP;
  FOREACH m IN ARRAY current_setting('ctxflow.fn_owners')::text[] LOOP
    IF NOT EXISTS (SELECT FROM pg_auth_members WHERE roleid = m::regrole AND member = 'ctxflow'::regrole AND set_option)
       OR EXISTS (SELECT FROM pg_auth_members WHERE roleid = m::regrole AND member = 'ctxflow'::regrole
                  AND (admin_option OR inherit_option)) THEN
      problems := problems || format('membership ctxflow -> %s is not INHERIT false, SET true, ADMIN false', m);
    END IF;
    IF NOT adm.rolsuper AND NOT EXISTS (SELECT FROM pg_auth_members WHERE roleid = m::regrole AND member = adm.oid AND set_option) THEN
      problems := problems || format('the admin has no SET on %s (needed to restore a dump)', m);
    END IF;
  END LOOP;
  IF NOT adm.rolsuper AND NOT EXISTS (SELECT FROM pg_auth_members WHERE roleid = 'ctxflow'::regrole AND member = adm.oid AND inherit_option AND set_option) THEN
    problems := array_append(problems, 'the admin has no INHERIT and SET on ctxflow (needed to back up and restore)');
  END IF;
  IF (SELECT pg_get_userbyid(datdba) FROM pg_database WHERE datname = current_database()) <> 'ctxflow' THEN
    problems := problems || format('the database %s is not owned by ctxflow', current_database());
  END IF;
  IF EXISTS (SELECT FROM pg_database d, aclexplode(coalesce(d.datacl, acldefault('d', d.datdba))) a
             WHERE d.datname = current_database() AND a.grantee = 0 AND a.privilege_type = 'TEMPORARY') THEN
    problems := array_append(problems, 'PUBLIC still has TEMPORARY on the database');
  END IF;
  IF cardinality(problems) > 0 THEN
    RAISE EXCEPTION E'bootstrap-roles: end state check failed. Nothing was changed.\n  - %', array_to_string(problems, E'\n  - ');
  END IF;
END $$;
SQL
); then
  echo "$out" >&2
  # Our own messages (prefix "bootstrap-roles:") already say what is wrong; add the general rule for anything else.
  if ! echo "$out" | grep -q 'bootstrap-roles:' && echo "$out" | grep -qi 'bypassrls\|permission denied\|must be superuser\|must have'; then
    echo "bootstrap-roles: the admin user cannot create or alter the roles." >&2
    echo "  The admin must be a superuser, or (PostgreSQL 16+) have CREATEROLE and BYPASSRLS (the roles ctxflow_key_resolver, ctxflow_chain_scanner and ctxflow_purger are BYPASSRLS) and the ADMIN OPTION on the existing ctxflow roles (the creator has it), plus CREATEDB to hand the database over, and CREATEDB or REPLICATION when an existing ctxflow role has that attribute and it has to be removed. A managed Postgres owner role often has CREATEROLE, CREATEDB and BYPASSRLS. Otherwise create the roles by hand (see the README, Database roles)." >&2
  fi
  exit 1
fi
echo "$out"
echo "bootstrap-roles: roles ready (ctxflow, ctxflow_app, ctxflow_key_resolver, ctxflow_chain_scanner, ctxflow_purger), database '$CTXFLOW_DB' owned by ctxflow."
