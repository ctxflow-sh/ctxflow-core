# ctxflow core in Go

A rewrite of the core in Go. Structure, layers, libraries and gates: [ARCHITECTURE.md](ARCHITECTURE.md).

## Build and run

```sh
# from the repository root: build the web app, then copy it into the binary
node scripts/client-contract.ts && pnpm exec vite build
make -C go spa
cd go
go build -o ctxflow ./cmd/ctxflow
CTXFLOW_DATABASE_URL=postgres://user:pass@localhost:5432/ctxflow ./ctxflow serve
curl localhost:3000/api/v1/health
curl localhost:3000/api/v1/openapi.json   # the public OpenAPI 3.1 document
```

`SIGINT` or `SIGTERM` stops the server: it stops accepting connections, lets in-flight requests finish (up to 25 s) and exits 0. The grace is 25 s, so the container stop grace must be longer; a second signal kills the process at once.

Without the two web-app steps the binary still builds and serves the API, but every page answers 404 and `serve` logs a warning at start. `CTXFLOW_SPA_DIR` serves the app from a directory instead. A port already in use stops `serve` at start with exit code 1, before any background job runs.

Health answers 503 when the database ping does not finish in 5 s (the Node server waits without limit).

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

The schema is managed with [goose](https://github.com/pressly/goose), embedded in the binary (`migrations/`). The first file, `00001_baseline.sql`, is the whole schema as the 104 drizzle migrations of `server/db/migrations` leave it (tables, RLS policies, grants, SECURITY DEFINER functions with their owners, triggers, views, indexes). New migrations are goose files after it (`00002_name.sql`, with `-- +goose NO TRANSACTION` for `CREATE INDEX CONCURRENTLY`).

| Command                  | Does                                                                                                                                    |
| ------------------------ | --------------------------------------------------------------------------------------------------------------------------------------- |
| `ctxflow migrate`        | Applies the pending migrations (`up`). Refuses a drizzle-migrated database that is not adopted.                                         |
| `ctxflow migrate status` | Lists the migrations and whether they are applied. Changes nothing.                                                                     |
| `ctxflow migrate adopt`  | Converts a database that drizzle migrated, without touching its data: checks `drizzle.__drizzle_migrations`, then records the baseline. |

All commands read `CTXFLOW_DATABASE_MIGRATION_URL`, the URL of the owner role `ctxflow`.

- **New database.** Create the roles first (`docker/initdb/01-roles.sh`, or `bootstrap-roles` in the image), then `ctxflow migrate`. The baseline stops with a clear message when it does not run as `ctxflow` or a role is missing.
- **Adopt a drizzle database.** `ctxflow migrate adopt` needs the database to hold exactly the 104 drizzle migrations of the baseline (`migrations/drizzle_manifest.json`: tag, `created_at`, sha256). It refuses and lists what is missing (the database is behind), changed (same `created_at`, other hash) or unknown (the database is ahead). It leaves the drizzle bookkeeping in place, so the TypeScript server still runs against the database. Run it once; a second run does nothing.
- **Direct connection.** Use a direct Postgres connection, not a transaction-mode pooler (pgbouncer, Neon pooled URL): the advisory lock that serializes migrators is a session lock and has to live for the whole run. It uses the key of `scripts/db-migrate.ts`, so the two migrators wait for each other. A second `ctxflow migrate up` waits (up to 5 minutes) and then finds nothing to do.
- **Timeouts.** Every migration connection has `lock_timeout = 10s`, like the TypeScript migrator. A `NO TRANSACTION` file that has to wait longer starts with `SET lock_timeout = 0;`.
- **Version table.** `goose_db_version` is readable by `ctxflow_app` and nothing else (`migrate` and `adopt` revoke the default privileges of the owner on it).
- **Owner role.** `migrate` and `adopt` refuse to run as a superuser or any role but `ctxflow`: the version table would belong to someone else.
- **Boot guard.** `ctxflow serve` calls `migrate.Verify` at start. It refuses to start when the schema is behind the embedded migrations, or when the database is drizzle-only and not adopted. It only warns when the database is ahead (a newer build, or the TypeScript server applied a newer drizzle migration after the adoption). A database that cannot be reached does not stop the start. It reads as the app role.

### Regenerate the baseline

While `server/db/migrations` is the source of truth (until the TypeScript core is gone), regenerate the baseline and the manifest after a new drizzle migration:

```sh
cd go
go run ./cmd/baseline generate   # migrates a scratch database with scripts/db-migrate.ts, dumps it, writes migrations/
go run ./cmd/baseline check      # writes nothing; exit 1 on any difference
```

`check` needs a Postgres superuser (`CTXFLOW_BASELINE_ADMIN_URL`, default `postgres://postgres@localhost:5432/postgres`; the password comes from the URL or `PGPASSWORD`), `psql`, `pg_dump` (same major version as the server or newer), `node` with the repository dependencies installed, and `diff`. It creates and drops its own scratch databases and checks that:

1. the committed baseline and manifest are what the current drizzle migrations produce;
2. a database migrated by `ctxflow migrate` has the same normalized `pg_dump --schema-only` and `--data-only`, and the same owners, ACLs, RLS flags and default privileges read from the catalog, as one migrated by the TypeScript migrator;
3. `adopt` on the TypeScript database succeeds, `migrate` then does nothing, the two databases still match, and `ctxflow_app` holds only `SELECT` on the version table.

Dump normalization (in `cmd/baseline`): no `pg_dump` version lines, no `OWNER TO ctxflow` (the migrating role owns what it creates; the function owners are other roles and stay), and the ACL statements of objects that another role owns (the SECURITY DEFINER functions) run under `SET LOCAL ROLE <owner>`. Without that, a non-superuser migrator would only get "no privileges could be revoked" and the grants would be lost silently.

## Parity with the TS core

The TS integration suite (`tests/integration`) is the safety net of the rewrite. It runs black-box over
HTTP against the Go binary, with the tests unchanged. `CTXFLOW_IT_SERVER` selects the server under test:
`ts` (default, the Nitro build) or `go`; any other value is an error.

```sh
pnpm test:parity                              # the files of go/parity.toml; fails if any test fails
pnpm test:parity --all                        # every integration file against Go: PASS/FAIL table, no gate
pnpm test:parity --file tests/integration/instance.test.ts   # one file
CTXFLOW_IT_SERVER=go pnpm test:integration    # the whole suite, plain vitest output
```

With `CTXFLOW_IT_SERVER=go` the global setup starts the Postgres stack as usual and migrates it with the TS
migrator (`pnpm db:migrate`). It then builds the binary once with
`go build -tags testbuild -o <path> ./cmd/ctxflow` (run from `go/`; `GOTMPDIR` and `GOCACHE` default to
`~/.cache/go-tmp` and `~/.cache/go-build` when unset, because `/tmp` may be a small tmpfs) and runs
`ctxflow migrate adopt` as the owner role, since `serve` refuses a database that is not adopted. The binary
goes to `go/bin/ctxflow` (override with `CTXFLOW_IT_GO_BIN`).

Every test that starts a server runs `ctxflow serve` with the same environment as the Node server. The Go
server must read these variables under the same names: `CTXFLOW_DATABASE_URL`, `BETTER_AUTH_SECRET`,
`BETTER_AUTH_URL`, `HOST`, `PORT`, `CTXFLOW_MAIL_TRANSPORT`, `CTXFLOW_AUTH_METHODS` and every other
`CTXFLOW_*` variable the tests set.

A file enters `go/parity.toml` when it passes fully; the manifest is the gate that CI runs. Today it lists
only `end-user-keys-sql.test.ts`, which never starts a server: it proves the build, the migration and the
adopt step, nothing more.

`adopt` needs the baseline in `go/migrations` to match the TS migrations. A new TS migration breaks parity
until the baseline is regenerated (`go run ./cmd/baseline generate`).

### Test build

`-tags testbuild` compiles in the test-only routes (`/api/_test/*`, the counterpart of
`CTXFLOW_TEST_BUILD=1` in the Nitro build), mounted by `internal/testbuild`. A default build has none of them.
