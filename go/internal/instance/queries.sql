-- name: Ping :one
-- Proves that the database answers.
SELECT 1;

-- name: IngestAgeSeconds :one
-- Age in seconds of the newest ledger event of the whole deployment (ctxflow_last_ingest), by the database clock;
-- -1 when there is none. One primary-key lookup.
SELECT coalesce(extract(epoch FROM (now() - ctxflow_last_ingest()))::float8, -1)::float8 AS age;

-- name: NoUsersYet :one
-- True on a fresh instance: no user exists.
SELECT NOT EXISTS (SELECT 1 FROM "user") AS none;

-- name: CountPendingRebuildChains :one
-- Chains whose projection tag is not the code's, up to a limit: one call to the function, no per-chain work.
SELECT count(*)::int AS n FROM ctxflow_span_rebuild_chains(@tag::text, false, NULL, NULL, @max_rows::int);

-- name: CurrentRole :one
-- The database role of the connection and whether it skips row-level security.
SELECT r.rolname::text AS name, coalesce(r.rolsuper, false)::bool AS superuser, coalesce(r.rolbypassrls, false)::bool AS bypass_rls
FROM pg_catalog.pg_roles r
WHERE r.rolname = current_user;
