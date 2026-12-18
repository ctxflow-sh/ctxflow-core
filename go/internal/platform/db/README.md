# platform/db

The data layer entry point: the pgx pool and the transactions of the use cases. Port of `server/utils/tenant.ts` and `server/utils/db.ts`.

## Entry points

| Call                                                                                                    | Use                                                                                                                                                                                                                                      | TS equivalent                  |
| ------------------------------------------------------------------------------------------------------- | ---------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- | ------------------------------ |
| `WithTenant(ctx, pool, tenantID, Options{ProjectID, LimitProjectID, Snapshot, VerifyScope}, fn)`        | every use case on tenant tables; `fn(ctx, TenantTx)`                                                                                                                                                                                     | `withTenant`                   |
| `WithEnvironment(ctx, pool, tenantID, limitProjectID, environmentID, EnvironmentOptions{Snapshot}, fn)` | a read of one environment: finds its project, sets `app.project_id`, `apierr` NOT_FOUND when the tenant (or the project a limited caller belongs to) has no such environment; `InProject` inside it refuses any project but the limit    | `withEnvironment`              |
| `tx.Savepoint(ctx, fn)`                                                                                 | nested transaction with its own handle; an error rolls back to the savepoint only                                                                                                                                                        | `nestedTransaction`            |
| `tx.InProject(ctx, projectID)`                                                                          | sets `app.project_id` in a transaction that started without it; refuses (NOT_FOUND) any project but `Options.LimitProjectID` when the transaction is limited. Inside a savepoint it also moves the parent when the savepoint is released | `inProject`                    |
| `tx.SetLocal(ctx, db.StatementTimeout(d), db.NestedLoops(false), db.JIT(false), db.WorkMem(64))`        | planner settings, a closed set; `Setting.Reset()` puts one back to its default                                                                                                                                                           | `set local ...` of the readers |
| `WithoutTenant(ctx, pool, snapshot, fn)`                                                                | tables without row-level security (instance, licensing schema, sessions, job tables) and calls to `SECURITY DEFINER` functions; `fn(ctx, Unscoped)`                                                                                      | `useDb()` outside `withTenant` |
| `WithTenantSwitch(ctx, pool, fn)`                                                                       | one transaction that `enter(tenantID)`s several tenants; only the account delete may use it                                                                                                                                              | `withTenantSwitch`             |

`fn` returning nil commits; an error or a panic rolls back (with a context that survives a cancelled request). The handle (`TenantTx`, `Unscoped`) has no query methods and stops working when `fn` returns (`ErrClosed`). `set_config(..., true)` is transaction-local, so nothing leaks to the next client of a pooled connection.

**Every transaction of this package starts with one statement that sets `app.tenant_id` and `app.project_id` locally** (to the tenant and project, or to `''` for `WithoutTenant`). There is no autocommit handle. A value that SQL set at session level (`set_config(..., false)`) on a pooled connection therefore never reaches a policy inside our transactions: the local value wins, and `''` means no rows. A tenant table read through `Unscoped` shows no rows and refuses writes.

The caller context (`tenant.Context`: tenant and optional limiting project) lives in `internal/platform/tenant`; `db` takes plain IDs. A service that takes it must apply the limit (see `projects.Service`).

## Running SQL

Only repo files and sqlc output run SQL, through `db.Q(tx)` (static SQL, sqlc) or `db.Collect[T](ctx, tx, stmt)` / `db.CollectOne[T]` (dynamic SQL; `stmt` is a go-jet `postgres.SelectStatement`, sealed by jet's unexported methods: a type with only `Sql()` or a string does not compile). A repo imports `db.ErrNoRows` and `db.UniqueViolation(err)` instead of pgx.

Rows must be read to the end or closed: an unclosed `Rows` makes the `COMMIT` fail with `conn busy` (`Collect` and sqlc output always close them).

```go
// internal/<module>/repo.go
func list(ctx context.Context, tx db.TenantTx, tenantID string) ([]Project, error) {
	return New(db.Q(tx)).ListProjects(ctx, ListProjectsParams{TenantID: tenantID})
}
```

`db.Q` returns an unexported wrapper that implements only `Queryer` (the `DBTX` of sqlc's pgx/v5 output): a type assertion to `pgx.Tx` fails and `Rows.Conn()` is nil.

Rules for the layer analyzer and depguard (a later piece of work; today review enforces them, and **free-text SQL written in a service or repo file is not prevented by any type**):

- The methods of `db.Queryer` (`Exec`, `Query`, `QueryRow`) only from `*_sqlc.go` (a type-aware rule); `db.Q` and `db.Collect*` only from `repo*.go` and `*_sqlc.go`. A repo file never writes a SQL string.
- `github.com/jackc/pgx` only in `internal/platform/db`, `internal/platform/migrate`, `cmd/baseline` and `*_sqlc.go`. `unsafe` and `reflect` banned outside `internal/platform/db`.
- `internal/platform/db/jet` only from `repo*.go`. The sealed `Collect` type does not close jet's own free-text doors (a `SELECT` built with `Func("set_config", ...)` switched the tenant inside `WithTenant`). The analyzer bans these identifiers of `github.com/go-jet/jet/v2/postgres` everywhere outside `internal/platform/db`:
  - Raw SQL: `RawStatement`, `Raw`, `RawBool`, `RawInt`, `RawFloat`, `RawString`, `RawBytea`, `RawDate`, `RawTime`, `RawTimez`, `RawTimestamp`, `RawTimestampz`.
  - Free function, operator and token: `Func` (banned outright: no reader needs it yet; a function jet lacks gets a wrapper in `platform/db` with a closed allow-list of names), `CustomExpression`, `BinaryOperator`, `Token`, `Window` (takes a free window name).
  - Free identifiers and inlined text: `NewTable`, `CTE` (free names; the generated tables and `.AS("alias")` cover the readers), `NewEnumValue`, and the arguments `timezone` of `DATE_TRUNC` and of `Timestampz` / `Timez` (inlined, not bound), `Decimal` (inlined literal).
  - Allowed on purpose: `StringColumn`, `IntegerColumn`, `TimestampzColumn`... with `.From(derivedTable)` (identifiers, quoted by jet) and the `*Exp` casts, which only wrap an expression; every value constructor (`String`, `Text`, `Int`, `TimestampzT`...) binds a `$n` parameter.
  - The list comes from a scan of the exports of jet v2.16 `postgres`; rescan it when jet is upgraded.
- `db.WithTenantSwitch` only from `internal/purge`.
- Known gap: SQL can still change the scope inside a transaction (`select set_config('app.tenant_id', ...)`). Static SQL is stopped by the `no-scope-functions` rule of `sqlc vet`; `Options.VerifyScope` re-reads the tenant before `COMMIT` as accident insurance (one extra round trip, off by default).

## Pool and PgBouncer

`db.Open(ctx, db.Config{URL, MaxConns, ExecMode})`. pgx reads its parameters from the URL (`pool_max_conns`, `default_query_exec_mode`, `sslmode`, ...); `Config` overrides them. With none of them set, the exec mode is `QueryExecModeCacheDescribe`: it works behind a transaction-mode pooler whatever its `max_prepared_statements`, and avoids the generic-plan trap of named prepared statements on queries with optional filters.

The pgx default (`cache_statement`) with PgBouncer `max_prepared_statements = 0` fails under load (`prepared statement ... already exists`). Run PgBouncer 1.21+ with `max_prepared_statements = 200` (harmless, and ready for a pool that moves to `cache_statement`; then also `ALTER ROLE ctxflow_app SET plan_cache_mode = force_custom_plan`).

## sqlc

`sqlc.yaml` (in `go/`) has one `sql:` entry per module package, with YAML anchors for the shared settings. Queries live in `internal/<module>/queries.sql`; the output is `*_sqlc.go` in the same package.

- `make sqlc` regenerates and vets; `make sqlc-check` (part of `make check`) fails on a stale output or a vet violation. Neither needs a database.
- Schema source: the goose migrations (`go/migrations`, the baseline and every migration after it), replayed by sqlc in order. No database needed. The drizzle migrations folder does not parse in sqlc.
- `sqlc vet` rule `no-scope-functions`: a query that mentions `set_config`, `current_setting`, `reset all|role`, `set local|session`, `set app.*`, `set role x` or `set session authorization` is rejected.
- sqlc overrides do not reach query parameters (`@x::timestamptz` stays `pgtype.Timestamptz`) and aggregates need a cast in SQL.

## go-jet

For the few readers with several optional filters, sorts and keysets. Jet only builds the text; pgx runs it through `db.Collect` (jet cannot run on a pgx transaction natively). Result structs are flat, with `db:"..."` tags, and the select list aliases each column (`table.Project.ID.AS("id")`).

`make jet CTXFLOW_JET_DSN='postgres://ctxflow:...@host/ctxflow?sslmode=disable'` generates the typed tables and columns of the `public` schema into `jet/` from a live migrated database (sqlc does not need one). It runs with `-skip-model`: result structs are our own. The output is committed; rerun it after a migration. `github.com/lib/pq` stays in `go.mod` as an indirect dependency because jet's `postgres` package imports it. All tables are generated (no `-ignore-tables`).
