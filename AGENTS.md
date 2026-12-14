# Working on ctxflow-core

Instructions for contributors and coding agents. The README describes the product and how to run it; this file describes how `server/` is layered and what is enforced.

## Layers of `server/`

Each domain module (`server/<module>/`) is split by role. The dependency direction is one way:

```
transport  ->  service  ->  repo        (rules are pure; services and transport may call them)
```

| Layer     | Files                                                                                                                                                                                                                                                                                                     | Does                                                                                                                                                     | Must not                                                                                 |
| --------- | --------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- | -------------------------------------------------------------------------------------------------------------------------------------------------------- | ---------------------------------------------------------------------------------------- |
| Transport | `server/orpc/**` (middleware, `procedures/<x>.ts`), `server/http/**` (guards and request helpers), `server/api`, `server/routes`, `server/middleware`, `server/plugins`, `server/tasks`, `server/cli`, `server/ee/test-*.ts`, `server/test-build/**`, `server/error-handler.ts`, `server/spa-renderer.ts` | Speaks the protocol (h3, oRPC): reads the request, checks session and permission, validates input, calls a service, maps the result to the contract DTO. | Import SQL (`drizzle-orm`, `postgres`, `server/db/schema`, `useDb`, `dbOf`, `TenantTx`). |
| Service   | `<x>.service.ts`                                                                                                                                                                                                                                                                                          | A use case: business rules and the unit of work (opens `withTenant` / `withEnvironment`). Throws `DomainError`. Takes plain context objects.             | Import h3, oRPC, the wire contract or SQL; take an `H3Event`.                            |
| Repo      | `<x>.repo.ts`                                                                                                                                                                                                                                                                                             | All I/O of the module, reads and writes. Takes the transaction. The only place with SQL. Turns known constraint violations into `DomainError`.           | Hold business rules; import h3, oRPC, a service or `createError`.                        |
| Rules     | `<x>.rules.ts` (optional)                                                                                                                                                                                                                                                                                 | Pure functions.                                                                                                                                          | Import repos, services, `withTenant`, `server/utils/db`.                                 |

Everything else under `server/` (helpers in `server/utils`, readers, parsers) follows the service restrictions. The data layer is `*.repo.ts`, `server/db/**`, `server/utils/db.ts` and `server/utils/tenant.ts`.

Writes go procedure -> service -> repo. Reads (CQRS-lite) may go procedure -> repo, inside `inEnvironment` or `withTenant`; transport may import repos, never SQL.

**SQL only in `*.repo.ts`.** A service opens a transaction with `withTenant` or `withEnvironment` and gets an opaque `Tx`. Only the data layer turns it into a queryable handle (`dbOf(tx)`).

`server/utils/tenant.ts` holds the transaction helpers:

- `withTenant` and `withEnvironment` open the transaction of a use case and set `app.tenant_id` (and `app.project_id`).
- `nestedTransaction(tx, fn)` runs `fn` in a savepoint of `tx`, with its own opaque handle.
- `inProject(tx, projectId)` sets `app.project_id` inside a repo that needs a project the transaction did not start with.
- `withTenantSwitch` opens one transaction that can enter several tenants with `enter(tenantId)`. It exists only for the account delete, which marks every organization the user is alone in, or none. Only `server/purge/purge.service.ts` may import it (a lint rule enforces it).

`set_config` of `app.tenant_id` and `app.project_id` lives only in `tenant.ts`. The one exception is the span-rebuild CLI session in `trace.repo.ts`, which uses its own client, outside `withTenant`.

Enterprise code (`ee/` folders and `*.ee.*` files) follows the same layers and suffixes (`x.ee.repo.ts` is a repo, `x.ee.service.ts` a service, `server/orpc/procedures/x.ee.ts` transport). Only the test-build routes in `server/ee/` are transport.

## Errors

There is one error class for the domain: `DomainError` (`server/errors.ts`), keyed by a code of the catalogue in `shared/contract/errors.ts`. It has factories (`notFound()`, `conflict()`, `forbidden()`, `limitExceeded(...)`, `domainError(code, ...)`). The code decides the HTTP status; the domain does not know HTTP. When the code has a `data` schema in the catalogue, the data is required and typed.

The error is mapped once, in transport:

- oRPC: a middleware on every procedure (`server/orpc/infra/domain-errors.ts`) turns a `DomainError` into the error the procedure declared with `.errors()`. A code the procedure did not declare is rethrown and ends as a logged 500, so a missing `.errors()` entry shows in the first test.
- h3 routes and the Nitro error handler: `toEnvelope` (`server/orpc/infra/envelope.ts`) builds the response from the catalogue status and code.
- Routes outside the `/api` envelope (`/api/auth/**`, page middleware) turn a `DomainError` into an h3 error with `h3ErrorOf` (`server/http/domain-to-h3.ts`): same status, message and data as `toEnvelope`.

The HTTP guards in `server/http` (`requireSession`, `requirePermission`, `getEntitlements`, `requireFeature`) throw `DomainError` too, so one guard serves both oRPC middleware and h3 routes. Only the transport helpers `rate-limit.ts` and `read-capped-json.ts` throw h3 errors, because only h3 routes use them.

## Entities and DTOs

The DTOs are the oRPC contract (`shared/contract/*.ts`). The domain does not import them.

- Write side: the repo returns a plain entity (for example `typeof project.$inferSelect`); the procedure maps it to the DTO.
- Read side: the repo returns the read model type from `shared/*.ts`.

## Imports are explicit

Nitro auto-imports are off. Import h3, Nitro runtime and server utilities where you use them.

## Example

A procedure, a service and a repo for one use case (names are illustrative):

```ts
// server/orpc/procedures/projects.ts (transport)
create: os.projects.create
  .use(permission({ project: ["create"] }))
  .handler(async ({ input, context }) =>
    toProject(await createProject(context.tenant, input)),
  ),

// server/projects/projects.service.ts (use case)
export async function createProject(ctx: TenantContext, input: NewProject) {
  return withTenant(ctx, async (uow) => {
    if (await projectRepo.countLive(uow, ctx.tenantId) >= LIMIT) {
      throw limitExceeded({ limit: "projects.max", max: LIMIT });
    }
    return projectRepo.insert(uow, ctx.tenantId, input);
  });
}

// server/projects/projects.repo.ts (SQL, and only here)
export async function insert(uow: Tx, tenantId: string, input: NewProject) {
  try {
    const [row] = await dbOf(uow).insert(project).values({ tenantId, ...input }).returning();
    return row;
  } catch (error) {
    if (isUniqueViolation(error)) throw conflict("Project name in use");
    throw error;
  }
}
```

## How it is enforced

- **Opaque `Tx`.** `withTenant` and `withEnvironment` give callbacks a `Tx` with no members. Without `dbOf`, a service cannot run a query.
- **ESLint zones** (`eslint.layers.mjs`, used by `eslint.config.mjs`): transport, data, domain and `*.rules.ts` have the import and syntax restrictions in the table above, and type assertions are banned in domain files (`as const` is allowed). Domain files may not import transport, including `server/cli`, `server/test-build`, `server/ee/test-*.ts`, `server/error-handler.ts` and `server/spa-renderer.ts`. Disabling a layer rule with a comment is an error.
- `pnpm check` runs lint, formatting, the contract and route checks and the type check. CI runs the same.

## Rules for contributors and coding agents

Do not edit the layer rules (`eslint.layers.mjs`, the layer section of `eslint.config.mjs`), the check scripts (`scripts/check-*.ts`, `scripts/quality.ts`) or any `tsconfig` to make code pass. Fix the code. A change to any of these files needs the owner's approval.

The quality baseline (`quality-baseline.json`): never raise a metric and never edit the baseline by hand. Any increase needs the owner's approval.

Also: no `any`, no unchecked cast, no `@ts-ignore`, no new `eslint-disable`.
