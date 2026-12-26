# ctxflow core in Go

The ctxflow core in Go. Structure, layers, libraries and gates: [ARCHITECTURE.md](ARCHITECTURE.md).

## Build and run

```sh
# from the repository root: build the web app, then copy it into the binary
pnpm exec vite build
make -C go spa
cd go
go build -o ctxflow ./cmd/ctxflow
CTXFLOW_DATABASE_URL=postgres://ctxflow_app:<pw>@localhost:5432/ctxflow \
CTXFLOW_AUTH_SECRET=<32+ characters> CTXFLOW_BASE_URL=http://localhost:3000 \
CTXFLOW_DATABASE_MIGRATION_URL=postgres://ctxflow:<pw>@localhost:5432/ctxflow ./ctxflow serve
# `serve` migrates first (CTXFLOW_UPGRADE_MODE=auto, the default). Without the migration URL set CTXFLOW_UPGRADE_MODE=manual
# and run `./ctxflow migrate` yourself.
curl localhost:3000/api/v1/health
curl localhost:3000/api/v1/openapi.json   # the public OpenAPI 3.1 document
```

`SIGINT` or `SIGTERM` stops the server: it stops accepting connections, lets in-flight requests finish (up to 25 s) and exits 0. The grace is 25 s, so the container stop grace must be longer; a second signal kills the process at once.

Without the two web-app steps the binary still builds and serves the API, but every page answers 404 and `serve` logs a warning at start. `CTXFLOW_SPA_DIR` serves the app from a directory instead. A port already in use stops `serve` at start with exit code 1, before any background job runs.

Health answers 503 when the database ping does not finish in 5 s.

**Database limits.** A transaction that a request opens gets `statement_timeout` (`CTXFLOW_DB_STATEMENT_TIMEOUT`, default 60 s, `0` is off, at least 1 ms otherwise), set with `set_config(..., true)` in the statement that sets the tenant, and waits at most 10 s for a connection of the pool. The transaction turns both failures into the domain error `UNAVAILABLE`, and every HTTP error sink (the contract, `/api/auth/*`, the organization and OAuth routes, the license push, the web app) answers it as 503. A context marked with `txmode.Background` is exempt from both: the job runner, `background.Group.Detached`, the base context of the job trigger, the start-up work of `serve` (role check, license cert and activation, the missing-row warning) and the root context of every command but `serve` (`migrate`, `sweep`, `span`, `oauth-client`, `setup`, `bootstrap-roles`, `reset-password`, `openapi`). The job lock connection does not use these helpers.

## Commands

`ctxflow <command>`; `ctxflow <command> --help` (or `-h`) prints the usage of a command and does nothing else. The image entrypoint maps only these first arguments: `serve`, `migrate`, `rebuild` (is `span rebuild`), `setup`, `reset-password`, `bootstrap-roles`, `version` (or `--version`) and `help`; any other first argument is run as a program. Run the other commands (`openapi`, `sweep`, `oauth-client`, the API client) as `ctxflow <command>` inside the container, for example `docker compose exec core ctxflow sweep`.

| Command                                   | What it does                                                                                                                                                             |
| ----------------------------------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------ |
| `serve`                                   | Start the server (migrates first in the default upgrade mode).                                                                                                           |
| `openapi [--public]`                      | Print the OpenAPI document.                                                                                                                                              |
| `migrate [up\|status]`                    | Apply or show the migrations.                                                                                                                                            |
| `sweep [job...\|runs]`                    | Run the background jobs once.                                                                                                                                            |
| `span rebuild`                            | Project the ledger into `span` again.                                                                                                                                    |
| `oauth-client add\|list\|disable\|remove` | Manage the OAuth clients.                                                                                                                                                |
| `setup`                                   | First admin, organization, project, keys and sample data, no browser.                                                                                                    |
| `reset-password --email <email>`          | Print a single-use password reset link for a user (30 minutes, no mail, no sign-in). Needs `CTXFLOW_DATABASE_URL` and `CTXFLOW_BASE_URL`; the user must have a password. |
| `bootstrap-roles`                         | Create the database roles (admin connection, once per database).                                                                                                         |
| `help`                                    | Print the usage text.                                                                                                                                                    |
| `version`, `--version`                    | Print the version of the binary; `--json` gives `{"version": …}`. Needs no server and no configuration.                                                                  |

## API client

The same binary calls the public API of a server: `ctxflow <group> <command> [flags]`, one command per operation of the public OpenAPI document. It needs no database and no server configuration.

```sh
./ctxflow login --api-url http://localhost:3000                             # sign in with your browser
./ctxflow login --with-token --api-url http://localhost:3000 < token.txt   # or with a service key or a personal token
./ctxflow whoami
./ctxflow projects create --name "My app"
./ctxflow projects list
./ctxflow help                  # the groups and their commands
./ctxflow projects --help       # the commands of a group, with their summary
```

The commands are built at start from [internal/cli/openapi.public.json](internal/cli/openapi.public.json), which is embedded in the binary: `pnpm api:generate` writes it and `pnpm check:api` fails when it is stale or two operations would get one command. In the container run it as `ctxflow <group> <command>` (`docker compose exec core ctxflow help`).

**Signing in.** `login` opens the browser, where you approve the request for one organization, and stores the session for that server (authorization code with PKCE, as the built-in client `ctxflow-cli`). The address is also printed; the browser must run on the same computer, because it comes back to a port on `127.0.0.1`. Over SSH or in a container use `login --with-token`, which reads a service key or a personal token from the standard input, never from the command line, checks it against the server and stores it; a token the server does not accept changes nothing. A server with `CTXFLOW_OAUTH=off`, or an older one, offers only the token. When `CI` is set (to anything but empty, `false` or `0`) and there is no terminal, `login` without `--with-token` ends with exit status 2 before any request, since nobody would use the browser; in CI, set `CTXFLOW_TOKEN` or use `login --with-token`. `login --json` writes `{"server", "source", "identity"}` on stdout once the credential is stored, with `source` `keyring` or `file` and `identity` as in `whoami --json`. Name the server as it names itself (`CTXFLOW_BASE_URL`): `localhost` and `127.0.0.1` are not the same server.

`whoami` says who the next command is, on which server and where the credential comes from; `whoami --json` is `{"server", "source", "identity"}`, where `source` is `flag`, `environment`, `keyring` or `file` and `identity` is the answer of `GET /api/v1/whoami`, or `null` on a server that does not have it. On such a server `login --with-token` and `whoami` check the token with `GET /api/v1/projects`.

**The browser session.** The access token lives 15 minutes. A command renews it when it is about to expire, or after a 401, so there is nothing to do; a session unused for 30 days ends. `--token` and `CTXFLOW_TOKEN` are never renewed. Commands that run at the same time share one renewal. If a renewal is cut off, or the server fails during one, run a command again within 25 seconds to keep the session; after that it asks you to `login` again on this computer. `logout` ends the session on the server and removes it; when the server cannot be reached it is only removed here, and it stays open until you revoke it in Connected apps. A new `login` on a server replaces the earlier one and ends its session. Revoking `ctxflow CLI` in Connected apps cuts every computer of that organization. Do not copy `credentials.json` to another computer: both would share one session, and the server ends all your CLI sessions when a refresh token is used twice. Sign in on each computer. `logout` of a token only removes it here: the token stays valid until it is revoked on the Credentials page. When it removes the server of the last `login` and `CTXFLOW_API_URL` is not set, `logout` says where the commands without a URL now go, and which other servers, apart from `https://app.ctxflow.sh`, you are still signed in to. `logout --json` writes `{"server", "removed", "revoked"}`: `removed` says that there was a stored credential and it was removed (not when its secret is still in the system keyring), `revoked` that its browser session was ended on the server.

**Which token and server.** A command takes the first of each:

| Token                                    | Server                         |
| ---------------------------------------- | ------------------------------ |
| `--token`                                | `--api-url`                    |
| `CTXFLOW_TOKEN`                          | `CTXFLOW_API_URL`              |
| the one stored by `login` for the server | the server of the last `login` |
|                                          | `https://app.ctxflow.sh`       |

A stored token is sent only to the server it was stored for. With a token from `--token` or `CTXFLOW_TOKEN` and a server from `--api-url` or `CTXFLOW_API_URL`, the stored credentials are not read, so CI needs no home directory. An empty `CTXFLOW_TOKEN` or `CTXFLOW_API_URL` counts as not set. An empty `--token` or `--api-url` is an error.

**Where it is stored.** `ctxflow/credentials.json` in the configuration directory of the user (`~/.config` on Linux, `~/Library/Application Support` on macOS, `%AppData%` on Windows) lists the servers, and the token or the session goes to the system keyring (service `ctxflow`, one item per server). When the keyring is missing, refuses it or does not answer in 30 seconds, `login` warns and writes it to that file, unencrypted and readable only by you (mode 0600; on Windows the permissions of your user folder protect it). On Linux and the BSDs, `DBUS_SESSION_BUS_ADDRESS` set and empty means that there is no keyring. `login --insecure-storage` chooses the file.

**Output.** Data goes to stdout; errors and notices go to stderr, and stdout is empty on an error. Without `--json` an answer is text for people: a list is a table (at most 8 columns, long cells cut, identifiers whole; stderr names the fields left out) and an object is one line per field. With `--json` stdout is the JSON of the API, and the last line of stderr after an error is one JSON object: the error of the server, or `{"code":"CLIENT","message":"…"}`. Control characters and ANSI sequences of recorded data never reach the terminal.

**Columns.** Most lists declare their columns (`x-cli-fields`): the table has exactly those, named by their path (`duration.p95Ms` is a field in an object), with `-` for a missing value and a list of values joined with `, `. The notice names the fields of which nothing is shown. `conversations get-chat` writes one block per turn instead, with its `turnRef` and with the question and the answer whole as the API gives them; one with no text says why (`expired`, `not_received`, …), and one marked `(cut)` or `(truncated)` is not all of the text: `turns get-text` gives the one that was cut.

**Confirmation.** A command that removes something or cannot be undone (`scores delete`, `api-keys revoke`, a change of settings …) has `--yes`. Without it, and with a terminal on stdin and stderr, it says on stderr what it does, on which server and with which flags, and asks `Continue? [y/N]` before it sends anything; only `y` or `yes` goes on, anything else ends with exit status 1. With no terminal to ask on (a script, CI, a pipe, `/dev/null`) it needs `--yes` and ends with exit status 2 without it.

**Pages.** A command of a paged operation says on stderr when there is more. `--all` gets every page and gives them as one answer; `--limit` stays the size of a page. When the server chooses the time window (`window` in the answer), the later pages ask for that same one, and the notice names it.

**Secrets.** A field the API never gives back, such as the key of a model provider, takes only `-` and is read from stdin: `ctxflow model-connections create-llm-connection … --api-key - < key.txt`.

**Retries.** A request answered 429 with a `Retry-After` (seconds or an HTTP date) of at most 60 seconds is sent again after that wait, at most 3 times. A GET that meets 502, 503, 504 or a network failure is tried 2 more times, after 1 and 2 seconds or the longer `Retry-After` of the answer; one of more than 60 seconds ends the tries. Not tried again: a request that ran out of its time limit, and a 502, 503 or 504 that carries an error of the API other than `UNAVAILABLE`. Each try stops after 90 seconds; `--timeout 5m` changes the limit, `--timeout 0` removes it and `--no-retry` turns the further tries off.

| Exit status | When                                                                                                        |
| ----------- | ----------------------------------------------------------------------------------------------------------- |
| 0           | Success                                                                                                     |
| 1           | Any other error of the API, an answer not from it, a missing operation, or a cancelled command              |
| 2           | Wrong use, found before any request (a missing `--yes` too), or a server that names itself with another URL |
| 3           | No token, a browser session that ended, a sign-in that was denied, or HTTP 401                              |
| 4           | HTTP 403                                                                                                    |
| 5           | HTTP 404 of something that does not exist                                                                   |
| 6           | HTTP 429, or a plan limit (`LIMIT_EXCEEDED`)                                                                |
| 7           | Network failure, time limit, or HTTP 502, 503, 504                                                          |

## Environment

Every variable (database, auth, mail, OAuth, limits, jobs, web app directory) is listed in the [configuration reference](../docs/configuration.md). `CTXFLOW_DATABASE_URL`, `CTXFLOW_AUTH_SECRET` and `CTXFLOW_BASE_URL` are required; every configuration problem is reported at once, and the process exits with a non-zero status.

## Checks

`make check` runs build, vet, lint, formatting, govulncheck, the quality ratchet and the tests.

## Semantic conventions

`internal/semconv` holds the core's copy of the ctxflow semantic conventions, which live in [ctxflow-edge](https://github.com/ctxflow-sh/ctxflow-edge). `make semconv-sync ARGS="<tag|branch|sha>"` (reads GitHub over HTTPS; set `GITHUB_TOKEN` or `GH_TOKEN` to avoid the anonymous rate limit) or `make semconv-sync ARGS="-local <path> [-ref <ref>]"` (a local checkout, read from git at the ref, so the working tree is ignored) rewrites `generated.go` (the attribute names and enum values the core reads, from the list in `tools/semconvsync`), `attributes.schema.json` and `VERSION` (ref, sha, semconv version), and the conformance goldens in `../tests/fixtures/conformance`. Never edit those files by hand. The dialect tables (`compat.json`, `tables.go`) are core code and stay hand-written.

## Hub client

`internal/platform/hub` calls the ctxflow hub through a client generated from the reduced copy of its OpenAPI document. `make hub-gen HUB_OPENAPI=<the full document>` updates the copy and the client, `make hub-check` (part of `make check`) fails when they are stale. Details: [ARCHITECTURE.md](ARCHITECTURE.md#the-ctxflow-hub-internalplatformhub).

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
- **Direct connection.** Use a direct Postgres connection, not a transaction-mode pooler (pgbouncer, or a provider's pooled connection URL): the advisory lock that serializes migrators is a session lock and has to live for the whole run. A second `ctxflow migrate up` waits (up to 5 minutes) and then finds nothing to do.
- **Timeouts.** Every migration connection has `lock_timeout = 10s`, A `NO TRANSACTION` file that has to wait longer starts with `SET lock_timeout = 0;`.
- **Version table.** `goose_db_version` is readable by `ctxflow_app` and nothing else (`migrate` revokes the default privileges of the owner on it).
- **Owner role.** `migrate` refuses to run as a superuser or any role but `ctxflow`: the version table would belong to someone else.
- **Boot guard.** `ctxflow serve` calls `migrate.Verify` at start. It refuses to start when the schema is behind the embedded migrations, or when the database was never migrated. It only warns when the database is ahead (a newer build ran on it). A database that cannot be reached does not stop the start. It reads as the app role.

## Integration and e2e tests

The Go integration suite is its own module (`integration/`); its layout, the stack, the environment variables and how to write a test are in [integration/doc.go](integration/doc.go). The browser specs are in `../tests/e2e` (Playwright, TypeScript).

```sh
make -C go integration                                   # every package, one stack set up once, each package on its own database
cd go/integration && go test -tags integration ./httpserver/ -run 'TestHTTP' -count=1 -timeout 60m   # one package alone
pnpm test:e2e                                            # the browser specs
make -C go upgrade                                       # the upgrade test (Docker; needs CTXFLOW_UPGRADE_FROM_IMAGE and CTXFLOW_UPGRADE_TO_IMAGE)
```

Locally the suite uses one long-lived Postgres container (compose project `ctxflow-it`), started on first use and never stopped by a run, so tests cause no Docker network churn. Each run gets its own database in it and drops it at the end. To remove the container and its data: `docker compose -p ctxflow-it down -v` (repository root).

The e2e specs (`../tests/e2e`, TypeScript) build the web app and the binary (`vite build`, `make -C go spa`, `go build -tags testbuild`) and start `ctxflow serve` with `tests/e2e/support/server.ts`.

### Test build

`-tags testbuild` compiles in the test-only routes (`/api/_test/*`), mounted by `internal/testbuild`. A default build has none of them.
