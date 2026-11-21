# ctxflow-core

The ctxflow core: ingestion, normalizer, reconciler, analytics, API, control plane and web, in one Nuxt + Vue service (TypeScript) with Drizzle and Postgres.

## Layout

| Path                 | What it is                                               |
| -------------------- | -------------------------------------------------------- |
| `app/`               | Web (Vue)                                                |
| `server/api/`        | HTTP API (Nitro handlers)                                |
| `server/utils/db.ts` | Shared Drizzle client (`useDb()`)                        |
| `server/auth/`       | Better Auth config and magic-link sender                 |
| `server/db/schema/`  | Drizzle schema; migrations go to `server/db/migrations/` |
| `server/routes/v1/`  | OTLP ingestion endpoint (`POST /v1/traces`)              |
| `server/ingest/`     | OTLP decoding, custody guard and semconv validation      |
| `server/ledger/`     | Append-only evidence ledger (the only reader/writer)     |
| `server/normalize/`  | Normalizer: ledger spans to canonical entities           |
| `server/tasks/`      | Nitro scheduled tasks (normalizer sweep)                 |

Core modules (`ingest`, `ledger`, `normalize`, `reconcile`, `analytics`, `control`) are added under `server/` as directories with a pure-function interface, no in-memory state and Postgres as the integration point, so a module can later move to its own process.

## Run locally

Requires Node ≥ 24, pnpm 11 and Docker.

```sh
pnpm install
cp .env.example .env
docker compose up -d --wait postgres   # CTXFLOW_PG_PORT to change the host port
pnpm db:migrate                        # apply migrations (as the owner role)
pnpm dev
curl localhost:3000/api/health         # {"status":"ok","db":"ok"}
```

## Auth

[Better Auth](https://better-auth.com) with the Drizzle adapter (ADR-004): email magic link, Google OAuth and the organization plugin (see Tenancy). Handler at `/api/auth/*`; the session lives in an HttpOnly cookie. A global route middleware sends signed-out users to `/login` and signed-in users away from it.

| Variable                                   | Purpose                                                                                                        |
| ------------------------------------------ | -------------------------------------------------------------------------------------------------------------- |
| `NUXT_DATABASE_URL`                        | Postgres connection of the app, as the `ctxflow_app` role (see Database roles)                                 |
| `DATABASE_MIGRATION_URL`                   | Postgres connection of the owner role, used only by `drizzle-kit` (`pnpm db:generate`, `pnpm db:migrate`)      |
| `BETTER_AUTH_SECRET`                       | Required, 32+ characters, `openssl rand -base64 32` (checked at startup)                                       |
| `BETTER_AUTH_URL`                          | Public base URL of the app, e.g. `http://localhost:3000`                                                       |
| `GOOGLE_CLIENT_ID`, `GOOGLE_CLIENT_SECRET` | Optional. Without both, the Google button is hidden. Redirect URI: `$BETTER_AUTH_URL/api/auth/callback/google` |

No mail provider yet: `sendMagicLink` (`server/auth/send-magic-link.ts`) logs the link to the server console outside production and fails in production. Replace its body to plug a provider in. Magic-link tokens are stored hashed. Server code reads the session with `requireSession(event)`.

Better Auth rate limiting is in memory per process; with more than one replica it needs database storage.

After changing auth plugins, regenerate the schema with `npx @better-auth/cli generate`, then `pnpm db:generate && pnpm db:migrate`.

## Tenancy

Organization (tenant) → project (isolation boundary) → environment (ADR-004). Organizations, members and invitations come from the Better Auth organization plugin; `project` and `environment` are own tables (`server/db/schema/tenancy.ts`). Every row carries `tenant_id` (the organization id); `environment` has a composite FK `(tenant_id, project_id)` so it cannot point at another tenant's project. A new project gets the environments `dev`, `staging` and `prod`. Row-level security on `tenant_id` is described in Row-level security.

Roles are org-level and defined once in `shared/access.ts` (used by the server and the client):

| Role     | Organization   | Members, invitations | Projects                     | Environments                 | API keys (T7)        |
| -------- | -------------- | -------------------- | ---------------------------- | ---------------------------- | -------------------- |
| `owner`  | update, delete | manage               | create, read, update, delete | create, read, update, delete | create, read, revoke |
| `admin`  | update         | manage               | create, read, update, delete | create, read, update, delete | create, read, revoke |
| `member` | -              | -                    | read                         | create, read                 | create, read, revoke |
| `viewer` | -              | -                    | read                         | read                         | read                 |

Any signed-in user can create an organization (at most 10 each). Server routes call `requirePermission(event, { project: ["create"] })` (`server/utils/require-permission.ts`): 401 without session, 409 without active organization, 403 when the user is not a member of it (the active organization is then cleared, so the UI goes to onboarding) or the role lacks the permission. It returns `{ userId, tenantId, role }`: the tenant is the session's active organization, never a value from the client, and the role is read from the membership row of that same tenant, so switching the active organization concurrently cannot mix them. A new session starts in the user's oldest organization.

API: `GET/POST /api/projects`, `GET /api/projects/:id`, `GET/POST /api/projects/:id/environments`; API keys under `/api/projects/:id/environments/:environmentId/api-keys` (see API keys). Screens: `/onboarding` (first organization), `/projects`, `/projects/:id`, `/members` (invite), `/accept-invitation/:id`, and the organization switcher in the sidebar.

Invitations: `sendInvitation` (`server/auth/send-invitation.ts`) logs the link outside production and fails in production, like the magic link. An invited user signs in first (the login keeps `?next`), then accepts.

Not yet: removing members, changing roles, renaming or deleting projects and environments.

### Database roles

Three Postgres roles (ADR-004), same in dev and production (the third, `ctxflow_key_resolver`, is below):

- Owner (`ctxflow`, `DATABASE_MIGRATION_URL`): owns the database and the tables and runs the migrations. `NOSUPERUSER NOBYPASSRLS`, so RLS applies to it too (`FORCE`). Never use it in the app.
- App (`ctxflow_app`, `NUXT_DATABASE_URL`): `NOBYPASSRLS`, not the owner, `SELECT/INSERT/UPDATE/DELETE` on the `public` tables and `USAGE, SELECT` on sequences (also for tables created later, by default privileges), no DDL, no access to the `drizzle` schema. `TEMPORARY` on the database is revoked from `PUBLIC`.

Docker compose starts with the superuser `postgres` only to bootstrap: `docker/initdb/01-roles.sh` (first start of an empty volume) creates both roles with `CTXFLOW_OWNER_PASSWORD` and `CTXFLOW_APP_PASSWORD`. With an existing volume run it by hand. Migration `0002_rls_app_role` creates `ctxflow_app` as `NOLOGIN` when it is missing; no password is stored in a migration. Ops (or initdb) enable it with `ALTER ROLE ctxflow_app LOGIN PASSWORD '...'`, before the app starts.

CI (a GitHub Actions Postgres service has no initdb): as the service superuser, create the owner and the app role like `01-roles.sh` does (`CREATE ROLE ctxflow ... NOSUPERUSER NOBYPASSRLS`, `ALTER DATABASE <db> OWNER TO ctxflow`, `CREATE ROLE ctxflow_app NOLOGIN`, `ALTER ROLE ctxflow_app LOGIN PASSWORD ...`), run `pnpm db:migrate` with `DATABASE_MIGRATION_URL`, and give the tests `NUXT_DATABASE_URL`. Simplest: run `sh docker/initdb/01-roles.sh` with `POSTGRES_USER`, `POSTGRES_DB` and `PGPASSWORD`/`PGHOST` set.

Production: one app role per environment (or `REVOKE CONNECT ON DATABASE <db> FROM PUBLIC` and grant `CONNECT` only to the roles that need it), so a role of another deployment cannot connect.

A third role, `ctxflow_key_resolver` (`NOLOGIN BYPASSRLS`), owns only the function `ctxflow_resolve_api_key` (see API keys). Only a superuser can create a `BYPASSRLS` role, so `01-roles.sh` creates it and grants it to the owner (`GRANT ctxflow_key_resolver TO ctxflow WITH INHERIT FALSE, SET TRUE`); migration `0004_api_key_rls` fails with a clear message when it is missing. On an existing volume or in CI create it by hand with the same two statements. It has `SELECT` on six columns of `api_key` and nothing else.

### Row-level security

`project`, `environment` and `api_key` have `ENABLE` and `FORCE ROW LEVEL SECURITY` with one `tenant_isolation` policy (`USING` and `WITH CHECK`): `tenant_id = app.tenant_id`, plus `project_id = app.project_id` when that setting is present. Ids are `text`. A missing or empty setting gives no rows (fail closed). Better Auth tables are global and have no RLS.

The canonical agent tables (`agent`, `principal`, `conversation`, `turn`, `tool_call`, `context_item`, `environment_signal`, `normalize_cursor`; `server/db/schema/agent.ts`, migrations `0007_agent_model` and `0008_agent_rls`) have `ENABLE` and `FORCE` with one `tenant_project_isolation` policy that requires both `app.tenant_id` and `app.project_id` (open them with `withTenant(ctx, fn, { projectId })`), like the ledger. They are derived data (see Normalization), so the app role may `UPDATE` and `DELETE` them. Every row has `confidence`, `method`, `adapter`, `adapter_version` and `evidence_ids`, the `evidence_event.seq` values (same chain) that justify it. The migration ends with a guard that fails when one of these tables lacks enforced RLS.

The rule: **all access to tenant tables goes through `withTenant(ctx, (tx) => ...)`** (`server/utils/tenant.ts`), with `ctx` from `requirePermission`. It opens a transaction and sets `app.tenant_id` (and `app.project_id` when you pass `{ projectId }`) with `set_config(..., true)`, so the settings end with the transaction. Do not use `useDb()` for tenant tables; it returns no rows. The evidence ledger (see Evidence ledger) is the append-only case. Append-only tables must `REVOKE UPDATE, DELETE, TRUNCATE` from `ctxflow_app` and use separate `FOR SELECT` and `FOR INSERT` policies, not the single `USING`/`WITH CHECK` policy of `0002_rls_app_role.sql`. `withTenant` throws on an empty `tenantId` or `projectId`. RLS is declared in migration SQL, not in the Drizzle schema, so never run `drizzle-kit push`. Every new tenant table needs `tenant_id`, `ENABLE` + `FORCE ROW LEVEL SECURITY` and a policy in its migration (copy `0002_rls_app_role.sql`).

For RLS tests: `docker compose up -d --wait postgres`, `pnpm db:migrate`, then connect with `NUXT_DATABASE_URL` (app role) to check isolation and with `DATABASE_MIGRATION_URL` to seed data.

## API keys

Project API keys authenticate ingestion (ADR-004). Several active keys per environment; `owner`, `admin` and `member` create and revoke, `viewer` reads. Table `api_key` (`tenant_id`, `project_id`, `environment_id` with a composite FK to `environment`), RLS like the other tenant tables.

- Secret: `ctx_<8 hex>_<43 base64url chars>` (256 bits from `crypto.randomBytes`). Only its SHA-256 hex (`hash`, unique) is stored, plus the visible `prefix` (`ctx_` + 8 hex). The secret is returned once, by the create endpoint. A lost key is revoked and replaced.
- API: `GET/POST /api/projects/:projectId/environments/:environmentId/api-keys`, `POST .../api-keys/:keyId/revoke`. Lists never include the hash. UI: per environment on `/projects/:id`.
- Lookup before the tenant is known (ingestion): `resolveApiKey(secret)` in `server/utils/api-key.ts` hashes the secret and calls the SQL function `ctxflow_resolve_api_key(p_hash)` through the app connection. It returns `{ keyId, tenantId, projectId, environmentId }`, or `null` when the secret is malformed, unknown or revoked. The function is `SECURITY DEFINER`, `STABLE`, `search_path = ''` (every reference is schema-qualified), owned by `ctxflow_key_resolver`, `EXECUTE` only for `ctxflow_app`. It matches the unique hash index, so no constant-time comparison is needed. It is read-only: the ingestion route sets `last_used_at` inside `withTenant`, at most once per minute per key.

Mutating requests to `/api/**` (except Better Auth's `/api/auth/**`, which has its own checks) pass `server/middleware/csrf.ts`: the `Origin` (or `Referer`) must equal `BETTER_AUTH_URL` (the request origin when unset), and a request with a body must be `application/json`. Else 403 or 415. Ingestion (`/v1/traces`) authenticates with keys, not cookies, and lives outside `/api/`, so this middleware does not apply to it.

## Ingestion

`POST /v1/traces` (`server/routes/v1/traces.post.ts`, logic in `server/ingest/`) is the OTLP/HTTP trace endpoint. Producers: the ctxflow collector (protobuf, gzip) and the Python SDK.

- Auth: `Authorization: Bearer <project key>` -> `resolveApiKey` -> tenant, project, environment. Missing, malformed, unknown or revoked key: `401` with no detail. `last_used_at` is updated inside `withTenant` after a successful append, at most once per minute, best effort (a failure is logged and does not fail the request).
- Body: `application/x-protobuf` or `application/json` (OTLP JSON mapping: hex ids, int64 as strings or numbers), optionally `Content-Encoding: gzip`. At most 5 MB, also after decompression (`413`). Other content types or encodings: `415`. Malformed body: `400`.
- Limits (`413`): 5 MB body, 20,000 spans, 200,000 span events, 200,000 span links and 200,000 attribute entries per request (counted before any body is built), 16 MB of canonical JSON per append. `AnyValue` nesting is limited to 32 levels (`400`).
- Decoding: protobuf with `protobufjs` 8 and a trimmed copy of opentelemetry-proto **v1.5.0** embedded in `server/ingest/otlp-proto.ts` (same field numbers; upgrade by diffing against a new tag). Both formats become the same typed model, validated with zod (`otlp-schema.ts`); nothing is cast. Timestamps must be in 0..2^64-1, int64 values in the int64 range, strings well-formed UTF-8 without U+0000, JSON `bytesValue` valid base64.
- int64: in the ledger payload an `intValue` is always a decimal string. For the semantic-conventions check the value is turned into a number when it is a safe integer, and kept as a string otherwise (so it fails an `integer` property instead of losing precision).
- Custody guard (`custody.ts`), all or nothing: every attribute (span, events, links, resource, scope) is walked at any depth. Every suffix of the key path of each nested key-value list entry and array item (`a.b.c`, `b.c`, `c`; items are `<i>`), NFKC-normalized and lowercased, is tested with `contentKind`, so a wrapper key cannot hide `input.value`: `drop` rejects the request; a `filter` key must hold a JSON object of allowed keys (`FILTER_ALLOWED_KEYS`) with scalar values. Also rejected (`400`): a duplicate key in any attribute list, a key with a non-ASCII character (this covers format characters `\p{Cf}` and look-alike letters), a `ctxflow.*` key below the top level of an attribute list, a non-empty status message and invalid span, parent or link ids.
- Custody scope: the guard covers attribute keys and values. Event, span and scope names and `traceState` are free text and are not checked (known gap, out of scope here).
- Semantic conventions: the attributes of the span, its events and links, the resource and the scope are validated with `ATTRIBUTES_SCHEMA` (Ajv 2020, compiled once). An unknown `ctxflow.*` key is refused; the custody keys `ctxflow.custody.hmac.<key>` and `ctxflow.custody.len.<key>` are accepted by the schema.
- A rejection answers `400` with an OTLP `google.rpc.Status` body in the request format (`{"code":3,"message":...}`); the message names the key, never a value. Nothing is written.
- Response: `200` with an `ExportTraceServiceResponse` (protobuf or JSON as requested), `partial_success` empty. A request is never partially accepted.
- Failures that are not the client's (database down, ...) answer `503` with `Retry-After: 5` and a `google.rpc.Status` with code `UNAVAILABLE` (14), which OTLP exporters retry. The log line holds only the error name and code, never the query or its parameters (they would hold span payloads).
- A span sent twice is stored twice (the ledger records receipts; deduplication belongs to the normalizer).

Try it: `curl -H "Authorization: Bearer $KEY" -H 'content-type: application/json' -d @spans.json localhost:3000/v1/traces`.

## Evidence ledger

`server/ledger/` is the only module that reads or writes evidence (ADR-007: a mass store can replace Postgres behind `appendSpans` and `verifyChain`). Tables `evidence_event` and `evidence_chain_head` (migrations `0005_evidence_ledger`, `0006_ledger_rls`).

- Chain: (tenant, project, environment). Each event has `seq` (gapless from 1 per chain), `kind`, `received_at` (set by the app), `event_time` (span start), `trace_id`, `span_id`, `content_hash`, `payload` (jsonb), `hash` and `prev_hash` (null for `seq` 1). Unique index on (tenant, project, environment, `seq`); the row id is an identity column.
- Kinds: `span`, `resource` and `scope`. The resource and scope of a request are stored once per distinct content in a chain (`content_hash` = SHA-256 of the canonical payload, unique per chain for those kinds, looked up before inserting); a `span` payload is `{resource_hash, scope_hash, span}` and references them. A request with 3,000 spans that share a 1 MB resource stores that resource once. `payload.span` keeps attributes as OTLP JSON values (`[{key, value: {stringValue | intValue | doubleValue | boolValue | bytesValue | arrayValue | kvlistValue}}]`, int64 as decimal strings), so the span can be exported again with its types.
- Hash: `hash = hex(sha256(utf8(prev_hash) || utf8(canonical_json(envelope))))`, with `prev_hash` the 64 hex characters of the previous event, or the empty string for the first one, and `envelope = {v: 1, tenant, project, environment, seq, kind, receivedAt, payload}` (`receivedAt` as `Date.toISOString()`; keys are `environment`, `kind`, `payload`, `project`, `receivedAt`, `seq`, `tenant`, `v` in canonical order). `canonical_json` (`server/ledger/canonical.ts`) is RFC 8785 for our values: object keys sorted by UTF-16 code units, no whitespace, `JSON.stringify` strings and numbers. int64 values are strings in the payload, so a `jsonb` round trip gives the same text.
- Serialization: `appendSpans(ctx, batch)` serializes and hashes every payload first (and refuses a batch over 16 MB of canonical JSON), then runs in one `withTenant` transaction: it creates the chain head row if missing, locks it with `SELECT ... FOR UPDATE`, skips resources and scopes the chain already holds, assigns `seq`, time and chain hashes, inserts, and bumps the head. Concurrent appends to one chain queue on that lock; other chains do not wait. A failure appends nothing.
- Append-only: `ctxflow_app` has only `SELECT` and `INSERT` on `evidence_event` (`UPDATE`, `DELETE`, `TRUNCATE` are revoked explicitly). The table has `SELECT` and `INSERT` policies and none for `UPDATE` or `DELETE`, so with `FORCE` not even the owner role can change or delete rows. The head table needs `UPDATE` for the app role (policies for select, insert and update; no delete), and a trigger only lets the head start at seq 0 and move forward to the seq and hash of the last event, so the app role cannot reset it. The foreign key to `environment` has no cascade: an environment with evidence cannot be deleted. What the owner role can still do (`TRUNCATE`, DDL, dropping a trigger) is outside this layer: the sealing milestone (M17) covers it.
- RLS: the policies require both `app.tenant_id` and `app.project_id` (open a chain with `withTenant(ctx, fn, { projectId })`); with either missing, no row is visible.
- Verify: `verifyChain(ctx)` reads the chain in one read-only `REPEATABLE READ` snapshot (`withTenant(..., { snapshot: true })`), so concurrent appends never look like a mismatch, and recomputes it: gapless `seq`, `prev_hash` links, every `hash` over the envelope (so `kind` and `received_at` are bound), `content_hash`, the columns derived from the payload (`trace_id`, `span_id`, `event_time`), that each span references a resource and a scope stored earlier, and the head. It returns `{ ok: true, length, headHash }` or `{ ok: false, seq, reason }`.

Setup for the RLS and ingestion tests: `docker compose up -d --wait postgres`, `pnpm db:migrate`, seed as the owner role (the owner is subject to RLS too: run `select set_config('app.tenant_id', ...)` first, one transaction per tenant), create a key with `generateApiKey()` (store `hash` and `prefix` in `api_key`), start the app with `NUXT_DATABASE_URL` as `ctxflow_app` and call `POST /v1/traces`. Check isolation and the `permission denied` on `UPDATE`/`DELETE` by connecting as `ctxflow_app`.

Run them with `pnpm test:integration` (Docker needed): it starts the compose postgres as project `ctxflow-it` on port 55987, migrates as the owner, builds the app once and starts `.output/server/index.mjs` for the ingestion test and removes the container and volume at the end. With `CTXFLOW_IT_ADMIN_URL`, `CTXFLOW_IT_OWNER_URL` and `CTXFLOW_IT_APP_URL` set (as in CI) it uses that already bootstrapped database instead.

## Normalization

`server/normalize/` turns the ledger into the canonical agent model (M06; P6: the entities are a function of the ledger, never the source of truth). Entities of a chain are rebuilt from its evidence, so running the normalizer again changes nothing.

- Flow: `normalizeChain(chain)` locks the chain's `normalize_cursor` row (`FOR UPDATE`; the hook and the sweep never overlap), reads up to 500 ledger events after `last_seq` in `seq` order, takes the traces touched by the batch and rebuilds each one from **all** its spans up to the end of the batch (a trace that straddles two batches, or whose root span arrives last, gives the same result), resolves each span's resource and scope by hash inside the chain, runs the adapters, merges per trace (`dedup.ts`), upserts the entities, records `environment_signal` and moves the cursor. One transaction per batch, inside `withTenant` with the project. Resource and scope events are consumed too, so the cursor reaches the chain head.
- Adapters (`types.ts`, `registry.ts`, `adapters/`): pure functions `normalize(input) -> Entities`, input = one span event plus its resource and scope. Drafts refer to each other by natural key (conversation key, trace id, span id), never by database id. The registry detects the dialect from the span attribute names (`openinference.span.kind` -> openinference, `gen_ai.*` -> otel-genai, `ctxflow.*` -> ctxflow; a span can match several) and the convention version from the scope or resource `schemaUrl`, and selects the adapters that support that version. Each draft carries its provenance (`confidence`, `method`, `adapter`, `adapter_version`, evidence seqs). A throwing adapter is logged (name, version, event seq, error name; never payload) and its span is skipped. Bump `adapter.version` when its output changes. `adapters/probe.ts` is a placeholder that proves the loop (agent from `ctxflow.agent.id`, root span to a turn, S1); T3-T5 replace it.
- Natural keys: agent (environment, `service_name`), principal (environment, `user_ref`), conversation (environment, `conversation_key`), turn (environment, `trace_id`, `root_span_id`), tool_call (`turn_id`, `span_ref`), context_item (`tool_call_id`, `rank`), environment_signal (environment, `signal`). A row is rewritten only when a value changes (`IS DISTINCT FROM`). Per-trace rows (turn, tool call, context item) replace their evidence and stale ones are deleted on rebuild; aggregate rows (agent, principal, conversation, signal) keep the evidence of their first sighting, and conversation and signal times are min/max. `turn.seq` is the order of the turn in its conversation by start time.
- `dedup.ts` is the `dedup` stage: today an identity merge by natural key plus "one turn per trace: the earliest root agent span". T6 fills it in (two dialects on one operation).
- Triggers: `requestNormalize(chain)` is called by `POST /v1/traces` after a successful append and is not awaited (a failure is logged with error name and code only). The Nitro task `normalize:sweep` (`server/tasks/normalize/sweep.ts`, every minute, `nitro.scheduledTasks`) normalizes every chain whose head is ahead of its cursor. It walks organization, project and chain heads through `withTenant`, so it needs no role that bypasses RLS; fine for an MVP, revisit when there are thousands of tenants.
- Reprocess a chain after fixing an adapter: set its `normalize_cursor.last_seq` to 0; the sweep rebuilds it.

## UI

Brand: aqua flow on obsidian, Space Grotesk + JetBrains Mono (served by `@nuxt/fonts`), dark by default (`@nuxtjs/color-mode`). Use tokens (`bg-primary`, `text-muted-foreground`, `border-border`, `bg-success`…), never literal colors. Keep the gradient (`.text-gradient-brand`) and glow (`.shadow-glow`) for the logo, hero headline and primary CTA.

Add a component with `npx shadcn-vue@latest add <name>`, then align it with `/ui-kit`.

## Semantic conventions

Attribute names and the content-key lists come from `ctxflow-edge` (private repo, needs `gh` logged in). Never edit `server/semconv/*` by hand; copy a new version with:

```sh
pnpm semconv:sync <tag|branch|sha>   # writes server/semconv/{generated.ts,attributes.schema.json,content-keys.json,VERSION}
```

Import from `server/semconv` (`index.ts`): `SEMCONV_VERSION`, `isContentKey`, `contentKind`, `DIALECTS`, the filter allow-lists and `ATTRIBUTES_SCHEMA`. Code uses the TS data; `content-keys.json` is kept for parity and tools. `VERSION` records the ref and commit SHA that were copied.

## Gates

```sh
pnpm check   # eslint (0 warnings) + prettier --check + nuxt typecheck (vue-tsc, strict)
pnpm format  # fix formatting
```

CI runs the same gates on every push to `main` and on every pull request.

TypeScript is pinned to 6.x (`pnpm-workspace.yaml` override) because typescript-eslint does not support TypeScript 7 yet.
