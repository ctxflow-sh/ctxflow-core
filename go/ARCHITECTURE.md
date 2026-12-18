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

The layer of a file is its name. The `layers` analyzer enforces it (see [Enforced rules](#enforced-rules)).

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
- `golangci-lint` v2 (`.golangci.yml`): staticcheck, govet, errcheck, gosec, unused, gocognit (max 15), revive (exported symbols documented), dupl, misspell, depguard, nolintlint and `layers` (the analyzer below), with gofmt and goimports as formatters. `make fmt` formats. `make` runs a golangci-lint build with `layers` inside (`bin/custom-gcl`, built from `.custom-gcl.yml`; `make lint-bin`).
- `govulncheck ./...`.
- The ratchet: `go run ./tools/quality` counts the suppression directives (nolint, nosec, lint:ignore) and compares them with `quality-baseline.json`. A metric that rises fails; a baseline above the actual value fails too, so the file only goes down. Do not edit the baseline by hand.

## Enforced rules

`tools/layers` is a `go/analysis` analyzer (its own module, type-aware) that golangci-lint runs as a module plugin. The role of a file is its name: `repo*.go`, `service*.go`, `rules*.go`, `http*.go`, and the sqlc output `*_sqlc.go`. Test files are not analyzed.

- **SQL doors.**
  - `db.Q`, `db.Collect` and `db.CollectOne` (and the `db.Queryer` type) only in `repo*.go` and `*_sqlc.go`.
  - A method `Exec`, `Query` or `QueryRow` that takes `(context.Context, string, ...)` (`db.Queryer`, sqlc's `DBTX`, the pgx types) only in `*_sqlc.go`, so a repo never writes a SQL string. `platform/db`, `platform/migrate` and `cmd/baseline` are the low-level exceptions.
  - The statement of `Collect` must be jet's own `SelectStatement`, and no struct outside `platform/db` may embed a jet type: embedding it and overriding `Sql()` would pass the sealed interface with free text.
- **Jet.** `go-jet` and the generated `internal/platform/db/jet` only in `repo*.go` and `internal/platform/db`. These identifiers of `github.com/go-jet/jet/v2/postgres` are banned outside `internal/platform/db`, because they open free text or inline a value:
  - Raw SQL: `RawStatement`, `Raw`, `RawBool`, `RawInt`, `RawFloat`, `RawString`, `RawBytea`, `RawDate`, `RawTime`, `RawTimez`, `RawTimestamp`, `RawTimestampz`.
  - Free function, operator, token and name: `Func` (a function jet lacks gets a wrapper in `platform/db` with a closed list of names), `CustomExpression`, `BinaryOperator`, `Token`, `Window`, `NewTable`, `CTE`, `NewEnumValue`.
  - Inlined arguments: `Timestampz` and `Timez` (use `TimestampzT` and the other bound constructors), `Decimal`, and `DATE_TRUNC` with a timezone argument.
  - Allowed on purpose: the typed columns with `.From(derivedTable)`, the `*Exp` casts and every value constructor that binds a `$n` parameter. The list comes from a scan of the exports of jet v2.16; rescan it when jet is upgraded.
- **Roles.**
  - `rules*.go` may not import `platform/db` and may not call a function declared in a `repo*.go`, `service*.go` or `*_sqlc.go` file.
  - `repo*.go`, `service*.go` and `rules*.go` may not import `net/http` or `internal/platform/api`.
  - In a domain module (`internal/<module>`), a file that is not `repo*.go` uses only `db.WithTenant`, `WithEnvironment`, `WithoutTenant`, `Options`, `EnvironmentOptions`, `Environment`, `TenantTx`, `Unscoped`, `Handle`, `Pool`, the errors, `UniqueViolation` and the planner settings from `platform/db`.
- **Imports.** `pgx`, `database/sql` and `lib/pq` only in `internal/platform/db`, `internal/platform/migrate`, `cmd/baseline` and sqlc output. `unsafe` and `reflect` only in `internal/platform/db`. `huma` and `chi` only in `internal/platform/api`. `db.WithTenantSwitch` only from `internal/purge`.
- **No suppression.** A `//nolint` of any linter, including `layers`, counts in the ratchet, whose baseline is 0, so it fails `make check`. A file cannot exempt itself with a generated-code header: golangci-lint does not exclude generated files from `layers`, a header is only valid in `*_sqlc.go` and the jet output, and a `*_sqlc.go` file without the header is an error. The role is read from the real file name, not from a `//line` directive.

Known gaps: a module importing another module's internals is not checked; SQL can still change the scope inside a transaction (`select set_config('app.tenant_id', ...)` in a query; `sqlc vet` stops it in static SQL, and `Options.VerifyScope` is the insurance).

The database access is described in [internal/platform/db/README.md](internal/platform/db/README.md): the tenant transaction, the opaque handle, `db.Q` and `db.Collect`, PgBouncer, sqlc and go-jet.

The linters, govulncheck, sqlc and the go-jet generator are pinned with the `tool` directive in `tools.mod`, a module apart from `go.mod` so their dependencies stay out of the binary. `make` runs them with `go tool -modfile=tools.mod`; there is nothing to install. Do not edit `.golangci.yml`, the ratchet or the baseline to make code pass; fix the code.
