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

Four Postgres roles (ADR-004), same in dev and production (the last two, `ctxflow_key_resolver` and `ctxflow_chain_scanner`, are below):

- Owner (`ctxflow`, `DATABASE_MIGRATION_URL`): owns the database and the tables and runs the migrations. `NOSUPERUSER NOBYPASSRLS`, so RLS applies to it too (`FORCE`). Never use it in the app.
- App (`ctxflow_app`, `NUXT_DATABASE_URL`): `NOBYPASSRLS`, not the owner, `SELECT/INSERT/UPDATE/DELETE` on the `public` tables and `USAGE, SELECT` on sequences (also for tables created later, by default privileges), no DDL, no access to the `drizzle` schema. `TEMPORARY` on the database is revoked from `PUBLIC`.

Docker compose starts with the superuser `postgres` only to bootstrap: `docker/initdb/01-roles.sh` (first start of an empty volume) creates both roles with `CTXFLOW_OWNER_PASSWORD` and `CTXFLOW_APP_PASSWORD`. With an existing volume run it by hand. Migration `0002_rls_app_role` creates `ctxflow_app` as `NOLOGIN` when it is missing; no password is stored in a migration. Ops (or initdb) enable it with `ALTER ROLE ctxflow_app LOGIN PASSWORD '...'`, before the app starts.

CI (a GitHub Actions Postgres service has no initdb): as the service superuser, create the owner and the app role like `01-roles.sh` does (`CREATE ROLE ctxflow ... NOSUPERUSER NOBYPASSRLS`, `ALTER DATABASE <db> OWNER TO ctxflow`, `CREATE ROLE ctxflow_app NOLOGIN`, `ALTER ROLE ctxflow_app LOGIN PASSWORD ...`), run `pnpm db:migrate` with `DATABASE_MIGRATION_URL`, and give the tests `NUXT_DATABASE_URL`. Simplest: run `sh docker/initdb/01-roles.sh` with `POSTGRES_USER`, `POSTGRES_DB` and `PGPASSWORD`/`PGHOST` set.

Production: one app role per environment (or `REVOKE CONNECT ON DATABASE <db> FROM PUBLIC` and grant `CONNECT` only to the roles that need it), so a role of another deployment cannot connect.

A third role, `ctxflow_key_resolver` (`NOLOGIN BYPASSRLS`), owns only the function `ctxflow_resolve_api_key` (see API keys). Only a superuser can create a `BYPASSRLS` role, so `01-roles.sh` creates it and grants it to the owner (`GRANT ctxflow_key_resolver TO ctxflow WITH INHERIT FALSE, SET TRUE`); migration `0004_api_key_rls` fails with a clear message when it is missing. On an existing volume or in CI create it by hand with the same two statements. It has `SELECT` on six columns of `api_key` and nothing else.

The fourth, `ctxflow_chain_scanner` (`NOLOGIN BYPASSRLS`), owns only `ctxflow_pending_chains(limit)` and `ctxflow_blocked_chains(limit)` (migration `0010_chain_scanner`, used by the normalizer sweep and by operators). The first returns the keys (`tenant_id`, `project_id`, `environment_id`) of the chains whose ledger head is ahead of their normalizer cursor and whose retry time has come, the least recently served first, never content. The second returns the chains with failures or skipped events (see Normalization). The role has `SELECT` on a few columns of `evidence_chain_head`, `normalize_cursor` and `normalize_skipped`. `01-roles.sh` creates it and grants it to the owner like the key resolver; migration 0010 fails with a clear message when it is missing. **Function ACLs:** a `SECURITY DEFINER` function is executable by `PUBLIC` unless revoked, and `ALTER FUNCTION ... OWNER` makes later `REVOKE`/`GRANT` run as a role that no longer owns it (PostgreSQL only warns, `no privileges could be revoked`). So a migration revokes `PUBLIC` and grants `EXECUTE` to `ctxflow_app` **before** it changes the owner, and ends with a guard that fails when `has_function_privilege('public', fn, 'EXECUTE')` is true for any `SECURITY DEFINER` function of `public`. `0004_api_key_rls` (already applied in some databases) did it in the wrong order; `0011_resolver_acl` fixes the ACL of `ctxflow_resolve_api_key` by switching to its owner (`SET LOCAL ROLE ctxflow_key_resolver`, allowed by the `SET TRUE` membership) and runs the guard. Running 0004 on a fresh database still prints the two warnings; they are harmless because 0011 follows. On an existing volume or in CI (`sh docker/initdb/01-roles.sh` already covers it) create it by hand: `CREATE ROLE ctxflow_chain_scanner NOLOGIN BYPASSRLS NOSUPERUSER NOCREATEDB NOCREATEROLE; GRANT ctxflow_chain_scanner TO ctxflow WITH INHERIT FALSE, SET TRUE;`.

### Row-level security

`project`, `environment` and `api_key` have `ENABLE` and `FORCE ROW LEVEL SECURITY` with one `tenant_isolation` policy (`USING` and `WITH CHECK`): `tenant_id = app.tenant_id`, plus `project_id = app.project_id` when that setting is present. Ids are `text`. A missing or empty setting gives no rows (fail closed). Better Auth tables are global and have no RLS.

The canonical agent tables (`agent`, `principal`, `conversation`, `turn`, `tool_call`, `context_item`, `environment_signal`, `evidence_link`, `normalize_cursor`, `normalize_skipped`; `server/db/schema/agent.ts`, migrations `0007_agent_model`, `0008_agent_rls`; `0009_evidence_trace_index`, `0010_chain_scanner` and `0011_resolver_acl` support the normalizer) have `ENABLE` and `FORCE` with one `tenant_project_isolation` policy that requires both `app.tenant_id` and `app.project_id` (open them with `withTenant(ctx, fn, { projectId })`), like the ledger. They are derived data (see Normalization), so the app role may `UPDATE` and `DELETE` them. Every entity row has `confidence`, `method`, `adapter`, `adapter_version` and its evidence, as `evidence_event.seq` values of the same chain: per-trace rows (`turn`, `tool_call`, `context_item`) hold the list in `evidence_ids`; aggregate rows (`agent`, `principal`, `conversation`, `environment_signal`) hold `first_seq`, `last_seq` and `evidence_count`, and the full list is in `evidence_link` (`entity_kind`, `entity_id`, `seq`; insert only for the normalizer; "why does the core say this?"). Like the ledger, the canonical tables have a `NO ACTION` foreign key to `environment`: **deleting an environment that has canonical rows fails**, and so does one with evidence, until the rows are reset and the ledger allows it. Child rows point at their parents with composite foreign keys `(tenant_id, project_id, environment_id, <id>)` (tool_call to turn, context_item to tool_call, turn to conversation and agent, conversation to agent and principal), so a row cannot reference another chain's row; there is no `SET NULL` action, the normalizer clears references itself. The RLS migration ends with a guard that fails when one of these tables lacks enforced RLS.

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

**Dev databases:** migrations 0007-0010 of this branch were regenerated. A dev database migrated with an earlier version of the branch needs `docker compose down -v` and a new `up` (volumes are recreated and migrations run again).

`server/normalize/` turns the ledger into the canonical agent model (M06; P6: the entities are a function of the ledger, never the source of truth). Entities of a chain are rebuilt from its evidence, so running the normalizer again changes nothing, and the rows (including `evidence_ids`, `first_seq`, `last_seq`, `evidence_count` and `evidence_link`) are the same whether the chain was normalized in one batch or in many.

- Flow: `normalizeChain(chain)` locks the chain's `normalize_cursor` row (`FOR UPDATE SKIP LOCKED`: a second normalizer of the same chain, on this or another replica, returns at once instead of queueing), reads up to 500 ledger events after `last_seq` in `seq` order (at most 20 batches per call; then it returns `more: true` and the hook or sweep requeues the chain behind the others, so a hot chain cannot hold a concurrency slot forever), takes the traces touched by the batch and rebuilds each one from **all** its spans up to the end of the batch (a trace that straddles two batches, or whose root span arrives last, gives the same result), resolves each span's resource and scope by hash inside the chain, runs the adapters, merges per trace (`dedup.ts`), upserts the entities, records `environment_signal` and moves the cursor. One transaction per batch, inside `withTenant` with the project. Resource and scope events are consumed too, so the cursor reaches the chain head. Only the fields adapters read are loaded from the ledger (the span without its `events` array, distinct resource and scope payloads by hash); an adapter that needs span events must extend `loadSpans`.
- Adapters (`types.ts`, `registry.ts`, `adapters/`): pure functions `normalize(input) -> Entities`, input = one span event plus its resource and scope. Drafts refer to each other by natural key (conversation key, trace id, span id), never by database id. The registry detects the dialect from the span attribute names (`openinference.span.kind` -> openinference, `gen_ai.*` -> otel-genai, `ctxflow.*` or a ctxflow span name -> ctxflow; a span can match several) and the convention version from the scope or resource `schemaUrl`, and selects the adapters that support that version. Each draft carries its provenance (`confidence`, `method`, `adapter`, `adapter_version`, evidence seqs). `context_item.declared_c1` is typed with the C1 keys of `server/semconv` (`DeclaredC1`, `pickC1`). Bump `adapter.version` when its output changes (then run the reset below). - Adapters (`types.ts`, `registry.ts`, `adapters/`): pure functions `normalize(input) -> Entities`, input = one span event plus its resource and scope. Drafts refer to each other by natural key (conversation key, trace id, span id), never by database id. The registry detects the dialect from the span attribute names (`openinference.span.kind` -> openinference, `gen_ai.*` -> otel-genai, `ctxflow.*` or a ctxflow span name -> ctxflow; a span can match several) and the convention version from the scope or resource `schemaUrl`, and selects the adapters that support that version. Each draft carries its provenance (`confidence`, `method`, `adapter`, `adapter_version`, evidence seqs). `context_item.declared_c1` is typed with the C1 keys of `server/semconv` (`DeclaredC1`, `pickC1`). Bump `adapter.version` when its output changes (then run the reset below). `adapters/ctxflow.ts` (T3, version 2) reads what `ctxflow-otel` emits and the spike's spans with the prefix translated. Everything it reads is `declared` (method `attribute`, or `span-name` for turns and for tool calls named by their span) and its signals are `observed`. Empty strings count as absent for every key (fallback chains run over non-empty values); shared bounds live in `server/normalize/values.ts` (`docIndex`, `tokenCount`, `nonEmpty`, `SHA256_HEX`, `stringifyScalars`) and every adapter should use them:

  | Span / attribute                                                                                                                                              | Entity field                                                                                                                                                                                                                                                                                                                 |
  | ------------------------------------------------------------------------------------------------------------------------------------------------------------- | ---------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
  | `ctxflow.agent.id`, else `service.name` of an `agent.turn` or `agent.tool_call` span; `ctxflow.agent.backend`                                                 | `agent.service_name`, `agent.runtime` (`ctxflow.usage` spans never name the agent: the evaluator may run elsewhere)                                                                                                                                                                                                          |
  | `user.id`                                                                                                                                                     | `principal.user_ref`                                                                                                                                                                                                                                                                                                         |
  | `gen_ai.conversation.id`, else `session.id`                                                                                                                   | `conversation.conversation_key`, plus the agent and principal of the span (T6 derives the conversation's agent from the root turn)                                                                                                                                                                                           |
  | `agent.turn` (+ `gen_ai.usage.{input,output}_tokens` as safe integers >= 0, span status, times)                                                               | `turn`                                                                                                                                                                                                                                                                                                                       |
  | `agent.tool_call` (`ctxflow.tool.status`)                                                                                                                     | `tool_call`, side client                                                                                                                                                                                                                                                                                                     |
  | `mcp.tool {name}` (`ctxflow.action.status`)                                                                                                                   | `tool_call`, side server                                                                                                                                                                                                                                                                                                     |
  | `tool.{name}` or a span with `ctxflow.action.*`                                                                                                               | `tool_call`; side from the span kind (SERVER server, CLIENT client); INTERNAL is server only with `ctxflow.action.*`, else client. Name from `tool.name` (method `attribute`), else the span name                                                                                                                            |
  | `retrieval` span (matched only when it has `retrieval.documents.*` keys), or any span with those keys: `retrieval.documents.{i}.document.{id,score,metadata}` | `context_item` of the span's parent tool call (of the span itself when it is a tool call): `rank` = i (0-based, a canonical integer below 10 000; other keys are ignored), `kind` chunk, `item_ref` (non-empty id), `score`, `declared_c1` (`pickC1` over the scalar members of the metadata, JSON string or key-value list) |
  | `ctxflow.custody.hmac.retrieval.documents.{i}.document.content` (64 lowercase hex)                                                                            | `context_item.content_hash`                                                                                                                                                                                                                                                                                                  |
  | `agent.turn` (by name) / identity / tool / scored item / non-empty metadata of an item / content hash / `ctxflow.usage` (by name or key)                      | S1 / S2 / S3 / S4 / S5 / S6 / S7                                                                                                                                                                                                                                                                                             |

  No `pair_id` is set (the adapter sees one span): T6 pairs client and server tool calls over the trace. The registry routes a span here when it has a `ctxflow.*` attribute or one of the span names `agent.turn`, `agent.tool_call`, `ctxflow.usage`, `mcp.tool {name}` (names from the generated semconv constants). The convention version of a dialect comes only from a schema URL whose host belongs to it (`opentelemetry.io/schemas/<x.y.z>` for OTel GenAI); ctxflow declares no schema URL yet, so its version is always unknown and every adapter accepts it (`supports(null)`); a declared ctxflow version must share the major of `SEMCONV_VERSION`.

- OpenInference adapter (`adapters/openinference.ts`, convention 0.1.46, detected by `openinference.span.kind`, any version): AGENT -> turn (`declared`, `span-kind`); every CHAIN -> turn candidate (`observed`, `chain`; `dedup` keeps the outermost root); TOOL -> tool call (`tool.name`, side `client`); RETRIEVER -> tool call `retrieval` plus one `chunk` context item per `retrieval.documents.{i}` (`document.id` = `item_ref`, `score`, `declared_c1` from the C1 keys of the filtered `document.metadata`, `content_hash` from `ctxflow.custody.hmac.retrieval.documents.{i}.document.content`; documents without id are skipped, `rank` = `{i}`). `llm.token_count.prompt/completion` are read on the turn span only (LLM child spans are not summed into the turn). `gen_ai.conversation.id` or else `session.id` -> conversation, `user.id` -> principal, `service.name` -> agent (runtime from the scope `openinference.instrumentation.<x>`). Signals: S1 turn, S2 `session.id`/`user.id`, S3 TOOL, S4 documents with id and score, S5 non-empty metadata, S6 content hash.
- `adapters/otel-genai.ts` (T5) maps OTel GenAI: every `invoke_*` operation is a turn candidate (agent from `gen_ai.agent.id`, else `gen_ai.agent.name`, else `service.name`; S1; the conversation has no agent, T6 derives it from the root turn), `execute_tool` and `retrieval` are tool calls (`gen_ai.tool.name`; `side` from span kind; `pair_id` = `gen_ai.tool.call.id`, else the MCP `jsonrpc.request.id`; S3), `gen_ai.conversation.id` (else `session.id`) and `user.id`/`enduser.id` give conversation and principal (S2), S6 when the custody hash of `gen_ai.retrieval.documents` is present; all `declared`/`attribute`. Token usage of `chat` spans and per-document context items are not mapped yet (usage needs the T6 `dedup`; documents are content keys and never reach the core).
- Natural key bounds: a value of `agent.service_name`, `principal.user_ref` or `conversation_key` (and every reference to one) longer than 256 characters, or starting with `sha256:` (so a literal cannot collide with a hashed key), is stored as `sha256:<hex of its UTF-8>`, deterministic, so one hostile value cannot overflow a btree index and poison the chain (`server/normalize/keys.ts`, applied to every adapter output). The original value is in the ledger.
- Adapter contract, **who references emits the parent**: a turn or conversation that names an agent, principal or conversation should come with the draft of that parent. When it does not, the runner adds a stub of it from the same span (`confidence` `observed`, `method` `referenced`, evidence = that span only), so the child points at a row in the same batch and an incremental run matches a rebuild. A stub cites only the span that referenced it, and a real draft for the same key from the same span wins (it is merged). Aggregate drafts that arrive without evidence cite their own span.
- Adapter failures: a throwing adapter does not stop the chain; its span is skipped. It is logged once, when the span is new, as a JSON line `normalize.adapter_failed` with `adapter`, `version`, `seq` and the error name (never payload; at most 20 lines per batch, then `normalize.adapter_failed_more`), and counted in `adapter_failures.<adapter>@<version>` (`counterSnapshot()`, returned by the sweep task result). The span stays skipped until the adapter is fixed and the chain reset.
- Natural keys: agent (environment, `service_name`), principal (environment, `user_ref`), conversation (environment, `conversation_key`), turn (environment, `trace_id`, `root_span_id`), tool_call (`turn_id`, `span_ref`), context_item (`tool_call_id`, `rank`), environment_signal (environment, `signal`). A row is rewritten only when a value changes (`IS DISTINCT FROM`).
- Per-trace rows (turn, tool call, context item) are rebuilt from all the spans of the trace: their evidence is replaced and stale rows are deleted. **One turn per trace**: the earliest root agent span; when an earlier root arrives later, the turn of the trace changes (new `turn.id`, its tool calls and items are rebuilt) and the old one is deleted.
- Aggregate rows (agent, principal, conversation, signal) are built from the span events that are new in the batch only and merged into the stored row in SQL (`aggregate.ts`, `store.ts`): `first_seq` and `last_seq` are min and max, `evidence_count` adds the distinct spans new in the batch (a seq is new in exactly one batch, so nothing is counted twice), the seqs go to `evidence_link` with `ON CONFLICT DO NOTHING`, times (`first_seen`, `last_seen`) are min and max, attributes (`name`, `runtime`, conversation agent and principal, `coverage`) take the latest non-null value (`principal.kind`: the latest draft), provenance is the first sighting's. That makes the result independent of batch boundaries, and the work and WAL of a batch are O(its new spans), not O(the history of the row).
- `turn.seq` is the order of the turn in its conversation by start time. It is renumbered for every conversation a touched turn was in or is in now. **The normalizer never deletes a conversation** (only a reset does): a conversation exists, with its attributes, because the ledger mentions it, and does not depend on which turn is the turn of a trace right now.
- `dedup.ts` is the `dedup` stage: today an identity merge by natural key (first draft wins; evidence is united and time ranges are min/max) plus "one turn per trace". T6 fills it in (two dialects on one operation).
- Aggregate provenance: the first non-stub sighting wins (`confidence`, `method`, `adapter`, `adapter_version`); if every sighting is a parent stub (`method = referenced`), the first stub. A stub is replaced by the first real draft, in SQL upserts and in `mergeByKey`, so incremental and rebuild agree. A principal draft without `kind` keeps the stored kind (a new row gets `human`); stubs never set it.
- Triggers: `requestNormalize(chain)` is called by `POST /v1/traces` after a successful append and is not awaited. The Nitro task `normalize:sweep` (`server/tasks/normalize/sweep.ts`, every minute, `nitro.scheduledTasks`) lists the pending chains with `ctxflow_pending_chains(200)` (a `SECURITY DEFINER` function owned by `ctxflow_chain_scanner`, see Database roles: chain keys only, no walk over tenants; ordered by the cursor's `updated_at`, oldest and never-served first, so a hot chain does not starve the rest) and normalizes each one (a chain that hits the batch cap is requeued in the background); a failing chain does not stop the others. Both paths share a limit of 2 normalizations at once per process, so `/v1/traces` keeps pool connections. Hook and sweep go through the same per-process `running` map: a trigger that finds the chain busy, or locked by a run that may have read the head already, marks it for a rerun, so an append is not lost; across processes (another replica holds the lock) the next sweep picks it up (at most a minute).
- Failures: a batch that throws rolls back and the cursor does not move, so no event is skipped. The failure is stored on `normalize_cursor` (`attempts`, `last_error` = error name and Postgres code only, `failed_at`, `retry_at`), logged as `normalize.chain_failed` and the chain is retried with exponential backoff (10 s, 20 s, ... up to 1 h); neither the hook nor the sweep touch it before `retry_at`. A success clears these columns.
- Dead letter (poisoned events): after 5 failed attempts with the cursor not moving, the failing batch is bisected inside one transaction (savepoints) down to single events. An event that still fails is recorded in `normalize_skipped` (`seq`, `error_code` = error name and Postgres code, `adapter_version` = the adapters of the registry as `name@version`, `skipped_at`), logged as `normalize.event_skipped` (chain key, seq, error; never payload) and counted in `events_skipped`; the cursor moves past it, the rest of the batch is normalized, and the skipped span stays out of every later rebuild of its trace. Only data errors are dead-lettered (an allowlist: SQLSTATE class 22 data exception, 23 integrity, 54 program limit); anything else (a JS error or no code, 42xxx privilege or syntax, 57014 statement timeout, 08xxx, 40xxx, 53xxx, 55xxx...) is rethrown and the chain keeps its backoff, so a systemic fault never skips innocent spans. Circuit breaker: if every event of a bisected batch fails, nothing is skipped and the error is rethrown. In dead-letter mode the batch is cut to 50 events to keep the savepoints of one transaction few. `resetNormalization` clears the table, so a reset retries the skipped events.
- Blocked chains: `listBlockedChains()` (`server/normalize/blocked.ts`; Nitro task `normalize:blocked`) calls `ctxflow_blocked_chains(limit)` (migration 0010, owned by `ctxflow_chain_scanner`): chain key, `attempts`, `last_error` (name and code), `failed_at`, `retry_at`, `lag` (ledger head minus cursor) and `skipped` (rows in `normalize_skipped`) for every chain with `attempts > 0` or skipped events, across tenants, no content.
- Reset (recompute after an adapter fix or version bump, or to clear a stuck chain once the cause is fixed): `resetNormalization(chain)` (`server/normalize/reset.ts`; Nitro task `normalize:reset` with payload `{"tenantId","projectId","environmentId"}`) starts by locking the chain's cursor row (a blocking `SELECT ... FOR UPDATE`, creating the row if missing: the same lock a running batch holds, so the reset waits for it and cannot deadlock with it), then deletes every canonical row of the environment (also `evidence_link` and `normalize_skipped`) and zeroes the cursor in one transaction; the sweep rebuilds it from the ledger. The same by hand, as the owner (RLS applies, so set both settings; do not use a superuser, it would reset every tenant):

  ```sql
  begin;
  select set_config('app.tenant_id', '<tenant>', true), set_config('app.project_id', '<project>', true);
  select last_seq from normalize_cursor where environment_id = '<env>' for update;
  delete from context_item where environment_id = '<env>';
  delete from tool_call where environment_id = '<env>';
  delete from turn where environment_id = '<env>';
  delete from conversation where environment_id = '<env>';
  delete from environment_signal where environment_id = '<env>';
  delete from principal where environment_id = '<env>';
  delete from agent where environment_id = '<env>';
  delete from evidence_link where environment_id = '<env>';
  delete from normalize_skipped where environment_id = '<env>';
  update normalize_cursor set last_seq = 0, attempts = 0, last_error = null, failed_at = null, retry_at = null
    where environment_id = '<env>';
  commit;
  ```

  To retry a failed chain without deleting anything, set only `retry_at = null`.

- Known cost (backlog): a trace is rebuilt from all its spans whenever a batch touches it, so a trace split over k requests is read O(N^2/k) times in total (33k spans in 3 requests: about 30 s). Index `evidence_event_chain_trace_seq_idx` (0009) serves that read.

## UI

Brand: aqua flow on obsidian, Space Grotesk + JetBrains Mono (served by `@nuxt/fonts`), dark by default (`@nuxtjs/color-mode`). Use tokens (`bg-primary`, `text-muted-foreground`, `border-border`, `bg-success`…), never literal colors. Keep the gradient (`.text-gradient-brand`) and glow (`.shadow-glow`) for the logo, hero headline and primary CTA.

Add a component with `npx shadcn-vue@latest add <name>`, then align it with `/ui-kit`.

## Semantic conventions

Attribute names and the content-key lists come from `ctxflow-edge` (private repo, needs `gh` logged in). Never edit `server/semconv/*` by hand; copy a new version with:

```sh
pnpm semconv:sync <tag|branch|sha>   # writes server/semconv/{generated.ts,attributes.schema.json,content-keys.json,VERSION}
```

Import from `server/semconv` (`index.ts`): `SEMCONV_VERSION`, `isContentKey`, `contentKind`, `DIALECTS`, the filter allow-lists and `ATTRIBUTES_SCHEMA`. Code uses the TS data; `content-keys.json` is kept for parity and tools. `VERSION` records the ref and commit SHA that were copied.

## Code quality

Beyond the gates, `pnpm quality` measures what types, lint and format do not see, over `app/`, `server/`, `shared/` and `scripts/`:

| Metric                                                 | Tool                                           | Goal                                              |
| ------------------------------------------------------ | ---------------------------------------------- | ------------------------------------------------- |
| Duplicated lines (%) and clones                        | jscpd (`.jscpd.json`)                          | < 3 %                                             |
| Public functions/classes without JSDoc                 | eslint-plugin-jsdoc `require-jsdoc`            | 0                                                 |
| Excess docs (JSDoc > 15 lines or longer than the body) | `scripts/quality.ts` (TypeScript compiler API) | 0                                                 |
| Probable bugs                                          | eslint-plugin-sonarjs (recommended)            | 0, or suppressed with a justification on the line |
| Cognitive complexity > 15                              | sonarjs `cognitive-complexity`                 | 0                                                 |
| Dead code (files, exports, types, dependencies)        | knip (`knip.json`)                             | 0                                                 |
| High/critical vulnerabilities                          | `pnpm audit --audit-level high`                | 0                                                 |

The eslint quality rules live in `eslint.quality.config.mjs` (extends the main config); they do not affect `pnpm lint`. Excluded from measurement: generated files (`server/semconv/generated.ts`, `server/db/migrations`, `.nuxt`, `.output`) and `app/components/ui` (vendored shadcn-vue output).

```sh
pnpm quality         # fail if any count rose or a new high/critical advisory appeared; prints deltas and goals
pnpm quality:update  # rewrite quality-baseline.json (refuses if anything rose)
pnpm quality:ci      # what CI runs: pnpm quality + fail if the baseline is higher than actual
```

Ratchet: `quality-baseline.json` holds the current counts. Numbers may only go down. When one drops, run `pnpm quality:update` and commit the new baseline in the same PR; CI rejects a stale (too high) baseline.

Rule for agents (boy scout): never raise a number. Fix the findings in the files you touch, and lower the baseline in the same PR. When a metric reaches its goal, the goal becomes a hard failure.

## Gates

```sh
pnpm check   # eslint (0 warnings) + prettier --check + nuxt typecheck (vue-tsc, strict)
pnpm format  # fix formatting
```

CI runs the same gates on every push to `main` and on every pull request.

TypeScript is pinned to 6.x (`pnpm-workspace.yaml` override) because typescript-eslint does not support TypeScript 7 yet.
