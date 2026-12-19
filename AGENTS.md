# Working on ctxflow-core

Instructions for contributors and coding agents. The README describes the product and how to run it.

## Layout

- `go/` is the core: the server (ingestion, ledger, API, control plane, auth, MCP) as one Go binary that embeds the web app. How it is layered (transport, service, repo, rules), the libraries, the gates and the rules the linters enforce are in [go/ARCHITECTURE.md](go/ARCHITECTURE.md). Read it before you change the server.
- `app/` is the web app (Vue, Vite). It talks to the server through the client generated from `go/openapi.json` (`pnpm api:generate`; `pnpm check:api` fails when it is stale). `shared/` holds the code the web app and the tests share.
- Tests, by level: unit tests next to the code in `go/internal`; integration tests in `go/integration/<domain>` (Go, its own module, a package per domain named as `go/internal/<domain>`, shared helpers in `go/integration/harness`, conventions in `go/integration/doc.go`; `make -C go integration`); browser tests in `tests/e2e` (Playwright, TypeScript). The integration and e2e suites run black-box over HTTP against the Go binary. `tests/` still holds the TypeScript integration and upgrade suites that are being moved to Go.
- The schema is owned by the goose migrations in `go/migrations`. A schema change is a new migration file after the baseline (see go/README.md, Migrations).

## Gates

- Go: `make check` in `go/` (build, vet, lint, govulncheck, quality ratchet, sqlc check, tests).
- TypeScript (web app, tests, scripts): `pnpm check` runs lint, formatting, the API client check and the type check. `pnpm quality:ci` is the quality ratchet. CI runs the same.

## Rules for contributors and coding agents

Do not edit the lint configuration (`eslint.config.mjs`, `go/.golangci.yml`, `go/tools/layers`), the check scripts (`scripts/check-*.ts`, `scripts/quality.ts`, `go/tools/quality`) or any `tsconfig` to make code pass. Fix the code. A change to any of these files needs the owner's approval.

The quality baselines (`quality-baseline.json`, `go/quality-baseline.json`): never raise a metric and never edit a baseline by hand; lower them with `pnpm quality:update` or `make quality-update`. Any increase needs the owner's approval.

Also: no `any`, no unchecked cast, no `@ts-ignore`, no `//nolint`, no new `eslint-disable`.
