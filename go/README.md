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

**Database limits.** A transaction that a request opens gets `statement_timeout` (`CTXFLOW_DB_STATEMENT_TIMEOUT`, default 60 s, `0` is off, at least 1 ms otherwise), set with `set_config(..., true)` in the statement that sets the tenant, and waits at most 10 s for a connection of the pool. The transaction turns both failures into the domain error `UNAVAILABLE`, and every HTTP error sink (the contract, `/api/auth/*`, the organization and OAuth routes, the license push, the web app) answers it as 503. A context marked with `txmode.Background` is exempt from both: the job runner, `background.Group.Detached`, the base context of the job trigger, the start-up work of `serve` (role check, license cert and activation, the missing-row warning) and the root context of every command but `serve` (`migrate`, `sweep`, `span`, `oauth-client`, `openapi`). The job lock connection does not use these helpers.

## Environment

Every variable (database, auth, mail, OAuth, limits, jobs, web app directory) is listed in the [README](../README.md#configuration). `CTXFLOW_DATABASE_URL`, `CTXFLOW_AUTH_SECRET` and `CTXFLOW_BASE_URL` are required; every configuration problem is reported at once, and the process exits with a non-zero status.

## Checks

`make check` runs build, vet, lint, formatting, govulncheck, the quality ratchet and the tests.

## Semantic conventions

`internal/semconv` holds the core's copy of the ctxflow semantic conventions, which live in [ctxflow-edge](https://github.com/ctxflow-sh/ctxflow-edge). `make semconv-sync ARGS="<tag|branch|sha>"` (reads GitHub over HTTPS; set `GITHUB_TOKEN` or `GH_TOKEN` to avoid the anonymous rate limit) or `make semconv-sync ARGS="-local <path> [-ref <ref>]"` (a local checkout, read from git at the ref, so the working tree is ignored) rewrites `generated.go` (the attribute names and enum values the core reads, from the list in `tools/semconvsync`), `attributes.schema.json` and `VERSION` (ref, sha, semconv version), and the conformance goldens in `../tests/fixtures/conformance`. Never edit those files by hand. The dialect tables (`compat.json`, `tables.go`) are core code and stay hand-written.

## Demo sample

The demo agent loads a sample of deterministic synthetic OTLP data (a support assistant of a fictional logistics company, over seven days) from `internal/demoagent/sample/demo.otlp.json.gz`. `make demo-sample` regenerates the file with `tools/demosample`; `make demo-sample-check` regenerates it in memory and fails when its JSON differs from the file. Neither target is part of `make check`.

## Migrations

The schema is managed with [goose](https://github.com/pressly/goose), embedded in the binary (`migrations/`). The first file, `00001_baseline.sql`, is the whole schema at the 0.6 release (tables, RLS policies, grants, SECURITY DEFINER functions with their owners, triggers, views, indexes). It is the source of truth: nothing generates it, so do not regenerate it.
**Go owns the schema.** `go/migrations` is the source of truth. Every schema change is a new goose file after the baseline (`00002_name.sql`, with `-- +goose NO TRANSACTION` for `CREATE INDEX CONCURRENTLY`). The integration and e2e suites build the database from empty with `ctxflow migrate`, so a goose file is exercised by every run.

| Command                  | Does                                                                |
| ------------------------ | ------------------------------------------------------------------- |
| `ctxflow migrate`        | Applies the pending migrations (`up`).                              |
| `ctxflow migrate status` | Lists the migrations and whether they are applied. Changes nothing. |

All commands read `CTXFLOW_DATABASE_MIGRATION_URL`, the URL of the owner role `ctxflow`.

- **New database.** Create the roles first (`docker/initdb/01-roles.sh`, or `bootstrap-roles` in the image), then `ctxflow migrate`. The baseline stops with a clear message when it does not run as `ctxflow` or a role is missing.
- **Databases from before 0.7.** The Go core only knows goose. `ctxflow migrate` does not convert a database that an earlier release migrated: that path is not supported here.
- **Direct connection.** Use a direct Postgres connection, not a transaction-mode pooler (pgbouncer, Neon pooled URL): the advisory lock that serializes migrators is a session lock and has to live for the whole run. A second `ctxflow migrate up` waits (up to 5 minutes) and then finds nothing to do.
- **Timeouts.** Every migration connection has `lock_timeout = 10s`, A `NO TRANSACTION` file that has to wait longer starts with `SET lock_timeout = 0;`.
- **Version table.** `goose_db_version` is readable by `ctxflow_app` and nothing else (`migrate` revokes the default privileges of the owner on it).
- **Owner role.** `migrate` refuses to run as a superuser or any role but `ctxflow`: the version table would belong to someone else.
- **Boot guard.** `ctxflow serve` calls `migrate.Verify` at start. It refuses to start when the schema is behind the embedded migrations, or when the database was never migrated. It only warns when the database is ahead (a newer build ran on it). A database that cannot be reached does not stop the start. It reads as the app role.

## Integration and e2e tests

Where each level lives: unit tests next to the code in `internal/`, integration tests in `integration/<domain>/` (Go, a package per domain, named as `internal/<domain>`), browser tests in `../tests/e2e` (Playwright, TypeScript). The Go suite runs black-box over HTTP against the built binary and a real Postgres. It is its own Go module (`integration/go.mod`: its dependencies stay out of the core's), documented in [integration/doc.go](integration/doc.go), with the shared helpers in `integration/harness`.

```sh
make -C go integration                                   # every package, one stack set up once, each package on its own database
cd go/integration && go test -tags integration ./httpserver/ -run 'TestHTTP' -count=1 -timeout 60m   # one package alone
pnpm test:e2e                                            # the browser specs
```

`make integration` runs `cmd/itrun`: it starts Postgres, builds the binary (`go build -tags testbuild -o go/bin/ctxflow ./cmd/ctxflow`; `GOTMPDIR` and `GOCACHE` default to `~/.cache/go-tmp` and `~/.cache/go-build` when unset, because `/tmp` may be a small tmpfs), migrates the empty database with `ctxflow migrate` as the owner role and makes a template database; then it runs `go test -tags integration ./...`, where every package copies the template into a database of its own. Without itrun a package sets the stack up itself. Set `CTXFLOW_IT_{ADMIN,OWNER,APP}_URL` (all three) to use an existing database (CI), and `CTXFLOW_IT_GO_BIN` to a prebuilt binary (it needs the `testbuild` tag; the setup then skips the build). No test needs node: the servers serve a placeholder web app from `CTXFLOW_SPA_DIR`, and the license server stub is Go (`integration/licensestub`; the e2e run it as a process, `integration/cmd/licensestub`). `make lint` vets and lints the module and `make quality` ratchets its duplicated code.

The e2e specs (`../tests/e2e`, TypeScript) build the web app and the binary (`vite build`, `make -C go spa`, `go build -tags testbuild`) and start `ctxflow serve` with `tests/e2e/support/server.ts`.

### Test build

`-tags testbuild` compiles in the test-only routes (`/api/_test/*`), mounted by `internal/testbuild`. A default build has none of them.
