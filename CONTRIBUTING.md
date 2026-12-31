# Contributing to ctxflow-core

Thank you for your interest in ctxflow-core. This repository holds the ctxflow service: OTLP ingestion, the evidence ledger, the read model and analytics, the API, the control plane and the web UI.

## Before you start

- **Small fixes** (a bug, a typo, a missing test): open a pull request directly.
- **New features, API changes or changes to the data model** (tables, columns, indexes, migrations): open an issue first and describe the problem. A short discussion before the code saves work on both sides.
- **Security issues**: do not open a public issue. Follow [SECURITY.md](SECURITY.md).

Everyone who takes part follows the [Code of Conduct](https://github.com/ctxflow-sh/.github/blob/main/CODE_OF_CONDUCT.md).

## Licenses in this repository

This repository has two licenses. Check which one applies to the files you change:

| Files                                                                          | License                                     |
| ------------------------------------------------------------------------------ | ------------------------------------------- |
| Everything under an `ee/` directory, and every file whose name contains `.ee.` | [ctxflow Enterprise license](ee/LICENSE)    |
| Third-party components                                                         | Their own licenses ([licenses/](licenses/)) |
| Everything else                                                                | [Elastic License 2.0](LICENSE)              |

A contribution to files under the Enterprise license stays under that license.

## Contributor License Agreement (CLA)

Before we can merge your first pull request, you sign the [Individual Contributor License Agreement](cla/individual.md). You sign it once, and it covers all your later contributions. On your first pull request, a bot asks you to sign it with a comment.

You keep the copyright of your contribution. The CLA gives the licensor the right to distribute your contribution under the licenses of this repository, and under other license terms in the future. Without this right, the project could not keep the two licenses above, or change them.

If you contribute as part of your work, your employer may own your contribution. In that case, your employer signs the [Corporate Contributor License Agreement](cla/corporate.md) and lists you as an authorized contributor. Email [oscar@ctxflow.sh](mailto:oscar@ctxflow.sh) to arrange it.

## Set up and check your change

Requirements and the local setup are in [Run locally](#run-locally). The layers of the Go server (services, repos, rules, errors) are in [go/ARCHITECTURE.md](go/ARCHITECTURE.md); the rules for contributors are in [AGENTS.md](AGENTS.md).

```sh
pnpm check              # lint, format, API client check, strict typecheck
make -C go check        # Go: build, vet, lint, vulnerabilities, quality ratchet, sqlc, generated shared files, migrations, tests
pnpm quality:ci         # duplication, docs, probable bugs, complexity, dead code, vulnerable dependencies
make -C go integration  # Go integration tests; needs Docker (see go/integration/doc.go)
pnpm test:e2e           # Playwright
```

`pnpm install` installs a Git pre-commit hook ([lefthook](https://lefthook.dev), `lefthook.yml`). On the staged files only, it formats them with Prettier (and with the golangci-lint formatters for Go) and re-stages them, then runs ESLint on the TypeScript and Vue files and golangci-lint on the Go packages you changed. It runs no tests; CI runs the full checks. In an emergency, skip it with `LEFTHOOK=0 git commit`.

A pull request is ready for review when `pnpm check` and `pnpm quality:ci` pass and the tests you touched pass. CI runs all of them.

- **Tests.** A fix comes with a test that fails without it. A feature comes with tests at the level where a user meets it: an end-to-end test, then an integration test, then a unit test only where the outer levels cannot reach the case.
- **API.** The HTTP API is declared in Go, next to each module (see [go/ARCHITECTURE.md](go/ARCHITECTURE.md), the HTTP contract layer). After a change, run `pnpm api:generate` to refresh `go/openapi.json`, the public document of the command line (`go/internal/cli/openapi.public.json`) and the web app client; `pnpm check:api` fails when they are stale.
- **Database.** Write a new goose migration in `go/migrations` (see [go/README.md](go/README.md), Migrations) and never edit a migration that is already released. Agree data-model changes in an issue before you write them.
- **Versions.** Do not change the version in `package.json`. It is set when a release is prepared.
- **CHANGELOG.** Do not edit `CHANGELOG.md`. It is written when a release is prepared, from the merged pull requests.

## Branches and pull requests

- Fork the repository and create a branch from `staging`.
- Open the pull request against `staging`. `main` only receives releases.
- Keep one topic per pull request. Write the title and the commit messages in English, in the imperative ("Add the window picker to the tools page", not "Added …").
- Describe what changes and why, and how you checked it. For a UI change, add a screenshot.

## Development

The ctxflow core: ingestion, evidence ledger, span read model, analytics, API, control plane and web UI. The server is one Go binary (`go/`) with Postgres; the web UI is a Vue single-page app built by Vite and embedded in the binary. The server is described in [go/README.md](go/README.md) and [go/ARCHITECTURE.md](go/ARCHITECTURE.md).

### Layout

| Path                                  | What it is                                                                                                                             |
| ------------------------------------- | -------------------------------------------------------------------------------------------------------------------------------------- |
| `go/`                                 | The server: one Go module (`cmd/ctxflow`, `internal/<module>`, migrations)                                                             |
| `go/migrations/`                      | The schema, as goose migrations (the baseline plus every change after it)                                                              |
| `go/openapi.json`                     | The OpenAPI document of the API, produced by the Go binary                                                                             |
| `go/internal/cli/openapi.public.json` | Its public operations only: the commands of the API client are built from it                                                           |
| `app/`                                | Web UI: Vue SPA (Vite, Vue Router, TanStack Query)                                                                                     |
| `app/src/generated/`                  | The API client, types and zod schemas of the web UI and the tests, generated from `go/openapi.json`                                    |
| `shared/`                             | What the web UI and the tests share that Go does not define: display rules and constants (roles and error codes are generated from Go) |
| `tests/`                              | End-to-end specs (Playwright): the web app against the real binary                                                                     |
| `scripts/`                            | Scripts of the TypeScript side (API client check, quality ratchet)                                                                     |
| `docker/`                             | The image entrypoint and the dev script that creates the database roles                                                                |
| `deploy/`                             | The self-hosting kit (compose stack, Caddy, backups): [deploy/README.md](deploy/README.md)                                             |
| `docs/`                               | [Getting started](docs/onboarding.md): sign-in, projects, API keys, the read API                                                       |

How `go/` is layered and which rules are enforced: [go/ARCHITECTURE.md](go/ARCHITECTURE.md). Rules for contributors: [AGENTS.md](AGENTS.md).

### Architecture of the code

- **Server.** One static Go binary: ingestion (`/v1/*`), the HTTP API (`/api/v1`), sign-in (`/api/auth/**`), the MCP endpoint, background work and the web UI with its fallback for deep links.
- **API client.** The OpenAPI document `go/openapi.json` is produced by the binary (`ctxflow openapi`). The web UI calls the API through the client generated from it (`app/src/generated/api`, `pnpm api:generate`), so there are no hand-written request or response types. The command line of the binary is built from the public document, `go/internal/cli/openapi.public.json`. `pnpm check:api` fails when a document or the client is stale.
- **Web UI.** A Vue SPA in `app/` (`app/index.html`, `app/src/`), built by Vite into `dist/app/`, which `make -C go spa` copies into the binary (hashed assets under `/assets`, long cache).

### Customer docs

The customer documentation is the docs site, `https://docs.ctxflow.sh`. The app links to it with absolute URLs, all built in `shared/docs.ts` (`DOCS`, `signalGuidePath`; the reason-code links in `app/src/lib/docs-links.ts`), and no longer serves guides itself: the binary redirects the old `/docs/**` paths (301) to the site. `docs/onboarding.md` (written here) stays in the repo as the operator reference; the quickstart for customers is on the site, at `https://docs.ctxflow.sh/getting-started/quickstart/`.

### Run locally

Requires Node ≥ 24, pnpm 11, Go (the version in `go/go.mod`) and Docker.

```sh
pnpm install
cp .env.example .env
docker compose up -d --wait postgres   # CTXFLOW_PG_PORT to change the host port
set -a; . ./.env; set +a               # the variables of .env for the commands below
cd go && go run ./cmd/ctxflow migrate  # apply the migrations (as the owner role)
go run ./cmd/ctxflow serve             # the server on http://localhost:3000
curl localhost:3000/api/v1/health      # {"status":"ok","db":"ok","semconv":"..."}
```

Fill `CTXFLOW_AUTH_SECRET` in `.env` first (`openssl rand -base64 32`): the server does not start without it. Without a built web app the binary serves the API only (`serve` logs a warning and every page answers 404); `pnpm exec vite build && make -C go spa` embeds the app (see [go/README.md](go/README.md)).

For the web UI with hot reload, set `CTXFLOW_BASE_URL=http://localhost:5173` in `.env`, start the server, and run `pnpm dev` in another terminal: the Vite dev server serves the SPA on `:5173` and proxies `/api` and `/v1` to the server (`CTXFLOW_DEV_URL`, default `http://localhost:3000`). The server accepts a mutating request only from the origin of `CTXFLOW_BASE_URL`, which in this setup is the Vite origin.

The internal page `/ui-kit` (component showcase) exists in `pnpm dev` only: production builds do not route it, so it gives the 404 page.

### Run in production

For a server, use the deployment kit in [`deploy/`](deploy/README.md): a compose stack (core, Postgres, Caddy with automatic TLS), external Postgres mode, daily S3 backups with `restore`, a Cloudflare mode, and the runbook (first deploy, upgrade, secret rotation). The rest of this section explains the image commands that the kit uses.

The image `ghcr.io/ctxflow-sh/ctxflow-core:<version>` (amd64 and arm64; Alpine, runs as a non-root user) has five commands, no checkout needed: the default (`serve`) starts the server, `bootstrap-roles` creates the database roles, `migrate` applies the migrations, `rebuild` projects the ledger into `span` again and `setup` prepares an empty instance without a browser. `--help` prints the list. How they fit in an upgrade: see Upgrades below.

```sh
docker pull ghcr.io/ctxflow-sh/ctxflow-core:<version>
# 1. Roles (once; safe to repeat). The database `ctxflow` must exist already; the admin URL must point at it.
#    Needs a Postgres superuser, or (16+) an admin with CREATEROLE, BYPASSRLS and CREATEDB (BYPASSRLS roles; see [Database roles](docs/internals.md#database-roles)). Passwords in URLs must be %-encoded.
docker run --rm -e CTXFLOW_ADMIN_URL=postgres://postgres:<admin password>@<host>:5432/ctxflow \
  -e CTXFLOW_OWNER_PASSWORD=<owner password> -e CTXFLOW_APP_PASSWORD=<app password> \
  ghcr.io/ctxflow-sh/ctxflow-core:<version> bootstrap-roles
# 2. Migrations, as the owner role (in the default `auto` mode the server does this itself; see Upgrades).
docker run --rm -e CTXFLOW_DATABASE_MIGRATION_URL=postgres://ctxflow:<owner password>@<host>:5432/ctxflow \
  ghcr.io/ctxflow-sh/ctxflow-core:<version> migrate
# 3. Server on port 3000. The image default CTXFLOW_UPGRADE_MODE=auto would migrate here and needs
#    CTXFLOW_DATABASE_MIGRATION_URL; step 2 did that already, so this run sets schema-manual.
docker run -d -p 3000:3000 -e CTXFLOW_UPGRADE_MODE=schema-manual \
  -e CTXFLOW_DATABASE_URL=postgres://ctxflow_app:<app password>@<host>:5432/ctxflow \
  -e CTXFLOW_AUTH_SECRET=<openssl rand -base64 32> -e CTXFLOW_BASE_URL=https://ctxflow.example.com \
  -e CTXFLOW_SMTP_URL=smtps://user:pass@smtp.example.com:465 -e CTXFLOW_MAIL_FROM=ctxflow@example.com \
  ghcr.io/ctxflow-sh/ctxflow-core:<version>
```

- **`bootstrap-roles`.** A command of the binary (`ctxflow bootstrap-roles`; no `psql` needed) that runs `go/internal/platform/migrate/roles.sql` with `CTXFLOW_ADMIN_URL`. The compose initdb script (`docker/initdb/01-roles.sh`) carries the same SQL, and a test keeps the two equal. Idempotent: roles that exist are kept, then their attributes, passwords and grants are set again to the exact values, and the database is handed to `ctxflow`. `CTXFLOW_OWNER_PASSWORD` and `CTXFLOW_APP_PASSWORD` are required here (no defaults; the dev defaults apply only to the compose initdb script), so re-running with other values changes the passwords. The command does not create the database: on an external Postgres create `ctxflow` first and point `CTXFLOW_ADMIN_URL` at it (another name: set `CTXFLOW_DB` too); it stops if the connection points at a different database (`/postgres`, `/defaultdb`) or the admin is one of the five roles. The admin must be a superuser, or (PostgreSQL 16+, as the admin role of many managed PostgreSQL providers, which has `CREATEROLE`, `CREATEDB` and `BYPASSRLS`) a role with `CREATEROLE` and `BYPASSRLS`, plus `CREATEDB` to hand the database over to `ctxflow` (a non-superuser can only change an attribute it has itself); the command then grants itself `SET` on the roles and `INHERIT` on `ctxflow`. The whole bootstrap runs in one transaction. It checks first what the admin may change and, if it cannot do what is needed (a role with `SUPERUSER`, `CREATEDB` or `REPLICATION` that the admin may not change), stops with a message before any change (see [Database roles](docs/internals.md#database-roles)). It enforces `NOSUPERUSER NOCREATEDB NOCREATEROLE NOREPLICATION` on the five roles and checks the final state. Passwords go through the environment, not the command line, and are sent to the server as bound values (never written to the output; with `log_statement = all` Postgres would log them, so do not run it with statement logging on). Without `CTXFLOW_ADMIN_URL` it reads the admin connection from the libpq variables (`PGHOST`, `PGPORT`, `PGUSER`, `PGPASSWORD`, `PGDATABASE`, `PGSSLMODE`), which keeps the admin password out of the command line (the deploy kit uses this). It also revokes `TEMPORARY` on the database from `PUBLIC` (a restored database needs it). Percent-encode special characters of passwords in every `postgres://` URL.
- **`migrate`.** Applies the goose migrations embedded in the binary (`go/migrations`) as the owner role (`CTXFLOW_DATABASE_MIGRATION_URL`, a direct connection). How it works: How migrations are applied. When it runs: Upgrades.
- **`setup`.** Prepares an empty, migrated instance with no browser: the first admin (password sign-in), an organization, a project with its `dev`, `staging` and `prod` environments, an ingest key for `dev` and a viewer service key for the MCP server. It works on the database, like `oauth-client`, and needs `CTXFLOW_DATABASE_URL` (as `ctxflow_app`) and `CTXFLOW_BASE_URL`. Options: `--email` (default: the first address of `CTXFLOW_INSTANCE_ADMINS` when set in the environment of the command, else `admin@ctxflow.local`), `--name` (`Admin`), `--password` (12 to 128 characters; default a random one), `--org` (`Default`), `--project` (`My project`), `--sample` (loads a week of sample traces into `dev`) and `--json` (one JSON object on stdout: URLs, admin login, ids of the organization, project and environments, both keys, the OTLP endpoint and the MCP URL). The password and the keys are shown once. Run it on an instance that has no user: it refuses, and changes nothing, when one exists. Each step is its own transaction: if one fails, the output lists what was already created. The admin email must be in `CTXFLOW_INSTANCE_ADMINS` of the server for the instance-admin routes: when it is not in that variable in the environment of the command, the output has a `hint` that says so. Example: `docker compose run --rm core setup --sample --json`.
- **Run time.** `CTXFLOW_DATABASE_URL` (as `ctxflow_app`; plus `CTXFLOW_DATABASE_MIGRATION_URL` in the `auto` upgrade mode), `CTXFLOW_AUTH_SECRET` and `CTXFLOW_BASE_URL` (the public base URL, the origin users open), and, with `magic-link` in `CTXFLOW_AUTH_METHODS`, a mail transport (`CTXFLOW_SMTP_URL` + `CTXFLOW_MAIL_FROM`, or `CTXFLOW_MAIL_TRANSPORT=log` for a trial): the server refuses to start without it. `PORT` and `HOST` (defaults 3000 and all interfaces) set the listener. Every other variable is optional: see [Configuration](docs/configuration.md).
- **Check.** `curl <url>/api/v1/health` answers `{"status":"ok","db":"ok","semconv":"..."}` (the semconv version the server knows). `/docs` redirects to the docs site.
- **Logs.** Every line the server writes is one JSON object: `{"time","level","msg", ...fields}` (`level` is `info`, `warn` or `error`; `warn` and `error` go to stderr, the rest to stdout). An unexpected error in a request is logged at `error` as `request failed`, with the operation and the error. The background jobs log `job ran` with their name and duration, and `job skipped` when another process holds the job. Mail with `CTXFLOW_MAIL_TRANSPORT=log` writes the message, links included, to the log.
- **Shutdown.** `SIGINT` or `SIGTERM` stops accepting connections, lets in-flight requests finish (up to 25 s) and exits 0; make the container stop grace longer than that.
- **Ingest health.** `/api/v1/health` is liveness only (200 while the process and the database answer, else 503); use it for the container healthcheck. `/api/v1/health/ingest` is for an external uptime monitor. With `CTXFLOW_INGEST_STALE_HOURS` unset it answers 200 `{"status":"off",...}`. When set to a positive number of hours, it compares the newest event of the whole ledger (all tenants, read with the `SECURITY DEFINER` function `ctxflow_last_ingest()`, one primary-key lookup) with that threshold: 200 `{"status":"fresh"|"empty","stale":false,"ageSeconds":n,"staleAfterHours":h}`, and **503** `{"status":"stale","stale":true,...}` when the newest event is older. `empty` (nothing ingested yet) is 200, so a new deployment does not alert before its first trace. A database error answers 503 `{"status":"unknown"}`. The body holds a status, an age and the threshold, never tenant data. Point the monitor at `/api/v1/health/ingest` and alert on non-200; a quiet period never restarts the container because the healthcheck uses `/api/v1/health`. The age is the receipt time of the newest event, not a per-tenant value: one active tenant keeps it fresh. A value that is not a positive number stops the server at start.
- **Release.** Pushing a tag `vX.Y.Z` (it must match `package.json`) runs `.github/workflows/release.yml`, which first requires a green CI run of that commit (CI includes the `upgrade` job: see the upgrade test under Evidence ledger) and then pushes `<version>` and `<major.minor>` to GHCR, followed by the Helm chart (`oci://ghcr.io/ctxflow-sh/charts/ctxflow`, same version). To publish the chart again for an existing release (a chart change without a core change), run the workflow by hand with that version; a chart version already published is never replaced. CI builds the image on every pull request (amd64, no push).

#### Upgrades

A release can change the schema (migrations, forward only: there is no down migration) and how stored spans are projected (see [Evidence ledger](docs/internals.md#evidence-ledger), Span rebuild). `CTXFLOW_UPGRADE_MODE` says how much of that the server does by itself (the same in the image and in the binary). The step-by-step procedure for the compose kit is in [`deploy/README.md`](deploy/README.md), "Upgrade".

| Mode            | At `serve` start                                                                                                                                                                                 | You run                                             | Default                                   |
| --------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------ | --------------------------------------------------- | ----------------------------------------- |
| `auto`          | `ctxflow serve` runs the migrations first (needs `CTXFLOW_DATABASE_MIGRATION_URL`; without it the server does not start); a failure stops the server; then the server rebuilds in the background | nothing: change the image tag or replace the binary | the image and the binary (variable unset) |
| `schema-manual` | no migration; rebuilds in the background                                                                                                                                                         | `migrate` before the new version starts             |                                           |
| `manual`        | nothing                                                                                                                                                                                          | `migrate`, then `rebuild`                           | (the tests set it)                        |

- Only `ctxflow serve` migrates, and only in `auto` (the default): `schema-manual` and `manual` never migrate, so run `migrate` yourself. A stop signal during the start-up migration ends the start (exit 0); the migration that was running is rolled back.
- `bootstrap-roles` is not part of any mode. Run it when a release adds a role (the release notes say so) and on the first install.
- **Schema check.** The server refuses to start when the database schema is older than the build: it exits with a message that names the missing migration and the `migrate` command. A schema that is newer only logs a warning, which is what lets you go back one image version after an upgrade (the old code runs on the newer schema, because the migration of release N must work with the code of release N-1: see Migration rule under Upgrades). This is supported one release back. Which kit to use: `deploy/README.md`, Upgrade.
- **Back up first.** Migrations do not go backwards. The way back from a bad upgrade is to restore the backup, or point-in-time recovery on a managed database (see `deploy/README.md`, Backups and Roll back).
- **Slow migrations.** Each migration runs in its own transaction with a lock timeout (10 s), so a migration that cannot get its lock fails instead of waiting behind traffic; a failure leaves the earlier migrations applied and a rerun continues. A migration must build indexes on the big tables with `CREATE INDEX CONCURRENTLY`, outside a transaction (`-- +goose NO TRANSACTION`), which does not block writes (`make check` in `go/` checks migrations); the release notes in `CHANGELOG.md` name any migration that locks tables, so upgrade across it in a maintenance window. A big database can still take minutes: in `auto` mode the container logs `migrate: applied ...` lines. To control the time, apply the schema first with `migrate` (the same command, in a maintenance window). The compose healthcheck is described in `deploy/README.md`, Upgrade.
- **Rolling upgrade (several instances).** Supported from the previous release only; the release notes say when a migration does not allow it. Two versions run at the same time while the old instances are replaced. Concurrent `migrate` runs are safe (advisory lock), and the background rebuild is safe with several instances. Data that an old instance writes during the overlap is projected by the old code. An append by code with another projection tag drops the tag of the chain, so those chains are rebuilt again once the old instances are gone.

#### Without Docker

Build the binary once, then run it (no Node or `pnpm` at run time). Create the roles with `ctxflow bootstrap-roles` (above). To install a release binary instead of building one: [`deploy/binary.md`](deploy/binary.md).

```sh
pnpm install --frozen-lockfile
pnpm exec vite build && make -C go spa     # the web app, copied into the binary
cd go && CGO_ENABLED=0 go build -trimpath -o ctxflow ./cmd/ctxflow
PORT=3000 HOST=0.0.0.0 \
CTXFLOW_DATABASE_MIGRATION_URL=postgres://ctxflow:<owner password>@<host>:5432/ctxflow \
CTXFLOW_DATABASE_URL=postgres://ctxflow_app:<app password>@<host>:5432/ctxflow \
CTXFLOW_AUTH_SECRET=<openssl rand -base64 32> CTXFLOW_BASE_URL=https://ctxflow.example.com \
CTXFLOW_SMTP_URL=smtps://user:pass@smtp.example.com:465 CTXFLOW_MAIL_FROM=ctxflow@example.com \
./ctxflow serve
```

`serve` applies the migrations first (the default `auto` mode, which needs `CTXFLOW_DATABASE_MIGRATION_URL`; see Upgrades). The fonts are bundled with the app (no request to a font provider at build or run time). The run-time variables are the same as for the image.

### Code quality

Beyond the gates, `pnpm quality` measures what types, lint and format do not see, over `app/`, `shared/` and `scripts/` (the Go side has its own ratchet: `make quality` in `go/`):

| Metric                                                 | Tool                                           | Goal                                              |
| ------------------------------------------------------ | ---------------------------------------------- | ------------------------------------------------- |
| Duplicated lines (%) and clones                        | jscpd (`.jscpd.json`)                          | < 3 %                                             |
| Public functions/classes without JSDoc                 | eslint-plugin-jsdoc `require-jsdoc`            | 0                                                 |
| Excess docs (JSDoc > 15 lines or longer than the body) | `scripts/quality.ts` (TypeScript compiler API) | 0                                                 |
| Probable bugs                                          | eslint-plugin-sonarjs (recommended)            | 0, or suppressed with a justification on the line |
| Cognitive complexity > 15                              | sonarjs `cognitive-complexity`                 | 0                                                 |
| Dead code (files, exports, types, dependencies)        | knip (`knip.json`)                             | 0                                                 |
| High/critical vulnerabilities                          | `pnpm audit --audit-level high`                | 0                                                 |

The eslint quality rules live in `eslint.quality.config.mjs` (extends the main config); they do not affect `pnpm lint`. Excluded from measurement: generated files (`app/src/generated`) and `app/src/components/ui` (vendored shadcn-vue output).

```sh
pnpm quality         # fail if any count rose or a new high/critical advisory appeared; prints deltas and goals
pnpm quality:update  # rewrite quality-baseline.json (refuses if anything rose)
pnpm quality:ci      # what CI runs: pnpm quality + fail if the baseline is higher than actual
```

Ratchet: `quality-baseline.json` holds the current counts. Numbers may only go down. When one drops, run `pnpm quality:update` and commit the new baseline in the same PR; CI rejects a stale (too high) baseline.

Suppressions: a finding that is legitimate on one line can be silenced with `// eslint-disable-next-line sonarjs/<rule> -- <reason>`. The sonarjs and jsdoc plugins are registered (rules off) in `eslint.config.mjs`, so the comment is valid in `pnpm lint`; `pnpm quality` reads eslint's output, where suppressed findings do not appear, so they are not counted. A reason after `--` is mandatory (`@eslint-community/eslint-comments/require-description`), and a stale or unneeded directive fails `pnpm quality` (`eslint/unused-directive`).

Rule for agents (boy scout): never raise a number. Fix the findings in the files you touch, and lower the baseline in the same PR. When a metric reaches its goal, the goal becomes a hard failure.

### Branches and releases

- `main` holds the released code. A push to `main` runs CI. A `vX.Y.Z` tag on `main` runs `release.yml` and pushes the image to GHCR.
- `staging` is the integration branch; CI runs on every push to it.
- Work happens in `fix/*` and `feature/*` branches cut from `staging`. Open the pull request against `staging`.
- A release is a pull request `staging` -> `main`. After it merges, tag `main`, then merge `main` back into `staging` so the release commit and any hotfix are in both.
- A hotfix may target `main` directly; merge `main` back into `staging` right after.

### Gates

```sh
pnpm check   # eslint (0 warnings) + prettier --check + API client check + typecheck of every project (vue-tsc and tsc, strict)
make -C go check   # the Go gates: build, vet, lint, govulncheck, quality ratchet, sqlc check, tests
pnpm format  # fix formatting
```

CI runs the same gates on every push to `main` or `staging` and on every pull request to either.

TypeScript is pinned to 6.x (`pnpm-workspace.yaml` override) because typescript-eslint does not support TypeScript 7 yet.
