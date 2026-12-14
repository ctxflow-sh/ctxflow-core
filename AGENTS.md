# Working on ctxflow-core

Instructions for contributors and coding agents. The README describes the product and how to run it; this file describes how `server/` is layered and what is enforced.

## Layers of `server/`

Each domain module (`server/<module>/`) is split by role. The dependency direction is one way:

```
transport  ->  service  ->  repo        (rules are pure; services and transport may call them)
```

| Layer     | Files                                                                                                                                                                                                                                                      | Does                                                                                                                                                     | Must not                                                                                 |
| --------- | ---------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- | -------------------------------------------------------------------------------------------------------------------------------------------------------- | ---------------------------------------------------------------------------------------- |
| Transport | `server/orpc/**` (middleware, `procedures/<x>.ts`), `server/api`, `server/routes`, `server/middleware`, `server/plugins`, `server/tasks`, `server/cli`, `server/ee/test-*.ts`, `server/test-build/**`, `server/error-handler.ts`, `server/spa-renderer.ts` | Speaks the protocol (h3, oRPC): reads the request, checks session and permission, validates input, calls a service, maps the result to the contract DTO. | Import SQL (`drizzle-orm`, `postgres`, `server/db/schema`, `useDb`, `dbOf`, `TenantTx`). |
| Service   | `<x>.service.ts`                                                                                                                                                                                                                                           | A use case: business rules and the unit of work (opens `withTenant` / `withEnvironment`). Throws `DomainError`. Takes plain context objects.             | Import h3, oRPC, the wire contract or SQL; take an `H3Event`.                            |
| Repo      | `<x>.repo.ts`                                                                                                                                                                                                                                              | All I/O of the module, reads and writes. Takes the transaction. The only place with SQL. Turns known constraint violations into `DomainError`.           | Hold business rules; import h3, oRPC, a service or `createError`.                        |
| Rules     | `<x>.rules.ts` (optional)                                                                                                                                                                                                                                  | Pure functions.                                                                                                                                          | Import repos, services, `withTenant`, `server/utils/db`.                                 |

Everything else under `server/` (helpers in `server/utils`, readers, parsers) follows the service restrictions. The data layer is `*.repo.ts`, `server/db/**`, `server/utils/db.ts` and `server/utils/tenant.ts`.

Writes go procedure -> service -> repo. Reads (CQRS-lite) may go procedure -> repo, inside `inEnvironment` or `withTenant`; transport may import repos, never SQL.

**SQL only in `*.repo.ts`.** A service opens a transaction with `withTenant` or `withEnvironment` and gets an opaque `Tx`. Only the data layer turns it into a queryable handle (`dbOf(tx)`).

Exception: `withTenantSwitch` (`server/utils/tenant.ts`) opens one transaction that can enter several tenants with `enter(tenantId)`. It exists only for the account delete, which marks every organization the user is alone in, or none. Do not use it for anything else; `set_config` of the tenant lives only in `tenant.ts`.

Enterprise code (`ee/` folders and `*.ee.*` files) follows the same layers and suffixes (`x.ee.repo.ts` is a repo, `x.ee.service.ts` a service, `server/orpc/procedures/x.ee.ts` transport). Only the test-build routes in `server/ee/` are transport.

## Errors

There is one error class for the domain: `DomainError` (`server/errors.ts`), keyed by a code of the catalogue in `shared/contract/errors.ts`. It has factories (`notFound()`, `conflict()`, `forbidden()`, `limitExceeded(...)`, `domainError(code, ...)`). The code decides the HTTP status; the domain does not know HTTP. When the code has a `data` schema in the catalogue, the data is required and typed.

The error is mapped once, in transport:

- oRPC: a middleware on every procedure (`server/orpc/infra/domain-errors.ts`) turns a `DomainError` into the error the procedure declared with `.errors()`. A code the procedure did not declare is rethrown and ends as a logged 500, so a missing `.errors()` entry shows in the first test.
- h3 routes and the Nitro error handler: `toEnvelope` (`server/orpc/infra/envelope.ts`) builds the response from the catalogue status and code.

`viaH3` (`server/orpc/h3-bridge.ts`) is a transition bridge for helpers that still throw h3 `createError`. Do not use it in new code.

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
- **ESLint zones** (`eslint.layers.mjs`, used by `eslint.config.mjs`): transport, data, domain and `*.rules.ts` have the import and syntax restrictions in the table above, and type assertions are banned in domain files (`as const` is allowed). Disabling a layer rule with a comment is an error.
- **Legacy list** (`scripts/layers-legacy.json`): files not migrated yet are exempt from the layer rules. The list can only shrink. `pnpm check:layers` fails when an entry does not exist or when the file already passes every rule without the exemption (remove it from the list). The size of the list is a metric of `quality-baseline.json`, so it cannot grow.
- `pnpm check` runs lint, formatting, the contract and route checks, `check:layers` and the type check. CI runs the same.

When you touch a file of the legacy list, move it toward the layers and remove it from the list when it passes. New domain code must not call helpers of legacy files that do SQL or throw h3 errors.

## Rules for contributors and coding agents

Do not edit the layer rules (`eslint.layers.mjs`, `eslint.layers.config.mjs`), `scripts/check-layers.ts` or any `tsconfig` to make code pass. Fix the code. A change to any of these files needs the owner's approval.

The legacy list (`scripts/layers-legacy.json`) and the quality baseline (`quality-baseline.json`):

- When you remove entries from the list, run `pnpm quality:update`: it lowers `layers/legacyFiles` (the CI check fails while the baseline is higher than the real count).
- Never raise `layers/legacyFiles` or any other metric, never edit the baseline by hand, and never add an entry to the list. Any increase needs the owner's approval.

Also: no `any`, no unchecked cast, no `@ts-ignore`, no new `eslint-disable`.
