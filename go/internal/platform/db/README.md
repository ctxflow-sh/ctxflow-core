# platform/db

The data layer entry point: the pgx pool and the transactions of the use cases. Port of `server/utils/tenant.ts` and `server/utils/db.ts`.

## Entry points

| Call | Use | TS equivalent |
| --- | --- | --- |
| `WithTenant(ctx, pool, tenantID, Options{ProjectID, Snapshot, VerifyScope}, fn)` | every use case on tenant tables; `fn(ctx, TenantTx)` | `withTenant` |
| `WithEnvironment(ctx, pool, Caller, environmentID, EnvironmentOptions{Snapshot}, fn)` | a read of one environment: finds its project, sets `app.project_id`, `domainerr` NOT_FOUND when the tenant (or the project the caller is limited to) has no such environment | `withEnvironment` |
| `tx.Savepoint(ctx, fn)` | nested transaction with its own handle; an error rolls back to the savepoint only | `nestedTransaction` |
| `tx.InProject(ctx, projectID)` | sets `app.project_id` in a transaction that started without it | `inProject` |
| `tx.SetLocal(ctx, db.StatementTimeout(d), db.NestedLoops(false), db.JIT(false), db.WorkMem(64))` | planner settings, a closed set; `Setting.Reset()` puts one back to its default | `set local ...` of the readers |
| `WithoutTenant(ctx, pool, snapshot, fn)` / `pool.Unscoped()` | tables without row-level security (instance, licensing schema, sessions, job tables) and calls to `SECURITY DEFINER` functions. One transaction, or one autocommit statement | `useDb()` outside `withTenant` |
| `WithTenantSwitch(ctx, pool, fn)` | one transaction that `enter(tenantID)`s several tenants; only the account delete may use it | `withTenantSwitch` |

`fn` returning nil commits; an error or a panic rolls back (with a context that survives a cancelled request). The handle (`TenantTx`, `Unscoped`) has no query methods and stops working when `fn` returns (`ErrClosed`). `set_config(..., true)` is transaction-local, so nothing leaks to the next client of a pooled connection.

A tenant table read through `Unscoped` shows no rows and refuses writes: the policies see no `app.tenant_id`.

## Running SQL

Only repo files and sqlc output run SQL, through `db.Q(tx)` (static SQL, sqlc) or `db.Collect[T](ctx, tx, stmt)` / `db.CollectOne[T]` (dynamic SQL built with go-jet; `Statement` is anything with `Sql() (string, []any)`, never a string).

```go
// internal/<module>/repo.go
func list(ctx context.Context, tx db.TenantTx, tenantID string) ([]Project, error) {
	return New(db.Q(tx)).ListProjects(ctx, ListProjectsParams{TenantID: tenantID})
}
```

`db.Q` returns an unexported wrapper that implements only `Queryer` (the `DBTX` of sqlc's pgx/v5 output): a type assertion to `pgx.Tx` fails and `Rows.Conn()` is nil.

Rules for the layer analyzer (a later piece of work; today review enforces them):

- `db.Q` and `db.Collect*` only from `repo*.go` and `*_sqlc.go`; the methods of `db.Queryer` only from `*_sqlc.go`.
- The `internal/platform/db/jet` package only from `repo*.go`. Jet's `Raw*` functions and `RawStatement` are banned everywhere: they are a string-SQL door.
- `unsafe` and `reflect` banned outside `db`.
- `db.WithTenantSwitch` only from `internal/purge`.
- Known gap: SQL can still change the tenant (`select set_config('app.tenant_id', ...)`). Static SQL is stopped by the `no-scope-functions` rule of `sqlc vet`; `Options.VerifyScope` re-reads the setting before `COMMIT` as accident insurance (one extra round trip, off by default).

## Pool and PgBouncer

`db.Open(ctx, db.Config{URL, MaxConns, ExecMode})`. pgx reads its parameters from the URL (`pool_max_conns`, `default_query_exec_mode`, `sslmode`, ...); `Config` overrides them. With none of them set, the exec mode is `QueryExecModeCacheDescribe`: it works behind a transaction-mode pooler whatever its `max_prepared_statements`, and avoids the generic-plan trap of named prepared statements on queries with optional filters.

The pgx default (`cache_statement`) with PgBouncer `max_prepared_statements = 0` fails under load (`prepared statement ... already exists`). Run PgBouncer 1.21+ with `max_prepared_statements = 200` (harmless, and ready for a pool that moves to `cache_statement`; then also `ALTER ROLE ctxflow_app SET plan_cache_mode = force_custom_plan`).

## sqlc

`sqlc.yaml` (in `go/`) has one `sql:` entry per module package, with YAML anchors for the shared settings. Queries live in `internal/<module>/queries.sql`; the output is `*_sqlc.go` in the same package.

- `make sqlc` regenerates and vets; `make sqlc-check` (part of `make check`) fails on a stale output or a vet violation. Neither needs a database.
- Schema source: `schema.sql` in this directory, a `pg_dump --schema-only` of a migrated database. `make schema CTXFLOW_SCHEMA_URL=postgres://ctxflow:...@host/ctxflow` rewrites it (pg_dump of the server version or newer). The drizzle migrations folder does not parse in sqlc (early views and function bodies refer to objects that later migrations drop). The goose baseline (`go/migrations/00001_baseline.sql`) parses and generates identical code: once it is merged, point `schema:` at it and delete `schema.sql` and the `schema` target.
- `sqlc vet` rule `no-scope-functions`: a query that mentions `set_config`, `current_setting`, `reset all|role`, `set local|session`, `set app.*`, `set role x` or `set session authorization` is rejected.
- sqlc overrides do not reach query parameters (`@x::timestamptz` stays `pgtype.Timestamptz`) and aggregates need a cast in SQL.

## go-jet

For the few readers with several optional filters, sorts and keysets. Jet only builds the text; pgx runs it through `db.Collect` (jet cannot run on a pgx transaction natively). Result structs are flat, with `db:"..."` tags, and the select list aliases each column (`table.Project.ID.AS("id")`).

`make jet CTXFLOW_JET_DSN='postgres://ctxflow:...@host/ctxflow?sslmode=disable'` generates the typed tables and columns of the `public` schema into `jet/` from a live migrated database (sqlc does not need one). The output is committed; rerun it after a migration. The generated models of `text[]` columns import `github.com/lib/pq`; nothing else uses it.
