# ctxflow core in Go

The ctxflow core in Go. Structure, layers, libraries and gates: [ARCHITECTURE.md](ARCHITECTURE.md).

## Build and run

```sh
# from the repository root: build the web app, then copy it into the binary
pnpm exec vite build
make -C go spa
cd go
go build -o ctxflow ./cmd/ctxflow
CTXFLOW_DATABASE_URL=postgres://user:pass@localhost:5432/ctxflow ./ctxflow serve
curl localhost:3000/api/v1/health
curl localhost:3000/api/v1/openapi.json   # the public OpenAPI 3.1 document
```

`SIGINT` or `SIGTERM` stops the server: it stops accepting connections, lets in-flight requests finish (up to 25 s) and exits 0. The grace is 25 s, so the container stop grace must be longer; a second signal kills the process at once.

Without the two web-app steps the binary still builds and serves the API, but every page answers 404 and `serve` logs a warning at start. `CTXFLOW_SPA_DIR` serves the app from a directory instead. A port already in use stops `serve` at start with exit code 1, before any background job runs.

Health answers 503 when the database ping does not finish in 5 s.

## Environment

| Variable                                                                       | Default                                               | Meaning                                                                                                                                                                                  |
| ------------------------------------------------------------------------------ | ----------------------------------------------------- | ---------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `CTXFLOW_DATABASE_URL`                                                         | none                                                  | Postgres URL of the application role. Required                                                                                                                                           |
| `PORT` / `NITRO_PORT`                                                          | `3000`                                                | Listen port (`NITRO_PORT` wins)                                                                                                                                                          |
| `HOST` / `NITRO_HOST`                                                          | all                                                   | Listen interface (`NITRO_HOST` wins)                                                                                                                                                     |
| `BETTER_AUTH_SECRET`                                                           | none                                                  | Signs the session cookie, 32+ characters. Required                                                                                                                                       |
| `BETTER_AUTH_URL`                                                              | none                                                  | Public URL of the app: https, or http for localhost. Picks the cookie names and is the origin a mutating request must come from. Required                                                |
| `CTXFLOW_SPA_DIR`                                                              | embedded                                              | Directory with the built web app (`dist/app` plus the files of `public/`); empty serves the copy embedded in the binary (see ARCHITECTURE.md)                                            |
| `CTXFLOW_JOBS`                                                                 | `on`                                                  | `off` stops this process from running the background jobs (the purge sweep); run `ctxflow sweep` from an external scheduler instead. See ARCHITECTURE.md                                 |
| `CTXFLOW_INSTANCE_ADMINS`                                                      | empty                                                 | Emails of the instance administrators, separated by commas (a verified email only)                                                                                                       |
| `CTXFLOW_AUTH_METHODS`                                                         | `password`, plus `magic-link` when mail is configured | Sign-in methods: `password`, `magic-link`, comma-separated                                                                                                                               |
| `CTXFLOW_SIGNUP`                                                               | `closed`                                              | `open`, or `closed` (new accounts only for an invited email or an instance admin)                                                                                                        |
| `CTXFLOW_MAIL_TRANSPORT`                                                       | none                                                  | `log` writes the emails to the server log (local trial)                                                                                                                                  |
| `CTXFLOW_SMTP_URL`, `CTXFLOW_MAIL_FROM`                                        | none                                                  | SMTP transport (`smtps://` or `smtp://` with STARTTLS) and its sender; `CTXFLOW_SMTP_ALLOW_PLAINTEXT=1` allows no TLS                                                                    |
| `CTXFLOW_TRUSTED_IP_HEADER`                                                    | none                                                  | Header with the client address, set by your reverse proxy; else the socket address. The rate limit of `/api/auth/*` is in memory and per process: with several replicas it is multiplied |
| `CTXFLOW_GOOGLE_CLIENT_ID` / `_SECRET`, `CTXFLOW_GITHUB_CLIENT_ID` / `_SECRET` | none                                                  | Enable a social sign-in provider, each with both values                                                                                                                                  |

Every configuration problem is reported at once, and the process exits with a non-zero status.

## Checks

`make check` runs build, vet, lint, formatting, govulncheck, the quality ratchet and the tests.

## Migrations

The schema is managed with [goose](https://github.com/pressly/goose), embedded in the binary (`migrations/`). The first file, `00001_baseline.sql`, is the whole schema as the first 102 drizzle migrations of `server/db/migrations` leave it, the 0.6.0 state (tables, RLS policies, grants, SECURITY DEFINER functions with their owners, triggers, views, indexes).
**Go owns the schema.** `go/migrations` is the source of truth. Every schema change is a new goose file after the baseline (`00002_name.sql`, with `-- +goose NO TRANSACTION` for `CREATE INDEX CONCURRENTLY`). Do not add drizzle migrations: `server/db/migrations` is frozen and is removed with the TypeScript server. The integration and e2e suites build the database from empty with `ctxflow migrate`, so a goose file is exercised by every run.

| Command                  | Does                                                                                                                                                        |
| ------------------------ | ----------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `ctxflow migrate`        | Applies the pending migrations (`up`). Refuses a drizzle-migrated database that is not adopted.                                                             |
| `ctxflow migrate status` | Lists the migrations and whether they are applied. Changes nothing.                                                                                         |
| `ctxflow migrate adopt`  | Converts a database that drizzle migrated, without touching its data: checks `drizzle.__drizzle_migrations`, then records the goose versions that match it. |

All commands read `CTXFLOW_DATABASE_MIGRATION_URL`, the URL of the owner role `ctxflow`.

- **New database.** Create the roles first (`docker/initdb/01-roles.sh`, or `bootstrap-roles` in the image), then `ctxflow migrate`. The baseline stops with a clear message when it does not run as `ctxflow` or a role is missing.
- **Adopt a drizzle database.** `ctxflow migrate adopt` maps the database to the goose version that matches its last applied drizzle migration (`migrations/drizzle_manifest.json`: tag, `created_at`, the sha256 of the source file and of the file as the release image applied it without its comment lines, and the goose version that contains it). A 0.6.0 database (102 migrations) is adopted at `00001`, and `migrate` then applies `00002_project_kind.sql`; a database with all 104 is adopted at `00002`. It needs exactly the migrations of that version. It refuses and lists what is missing (the database is behind), changed (same `created_at`, other hash) or unknown (the database is ahead). It leaves the drizzle bookkeeping in place, so the TypeScript server still runs against the database. Run it once; a second run does nothing.
- **Direct connection.** Use a direct Postgres connection, not a transaction-mode pooler (pgbouncer, Neon pooled URL): the advisory lock that serializes migrators is a session lock and has to live for the whole run. It uses the key of `scripts/db-migrate.ts`, so the two migrators wait for each other. A second `ctxflow migrate up` waits (up to 5 minutes) and then finds nothing to do.
- **Timeouts.** Every migration connection has `lock_timeout = 10s`, like the drizzle migrator. A `NO TRANSACTION` file that has to wait longer starts with `SET lock_timeout = 0;`.
- **Version table.** `goose_db_version` is readable by `ctxflow_app` and nothing else (`migrate` and `adopt` revoke the default privileges of the owner on it).
- **Owner role.** `migrate` and `adopt` refuse to run as a superuser or any role but `ctxflow`: the version table would belong to someone else.
- **Boot guard.** `ctxflow serve` calls `migrate.Verify` at start. It refuses to start when the schema is behind the embedded migrations, or when the database is drizzle-only and not adopted. It only warns when the database is ahead (a newer build, or the TypeScript server applied a newer drizzle migration after the adoption). A database that cannot be reached does not stop the start. It reads as the app role.

### Baseline tool (frozen)

`cmd/baseline` produced `00001_baseline.sql` from the first 102 drizzle migrations, and the manifest from all 104. `00002_project_kind.sql` is the SQL of the last two, written by hand. The tool proves that a database that goose creates, one adopted at 102 and then migrated, and one adopted at 104 have the same schema as the drizzle migrator gives. It is not part of CI. A goose file after `00002` makes `check` report a difference by design. Do not regenerate the baseline.

```sh
cd go
go run ./cmd/baseline check      # writes nothing; exit 1 on any difference
```

`check` needs a Postgres superuser (`CTXFLOW_BASELINE_ADMIN_URL`, default `postgres://postgres@localhost:5432/postgres`; the password comes from the URL or `PGPASSWORD`), `psql`, `pg_dump` (same major version as the server or newer), `node` with the repository dependencies installed, and `diff`. It creates and drops its own scratch databases and checks that:

1. the committed baseline (the first 102 drizzle migrations) and manifest (all 104) are what the drizzle migrations produce;
2. a database migrated by `ctxflow migrate` has the same normalized `pg_dump --schema-only` and `--data-only`, and the same owners, ACLs, RLS flags and default privileges read from the catalog, as one migrated by the drizzle migrator;
3. `adopt` on the drizzle database at 102 and at 104 succeeds (at `00001` and at `00002`), `migrate` then applies `00002` or does nothing, the databases still match, and `ctxflow_app` holds only `SELECT` on the version table.

Dump normalization (in `cmd/baseline`): no `pg_dump` version lines, no `OWNER TO ctxflow` (the migrating role owns what it creates; the function owners are other roles and stay), and the ACL statements of objects that another role owns (the SECURITY DEFINER functions) run under `SET LOCAL ROLE <owner>`. Without that, a non-superuser migrator would only get "no privileges could be revoked" and the grants would be lost silently.

## Integration and e2e tests

The test suites (`tests/integration`, `tests/e2e`, written in TypeScript) run black-box over HTTP against the Go binary.

```sh
pnpm test:integration                                    # every integration file
pnpm test:integration tests/integration/instance.test.ts # one file
pnpm test:e2e                                            # the browser specs
```

The global setup starts a Postgres stack (or uses `CTXFLOW_<IT|E2E>_{ADMIN,OWNER,APP}_URL` in CI), builds the binary once, and migrates the empty database with `ctxflow migrate` as the owner role. The build is: `vite build`, `make -C go spa` (the web app goes into the binary) and `go build -tags testbuild -o go/bin/ctxflow ./cmd/ctxflow` (`GOTMPDIR` and `GOCACHE` default to `~/.cache/go-tmp` and `~/.cache/go-build` when unset, because `/tmp` may be a small tmpfs). Set `CTXFLOW_IT_GO_BIN` to a prebuilt binary (it needs the `testbuild` tag and the embedded web app) and the setup skips the build.

Every test that starts a server runs `ctxflow serve` with the environment of `tests/support/server.ts`: `CTXFLOW_DATABASE_URL`, `BETTER_AUTH_SECRET`, `BETTER_AUTH_URL`, `HOST`, `PORT`, `CTXFLOW_MAIL_TRANSPORT`, `CTXFLOW_AUTH_METHODS` and every other `CTXFLOW_*` variable the test sets.

### Test build

`-tags testbuild` compiles in the test-only routes (`/api/_test/*`), mounted by `internal/testbuild`. A default build has none of them.
