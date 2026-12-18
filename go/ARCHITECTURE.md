# Architecture of the Go core

The Go core is a rewrite of the TypeScript core (`server/`, `shared/`). The TypeScript layers it mirrors are in [AGENTS.md](../AGENTS.md); this file covers how the Go code is laid out.

## Structure

```
cmd/ctxflow/                 the binary (subcommands `serve`, `migrate`)
internal/<module>/           one package per domain module, like server/<module>/
    service.go               use case: business rules, unit of work
    repo.go                  all database I/O of the module
    rules.go                 pure functions (optional)
    http.go                  transport: reads the request, calls service or repo, writes the response
internal/platform/<x>/       cross-cutting code: config, db, httpserver, logging
tools/quality/               the ratchet (see Gates)
```

Dependencies go one way: `http -> service -> repo`. Rules are pure and any layer may call them. Reads may go `http -> repo`. A module never imports the internals of another module; it defines the small interface it needs (the consumer defines the interface). There is no `utils` package, no global state and no DI framework: `main` builds the objects and passes them down.

Conventions: errors are values (`errors.Is` / `errors.As`, wrapped with `%w`), `context.Context` is the first argument of every I/O call, and loggers are passed in (`log/slog`).

## Layers by file name

The layer of a file is its name. A custom `go/analysis` analyzer will enforce this (a later piece of work); today it is a convention that review enforces.

| File                    | May import                                           | Must not import                                    |
| ----------------------- | ---------------------------------------------------- | -------------------------------------------------- |
| `repo*.go`, sqlc output | `pgx`, `go-jet`, the database handle                 | `net/http`, the contract, other modules' internals |
| `service*.go`           | the repos and rules of its module, `context`, `slog` | `net/http`, the contract, `pgx`, `go-jet`          |
| `rules*.go`             | the standard library                                 | everything else: it is pure                        |
| `http*.go`              | `net/http`, the contract, services, repos            | `pgx`, `go-jet`, SQL                               |

## Libraries

| Need                       | Library                                   |
| -------------------------- | ----------------------------------------- |
| Postgres driver and pool   | `jackc/pgx` v5                            |
| Static SQL                 | `sqlc` (`sqlc.yaml`, `make sqlc`)         |
| Dynamic SQL                | `go-jet` (`make jet`)                     |
| Migrations                 | `goose`                                   |
| OAuth authorization server | `zitadel/oidc` v3 (`op`) and `go-jose` v4 |
| MCP server                 | `modelcontextprotocol/go-sdk`             |
| OTLP types                 | `go.opentelemetry.io/proto/otlp`          |
| JSON Schema validation     | `santhosh-tekuri/jsonschema` v6           |
| Email                      | `wneessen/go-mail`                        |
| Configuration              | `caarlos0/env` v11                        |
| Logging                    | `log/slog` (JSON handler)                 |
| OAuth client               | `golang.org/x/oauth2`                     |
| HTTP contract              | pending                                   |

Only the libraries the code uses are in `go.mod`; the rest arrive with the work that needs them.

## Gates

Run from `go/` with `make check` (CI runs the same):

- `go build ./...`, `go vet ./...`, `go test ./...`.
- `sqlc diff` and `sqlc vet`: the generated `*_sqlc.go` is current and no query touches the tenant scope. No database needed.
- `golangci-lint` v2 (`.golangci.yml`): staticcheck, govet, errcheck, gosec, unused, gocognit (max 15), revive (exported symbols documented), dupl, misspell, depguard, nolintlint, with gofmt and goimports as formatters. `make fmt` formats.
- `govulncheck ./...`.
- The ratchet: `go run ./tools/quality` counts the suppression directives (nolint, nosec, lint:ignore) and compares them with `quality-baseline.json`. A metric that rises fails; a baseline above the actual value fails too, so the file only goes down. Do not edit the baseline by hand.

The database access is described in [internal/platform/db/README.md](internal/platform/db/README.md): the tenant transaction, the opaque handle, `db.Q` and `db.Collect`, PgBouncer, sqlc and go-jet.

The linters, govulncheck, sqlc and the go-jet generator are pinned with the `tool` directive in `tools.mod`, a module apart from `go.mod` so their dependencies stay out of the binary. `make` runs them with `go tool -modfile=tools.mod`; there is nothing to install. Do not edit `.golangci.yml`, the ratchet or the baseline to make code pass; fix the code.
