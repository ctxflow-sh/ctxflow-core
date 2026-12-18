# ctxflow core (Go)

## Migrations

The schema is managed with [goose](https://github.com/pressly/goose), embedded in the binary (`migrations/`). The first file, `00001_baseline.sql`, is the whole schema as the 104 drizzle migrations of `server/db/migrations` leave it (tables, RLS policies, grants, SECURITY DEFINER functions with their owners, triggers, views, indexes). New migrations are goose files after it (`00002_name.sql`, with `-- +goose NO TRANSACTION` for `CREATE INDEX CONCURRENTLY`).

| Command                  | Does                                                                                                                                   |
| ------------------------ | -------------------------------------------------------------------------------------------------------------------------------------- |
| `ctxflow migrate`        | Applies the pending migrations (`up`). Refuses a drizzle-migrated database that is not adopted.                                         |
| `ctxflow migrate status` | Lists the migrations and whether they are applied. Changes nothing.                                                                     |
| `ctxflow migrate adopt`  | Converts a database that drizzle migrated, without touching its data: checks `drizzle.__drizzle_migrations`, then records the baseline. |

All commands read `CTXFLOW_DATABASE_MIGRATION_URL`, the URL of the owner role `ctxflow`.

- **New database.** Create the roles first (`docker/initdb/01-roles.sh`, or `bootstrap-roles` in the image), then `ctxflow migrate`. The baseline stops with a clear message when it does not run as `ctxflow` or a role is missing.
- **Adopt a drizzle database.** `ctxflow migrate adopt` needs the database to hold exactly the 104 drizzle migrations of the baseline (`migrations/drizzle_manifest.json`: tag, `created_at`, sha256). It refuses and lists what is missing (the database is behind), changed (same `created_at`, other hash) or unknown (the database is ahead). It leaves the drizzle bookkeeping in place, so the TypeScript server still runs against the database. Run it once; a second run does nothing.
- **Direct connection.** Use a direct Postgres connection, not a transaction-mode pooler (pgbouncer, Neon pooled URL): the advisory lock that serializes migrators is a session lock and has to live for the whole run. It uses the key of `scripts/db-migrate.ts`, so the two migrators wait for each other. A second `ctxflow migrate up` waits (up to 5 minutes) and then finds nothing to do.
- **Timeouts.** Every migration connection has `lock_timeout = 10s`, like the TypeScript migrator. A `NO TRANSACTION` file that has to wait longer starts with `SET lock_timeout = 0;`.
- **Version table.** `goose_db_version` is readable by `ctxflow_app` and nothing else (`migrate` and `adopt` revoke the default privileges of the owner on it).
- **Boot guard.** `migrate.Verify` (`internal/platform/migrate`) is for the serve path: it fails when the schema is behind the embedded migrations, or when the database is drizzle-only and not adopted. It reports `ahead` when the database has newer migrations than the build (log a warning and go on). It reads as the app role.

### Regenerate the baseline

While `server/db/migrations` is the source of truth (until the TypeScript core is gone), regenerate the baseline and the manifest after a new drizzle migration:

```sh
cd go
go run ./cmd/baseline generate   # migrates a scratch database with scripts/db-migrate.ts, dumps it, writes migrations/
go run ./cmd/baseline check      # writes nothing; exit 1 on any difference
```

`check` needs a Postgres superuser (`CTXFLOW_BASELINE_ADMIN_URL`, default `postgres://postgres:postgres@localhost:5432/postgres`), `psql`, `pg_dump` (same major version as the server or newer; `PSQL` and `PG_DUMP` override), `node` with the repository dependencies installed, and `diff`. It creates and drops its own scratch databases and checks that:

1. the committed baseline and manifest are what the current drizzle migrations produce;
2. a database migrated by `ctxflow migrate` has the same normalized `pg_dump --schema-only` and `--data-only`, and the same owners, ACLs, RLS flags and default privileges read from the catalog, as one migrated by the TypeScript migrator;
3. `adopt` on the TypeScript database succeeds, `migrate` then does nothing, the two databases still match, and `ctxflow_app` holds only `SELECT` on the version table.

Dump normalization (in `cmd/baseline`): no `pg_dump` version lines, no `OWNER TO ctxflow` (the migrating role owns what it creates; the function owners are other roles and stay), and the ACL statements of objects that another role owns (the SECURITY DEFINER functions) run under `SET LOCAL ROLE <owner>`. Without that, a non-superuser migrator would only get "no privileges could be revoked" and the grants would be lost silently.
