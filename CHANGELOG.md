# Changelog

Release notes for the product are on the product changelog page of the docs site: https://docs.ctxflow.sh/reference/changelogs/. This file lists only what changes in this repository.

## [Unreleased]

## [0.8.0] - 2026-12-29

### Added

- **Overview.** Health is now Overview, with the tabs Overview, Latency, Context, and Pipelines & data: load, latency (minimum, average, maximum, p95, p99), tokens and failures per UTC day. New reads for turn and model-call metrics.
- **Cost.** A turn and a conversation show their cost in US dollars and the origin of each price. A project can set its own model prices; the list prices come from the hub in the background (`CTXFLOW_PRICE_LIST_REFRESH_DAYS`, `0` never calls).
- **Scores.** Scores on answers, steps, items and conversations from people, end users, code (`POST /v1/scores`) and a judge that a person starts, with fields per project, review queues and model connections.
- **Prompts.** Versions, publication per environment, weighted publication, download with an ingest key, and the prompt and version of each turn.
- **Between the search and the model.** A turn shows what each step discarded and what was delivered; documents and the index show discards, id stability and lag.
- **Command line client.** The `ctxflow` binary calls the public API: `login` with the browser, `--json`, `--all`, and one command per public operation. `ctxflow version` prints the version. The public API accepts OAuth access tokens and has `GET /api/v1/whoami`.
- **Notification centre.** A bell, an inbox and at most one blocking banner replace the separate quota, license, rebuild and email banners.
- **Version check.** A self-hosted instance asks the hub at most once a day whether its version is outdated, unsupported or affected by an advisory, and tells the instance admins. It sends the version and a random id. `CTXFLOW_VERSION_CHECK=off` turns it off.
- **Accounts.** Password reset by email, email verification, a separate sign-up page and `ctxflow reset-password`.
- **Licensing.** Usage notices, metered plans, the License page on every instance, and certificates for instances with no internet.
- **Dialects.** Direct mapping for more OpenTelemetry LLM libraries, and n8n workflow executions as pipeline runs.

### Changed

- **Turn texts are stored whole**, each message once per environment. The caps of 64 KiB per text and 512 KiB per span are gone.
- **Ingest limits a request by its size only.** There is no limit on the number of spans, texts, list items, retrieval documents or evaluation results; only guards against a body that decodes to far more than its size stay. A request over 5 MiB, also after decompression (a zip bomb), answers `413` and stores nothing.
- `CTXFLOW_HUB_URL` replaces `CTXFLOW_LICENSE_SERVER_URL`. Empty means `https://hub.ctxflow.sh`. The old name is ignored, with a warning at start.
- The operation `listModelPriceList` is now `listModelPriceDefaults`.
- With mail configured, creating an organization, a personal token or an OAuth consent needs a confirmed email.
- Every response carries `X-Robots-Tag: noindex, nofollow`.

### Fixed

- The migrations of this release also apply when the database owner is not the role `ctxflow`, as on managed Postgres.
- A judge no longer skips a turn whose tool call recorded no result.
- A score on the span of a turn counts as a score of its answer.
- Approving the same app several times at once no longer answers `500`.

### Removed

- `GET /api/v1/version-check`. The notices about the version are in the notification centre.

### Upgrade

- Rename `CTXFLOW_LICENSE_SERVER_URL` to `CTXFLOW_HUB_URL`.
- The projection version is 7: the stored spans are projected again in the background after the start. To do it by hand, run `ctxflow span rebuild --all`.
- The migrations create the extension `btree_gin`. It is a trusted extension: the role that migrates needs `CREATE` on the database.

## [0.7.0] - 2026-12-21

### Added

- **One Go binary.** The server is `ctxflow` (source in `go/`: HTTP with huma and chi, services, repos with sqlc and jet, goose migrations) and it embeds the web app. It replaces the TypeScript server. The HTTP API, the OTLP ingest and the database are the same; the schema is now owned by goose migrations (`go/migrations`). Commands: `serve`, `migrate` (`up`, `status`), `span rebuild`, `sweep`, `oauth-client`, `setup`, `openapi`. The image is Go only and runs as a non-root user.
- **Self-hosted sign-in.** `CTXFLOW_AUTH_METHODS` (`password`, `magic-link`) picks the sign-in methods; unset means both when mail is configured and `password` alone when it is not, and an invalid value stops the server at start. Mail is optional. Password sign-in takes 12 to 128 characters and gives one error for every wrong-credentials case; a password change revokes the other sessions. Sign-up with a password is closed except `POST /api/v1/auth/setup` (empty instance, an email of `CTXFLOW_INSTANCE_ADMINS`) and `POST /api/v1/auth/join` (a pending invitation for that email). A public `/setup` page creates the first administrator, and `/accept-invitation/:id` lets an invited person create the account. Every pending invitation has a copy-link action, and the link is shown after inviting when no mail is sent.
- **Self-hosted upgrades.** `CTXFLOW_UPGRADE_MODE` is `auto` (image default: `serve` applies the migrations first and needs `CTXFLOW_DATABASE_MIGRATION_URL`), `schema-manual` or `manual`. `serve` stops with the `migrate` command to run when the schema is older than the build, and only warns when it is newer. In `auto` and `schema-manual` the server rebuilds `span` in the background after start; instance admins see a banner while `GET /api/v1/rebuild` reports pending chains. The kit loses its one-shot `migrate` service. `migrate` runs `ANALYZE` after it applied migrations.
- **`ctxflow setup`.** Creates the first administrator (a generated password when none is given), an organization, a project with its three environments, an ingest key for Development and a project-limited viewer service key, without a browser. `--sample` loads sample data through the ingest path. `--json` prints one JSON object, with `error` and a stable `code` on failure. It refuses, and changes nothing, when the instance already has a user or password sign-in is off.
- **`--help` and `help`** print the commands of the image and of the binary.
- **Install without Docker.** `ctxflow bootstrap-roles` creates the five database roles in one transaction (the image no longer needs `psql` for it), and `ctxflow serve` applies the migrations first when `CTXFLOW_UPGRADE_MODE` is `auto`, now the default of the binary as it is of the image. With a PostgreSQL 16 or later, the binary alone is a complete install (`deploy/binary.md`).
- **GitHub Releases.** Each release tag publishes the `ctxflow` binary for Linux, macOS and Windows (amd64 and arm64), the self-hosting kit `ctxflow-deploy_<version>.tar.gz` and `SHA256SUMS`, with the notes of this file. `make -C go release VERSION=X.Y.Z` builds the same assets locally. The kit's compose project is named `ctxflow` whatever its folder is called, so a newer kit extracted over the same folder keeps the data.
- **Local trial.** `deploy/local/compose.yaml`: Postgres, role bootstrap and the core on `127.0.0.1` (`CTXFLOW_PORT`, default 3000), password sign-in only, with `docker compose run --rm core setup --sample --json`.
- **Ledger viewer.** A Ledger page lists the events of an environment with their hashes and links to the previous event, looks an event up by hash, and shows a timeline of the chain. "View in ledger" sits next to every "Open in Traces" link; `ledgerSeq` is on span summaries and span links. Reads: `listLedgerEvents`, `getLedgerEvent`, `findLedgerEvent`, `getLedgerTimeline`; events below the retention floor or of a trace with a pending erasure are not readable. Chain verification runs in the background and can be resumed (`startLedgerVerification`, `getLedgerVerification`, `listLedgerVerifications`, also MCP tools), one active run per environment, limited by `CTXFLOW_LIMITS_VERIFY_PER_DAY` (default 20 per organization per UTC day). The synchronous `verifyEvidenceChain` is deprecated.
- **Pipeline run page.** Built around the steps of the run: one node per step, nested boxes for contained steps, solid edges for data one step outputs and another takes, dotted edges for order. A panel lists the data, executions and spans of the run; selecting an item highlights its path. Reads `GET /pipelines/{runRef}/graph`, `/items` and `/items/path`. The run graph, the turn lineage and the provenance sheet share one canvas with pan, zoom, minimap and keyboard navigation.
- **Demo agent project.** Onboarding offers a demo project with sample data, and a Chat demo page with a live Trace Explorer when the instance is connected to a demo agent. Projects carry `kind` (`standard` or `demo`; at most one demo project per organization).
- **MCP Registry listing.** A release tag publishes the MCP server to the MCP Registry as `sh.ctxflow/mcp`.
- **Community files.** `CONTRIBUTING.md`, `SECURITY.md`, the contributor license agreements (`cla/`), a front page in `README.md`, and a lefthook pre-commit hook for formatting and linting staged files.

### Changed

- **Analytics reads default to the last 24 hours.** `from` and `to` are optional on health, metrics, index health, never retrieved, omissions, records read, source freshness, tool and action calls, app calls, conversations, agents and pipeline runs: a missing `to` is now and a missing `from` is `to` minus 24 hours (the 30-day cap stays). A filled window is marked `defaulted`, and the next cursor carries it; bounds that differ from the cursor's window answer 400 on `cursor`. The reads that page by `offset` (tool stats, tool targets, app call groups) answer 400 on `offset` for a later page without `from` and `to`.
- **Background sweeps start from activity, not from a cron.** `text:sweep`, `purge:sweep`, `ledger:sweep` and `auth:sweep` are claimed in the table `job_run` after a request with a session or credential that resolves, at most once an hour each; an idle instance wakes nothing, not even the database. `CTXFLOW_JOBS=off` stops claiming (run `ctxflow sweep` from an external scheduler). Retention no longer waits for a sweep: expired text reads as expired, and ledger reads are floored at the start of the UTC day of the retention window. A job takes its lock on a dedicated connection outside the app pool, so jobs started together cannot starve the pool.
- **Environment variables.** `CTXFLOW_AUTH_SECRET` (auth secret) and `CTXFLOW_BASE_URL` (public URL, used for invitation links) are required. `CTXFLOW_DOMAIN` is required in the compose kit. `CTXFLOW_DB_STATEMENT_TIMEOUT` (default 60 s, `0` = off) and a 10 s wait for a pooled connection apply to requests; both answer 503 `UNAVAILABLE`. `CTXFLOW_JOBS_HISTORY_DAYS` (default 90) trims the history of finished background runs. `CTXFLOW_LICENSE_SERVER_URL` has no default.
- **Account routes** (session, sign-in, sign-out, password, account deletion, organizations) are under `/api/v1/auth/**` and described in `go/openapi.json`. Emailed links, OAuth callbacks, `oauth2/*` and the JWKS stay under `/api/auth/**`. Session cookies are `ctxflow.session_token`, `ctxflow.dont_remember` and `ctxflow.oauth_state` (with the `__Secure-` prefix over HTTPS).
- **Reads.** Data views (delivered, records, record versions, never retrieved) count only the latest version of a span. An invalid export query answers `400 VALIDATION`. JSON request bodies are strict: a wrong-typed value is `400 VALIDATION` (GET query parameters are still coerced). Service keys and personal tokens of a deleted organization answer `401`; a database outage during key verification answers `5xx`.
- **Web app.** A compact, full-screen layout on every page: a 48 px context bar, panels, denser tables, traces and conversations with a split detail view whose state is in the URL, and navigation changes (Data received right after Health, Keys in the environment settings, "Usage" named "Context quality"). Figures state their unit and denominator, one chip group and one range picker replace three filter styles, and targets reach 24 px with a placeholder color that passes contrast. Pipeline run summaries carry `retriedSteps`.
- **Compose kit.** The backup image takes `ctxflow` from the core image of the same version and runs `bootstrap-roles` on restore. Postgres and Caddy are pinned by digest, Caddy has a healthcheck, and the `core` healthcheck allows 10 minutes at start for a long migration. The restore runs a smoke query through `ctxflow_app`.
- **Release workflow.** `release.yml` requires a green CI run of the tagged commit before it publishes anything.

### Fixed

- A user who did not request an account deletion and opens the delete link gets `404`, and the token stays usable.
- When the demo session fails to register with the demo service, the keys minted in that call are deleted and the previous read key is kept.
- The invitation link uses `CTXFLOW_BASE_URL`, not the browser origin.

### Removed

- The TypeScript server and its toolchain, and the third-party auth library. Sessions from 0.6 end: everyone signs in again. Stored password hashes, OAuth secrets and API keys keep working.
- The per-minute cron.
- The `migrate` service of the compose kit.

### Upgrade

- Clients of the moved account routes use `/api/v1/auth/**`.

## [0.6.0] - 2026-12-15

### Added

- **Public API under `/api/v1`.** Every procedure declares `meta.audience` (`public` | `internal`) and `meta.scope` (`organization` | `project` | `instance`); public ones also declare `meta.mcp`. `check:contract` enforces all three. The public OpenAPI document is served at `/api/v1/openapi.json`.
- **Programmatic credentials.** Service keys (`ctxs_`, organization-owned, role at most the creator's, optional project, expiry within `CTXFLOW_SERVICE_KEY_MAX_DAYS`, default 90) and personal access tokens (`ctxp_`, user-owned, live role, 1 to 365 days). Bearer auth on public procedures only, checked on every request; a project-limited key reaches only `project` procedures. CSRF is skipped only for Bearer requests without a session cookie. Rate limit of 600 requests per 60 s per key (`429 RATE_LIMITED` with `Retry-After`). Credentials page (`/credentials`). Migrations `0099` and `0100`.
- **MCP server** at `/api/v1/mcp` (Streamable HTTP, stateless): tools generated from the contract, run in process through the same procedures and permissions. `check:contract` refuses MCP exposure of non-read procedures unless allow-listed. Recorded data is marked as untrusted in the server instructions and tool descriptions.
- **OAuth 2.1 for MCP clients** : Client ID Metadata Documents, limited dynamic registration, each method switchable with `CTXFLOW_OAUTH*`. Short-lived JWT access tokens valid on `/api/v1/mcp` only. Consent page, connected apps with revoke, discovery documents under `/.well-known/`, `auth:sweep`. Grants are revoked when a user leaves or is removed from an organization.
- **Dialects.** `vercel-ai` (`ai.*`, Vercel AI SDK 6 and older; only `doGenerate` / `doStream` spans are model calls). Langfuse tool and agent names from the span name. `cache_creation` maps to `cache_write`. Paired MCP client and server transport rows fold into one tool call. A Google ADK `invoke_workflow` span names its turn after `gen_ai.workflow.name`.
- **Window picker** (7 d, 30 d, 60 d, 90 d, custom; 30 d default) and shared loading states (skeleton, progress, cancel, try again, 30 s read cache) on every windowed view.
- **OTLP ingest limits.** Allocation-free pre-scan of JSON and protobuf bodies with per-kind caps and an element budget (413 when over), first-failure validation, key-length check during the attribute walk, gzip decompression ratio cap. Configurable with `CTXFLOW_INGEST_MAX_BODY_BYTES`, `CTXFLOW_INGEST_MAX_EVENTS`, `CTXFLOW_INGEST_MAX_LINKS` and `CTXFLOW_INGEST_MAX_ELEMENTS`; defaults unchanged (5 MiB, 200,000 events, 200,000 links).
- **Licensing.** Signed instance and organization certificates, activation and renewal, entitlements (`requireFeature`, `checkLimit`) and the `licensing` schema. Without a license source nothing changes. `LICENSE` (ELv2), `ee/LICENSE` and third-party notices. `check:keyring`.

### Changed

- **Web app.** A Vite Vue SPA. One error envelope for `/api`. Hashed assets are immutable, `index.html` is `no-cache`, every `/api` response is `private, no-store`.
- **Reads narrow first.** Every reader narrows by index (tenant, environment, window, filters, cursor, limit) before it computes. `/metrics`, `/health` and the list reads require `from` and `to`. Keyset cursors carry microsecond timestamps; older cursors answer 400.
- **Turn rule.** An agent span is a sub-agent when an agent or tool span comes before any step span on its parent chain (at most 32 hops), the same in `labelTrace` and SQL. A finished turn or tool span with no error reads `ok`. A tool call that retrieves counts in the conversation tools; its chunks still count as documents. `PROJECTION_VERSION` 3.
- **Security.** HSTS, `nosniff`, `Referrer-Policy`, `X-Frame-Options: DENY` and `frame-ancestors 'none'` on every response. The app refuses a superuser or `BYPASSRLS` database role (`CTXFLOW_ALLOW_PRIVILEGED_DB_ROLE=1` warns instead). Sign-up is closed by default (`CTXFLOW_SIGNUP`). The CSV formula guard catches leading whitespace and numbers are exported as they are. Dev compose binds Postgres to `127.0.0.1`.

### Fixed

- Grouped pipeline runs (`?groupBy=`) render again.
- A step with no start time renders `—` instead of failing the run page.

### Upgrade

- A migration builds two partial indexes on `span` inside its transaction: ingest writes wait while they build (about 7 s for 9.7 M rows), reads continue.
- After the deploy, `ctxflow span rebuild --all` (projection version 3).
- **Breaking:** `/api/*` moves to `/api/v1/*`; health is `/api/v1/health`. `/v1/traces` is unchanged.
- New environment variables: see `.env.example`.

## [0.5.0] - 2026-12-12

### Added

- **One wide `span` table.** Ingest writes the ledger and, in the same transaction, one `span` row
  per received span event, with typed columns for what the span says about itself (conversation,
  model and tokens, tool, HTTP, database or MCP call, pipeline step, status and confidence of each
  part, OTLP times with microseconds). Lists live in the child tables `span_document`,
  `span_artifact_ref`, `span_artifact_pair`, `span_chunk`, `span_link` and `span_event`. Child rows
  go with their span, so the ledger retention and the end-user erasure need no step of their own.
- **Read-time model.** Every reader narrows first (tenant, environment, window, filters, page) and
  then applies the rules per trace. Turns, conversations, tool and app calls, pipeline runs,
  provenance, Health, sources, records and the catalog are computed from `span` when a page asks;
  no entity table or view holds them. A turn and a pipeline step are traces; conversation and
  pipeline are marks that a span carries and a step inherits.
- **`ctxflow span rebuild`.** A command that projects the ledger into `span` and its child tables
  again, in short batches that run next to ingest. Options: `--environment <id>`, `--project <id>`,
  `--all`, `--dry-run`, `--batch-size <n>`. A new cursor per chain (`span_rebuild_cursor`) records
  the projection version; reads report `indexing` (`ready` or `building`) and never project.
- **Core-owned dialects.** The core reads the OpenTelemetry core and GenAI conventions, OpenInference,
  OpenLLMetry and Langfuse attributes through one compatibility table per dialect
  and one unpacker, into the `ctxflow.*` attributes. A span that
  carries a `ctxflow.*` attribute never reads a compat row. Semantic conventions synced to `0.5.0a0`.
- **Cache and reasoning tokens.** Usage carries the cache and reasoning token sub-counts and the
  provider.
- **Application calls through `ctxflow.call.*`.** Call failure reads `ctxflow.call.status`; client
  and server calls pair without a pair id; HTTP target rows skip MCP spans.
- **Microsecond times.** Span times are returned with microseconds, and a time below 1 ms since the
  epoch is stored as null.
- **Local time.** The web app shows times in the viewer's time zone and groups days by the viewer's
  local day.

### Changed

- **Ingest redacts URLs.** The full URL (`url.full`, `url.original`) is not stored; the core keeps
  only scheme, host, explicit port and path as standard attributes, never the query, fragment or
  userinfo.
- **End-user search, export and erasure** find users sent as `ctxflow.end_user.id` and as the
  attribute keys of each dialect. Counts are per turn, and the erase dialog lists
  the other users of the shared traces.
- **Pipelines.** A run is resolved per trace; an exception event that carries the run id fails the
  run, and the run detail links the span.
- **Knowledge.** A delete with chunk ids is a chunk delete; without ids it is a document delete. A
  read of a chunk deleted before the read is stale. Live chunks are counted for the current version.
- **Faster reads.** Trace lists page by a bounded walk or a lateral per trace; Health reads its
  window in one pass; new partial indexes on `span` serve the conversation, pipeline, step kind,
  end user and received-time reads.
- **Theme.** The web app follows the OS theme (dark stays the fallback).
- **Scheduled tasks.** `normalize:sweep` is gone; `text:sweep`, `purge:sweep` and `ledger:sweep`
  remain.
- **Source cleanup.** Comments, docs and test titles describe the `span` model; two unused fixture
  scripts and the helper only they used are deleted.

### Removed

- **The normalizer and the derived model.** The normalizer, its adapters, the entity tables, the
  SQL views and the functions that read them are gone. The `normalize:*` tasks
  and the observer event model are retired.
- **The adapter tables.** `adapter` and `adapter_version` are dropped.
- **Numeric id URLs.** The old numeric `/conversations/<n>` and `/turns/<n>` URLs are not redirected;
  they answer 404 like any unknown ref. A bare 32-hex trace id URL still redirects (302) to the
  earliest turn of that trace.

### Fixed

- A reader keeps the latest version of each span inside its own query.
- Span times are read at the millisecond floor, and the append failure log is capped.
- Health counts runs and logical calls at the exact range bounds, and the nested-loop planner flag
  no longer leaks between concurrent readers.
- A turn ref of a trace turn appears in failed tool rows; the turn page opens a call by its hashed
  span ref.
- The span list cursor is correct on exhausted rounds, and an active conversation uses the end of its
  carrier spans.

### Upgrade notes

- **Back up first.** Two migrations of this release are one way. One drops the normalizer: the
  derived tables, the views and the SQL functions that read them, and the enum types only they used,
  with no backfill. The other drops `adapter` and `adapter_version` and the trigger function only they
  used. To go back, restore a backup taken before the migrations.
- The migrations apply with the normal flow (`bootstrap-roles`, then `migrate`; the
  deployment kit runs both on every `up`). The new columns of `span` are null for spans projected
  before this release.
- **Rebuild after every instance runs 0.5.0.** An instance of the old code writes rows the old way.
  Then run `ctxflow span rebuild` with `CTXFLOW_DATABASE_URL` set. Without `--all` it rebuilds the chains that are behind their ledger head, were
  written by another projection version, or have an unfinished run; every chain written before this
  release has no projection version, so it is re-projected. Use `--dry-run` to list what it would do.
  Nothing runs it by itself. Reads work while it runs, and may show `indexing: building`.
- Run `ctxflow span rebuild --all` again after any release that changes the projection code.

## [0.4.0] - 2026-12-07

### Added

- **Organization members and roles.** `/members` changes roles (`owner`, `admin`, `member`, `viewer`),
  removes members, transfers ownership and lets a member leave; `/organization` renames the
  organization. An organization always keeps one owner (409 otherwise), an owner can add co-owners,
  and only an owner can change or remove an owner. Removing a member keeps the API keys they created.
  New endpoint: `POST /api/organization/transfer-ownership`.
- **Rename and delete.** Projects and environments can be renamed (name only) and deleted; an owner
  can delete the organization; a user can delete their account after confirming by email. A
  confirmation shows what goes (members by role, environments, spans, active keys, last ingest).
  A delete hides the data and revokes the API keys at once, and purges the data after 7 days. The
  account delete answers 409 for the only owner of an organization with other members, and deletes
  the organizations the user is alone in.
- **Cancel a deletion.** An owner or admin restores a deleted environment or project, and an owner a
  deleted organization, during the 7 days: `POST .../restore` (project,
  environment) and `POST /api/organization/restore`. Only the API keys that the delete revoked work
  again. Each restore writes a `cancelled` row to the purge audit, and so does the cancel of an
  end-user erasure. New list routes show what can be restored: `GET /api/organization/deleted`,
  `GET /api/organization/deleted-projects` and `GET /api/projects/:projectId/deleted-environments`.
- **Ledger retention per environment.** `PATCH .../environments/:environmentId/settings` sets the days
  the evidence ledger and what derives from it are kept (null keeps it forever; new environments
  start with `CTXFLOW_LEDGER_RETENTION_DAYS`). A scheduled sweep deletes older rows and stores a floor
  so the hash chain still verifies; `GET /api/environments/:environmentId/chain/verify` runs the check.
- **Project export.** `GET /api/projects/:projectId/export` streams the ledger rows and span text of
  a project as NDJSON, or as CSV with `?format=csv&type=events|text`. Owner and admin only.
- **End-user erasure.** Owner and admin search a project for the traces of a `user.id` (or
  `enduser.id`) and request their erasure from the end-users page. The derived data disappears at
  once, and after 7 days the ledger rows become tombstones (the hash chain stays valid). The request
  can be cancelled inside the 7 days. Ingest no longer stores `user.id` or `enduser.id` from
  resource attributes.
- **Runtime limits.** Named limits `spans.per_month`, `spans.hard_cap_factor` and `export.per_day`
  (`CTXFLOW_LIMITS_SPANS_PER_MONTH`, `CTXFLOW_LIMITS_SPANS_HARD_CAP_FACTOR`, `CTXFLOW_LIMITS_EXPORT_PER_DAY`).
  No value means no limit. Over the quota the app shows a banner; at the hard cap `POST /v1/traces`
  answers 429 with `Retry-After`; over the daily export limit the export answers 429. Invalid values
  stop the boot on Node. `GET /api/usage` returns the month usage.
- **Terms acceptance on sign-in.** `/login` shows a mandatory "I agree to the Terms of Service and the Privacy Policy" checkbox when
  `CTXFLOW_LEGAL_TERMS_URL` is set; the sign-in buttons stay disabled until it is ticked. The browser
  remembers the accepted `CTXFLOW_LEGAL_TERMS_VERSION`. With no terms URL there is no checkbox.
- **Delete now.** An environment, project or organization pending deletion can be purged at once
  instead of waiting for the end of the 7 days: `POST /api/projects/:projectId/purge`,
  `POST /api/projects/:projectId/environments/:environmentId/purge` and `POST /api/organization/purge`,
  with the same roles as the delete (owner only for the organization). The confirmation shows what
  goes (`GET .../pending-impact` for the same three targets) and that no one can restore it. A purge
  that started cannot be cancelled; the item shows "Deleting now" until it is gone, also after a reload.
- **Invitation on sign-in.** A sign-in page opened from an invitation link names the organization.
  New public route `GET /api/invitation-preview/:id`: the organization name of a pending, unexpired
  invitation, and the same 404 for any other id.

### Changed

- **Sidebar without an environment.** Pages such as Projects, Members, Organization and Account now
  keep the full navigation, using the last environment you used or the project's first one. The
  header shows the project on project pages.
- **Roles in the UI.** End-user data is only open to owners and admins; other roles see a short
  no-access note instead of a form that fails. Danger zones are hidden for roles that cannot act,
  read-only settings say who can change them, and a permission error reads "You don't have
  permission to do this." instead of "Forbidden".
- **Rename.** After renaming an environment, project or organization, Save turns off, the tab title
  and the delete confirmation use the new name, renaming back to the old name saves, and focus
  stays on the name field.
- **Readable validation errors.** A form the server rejects shows the field and the rule (for
  example "Ledger retention days: must be at most 3650") instead of "Validation Error". The
  ledger and text retention fields check their range as you type, say it next to the field, and
  treat an empty field as invalid.
- **Compact sidebar.** The footer is one row with your email that opens a menu (Account, Docs,
  theme, Sign out on its own). Organization settings, Members and All projects moved into the
  organization menu, and Project settings into the environment menu. The Knowledge group folds,
  open when you are on one of its views, so the whole environment menu fits on a short screen.
- **Invitations on onboarding.** A user with a pending invitation who signs in at `/login` sees it
  on the onboarding page (organization and role, Accept or Decline) before the form to set up a
  separate organization.
- **Pending erasures list.** The end-users page lists the project's pending erasures (user id, who
  asked, when it is erased for good) with Cancel, so an erasure can be cancelled without searching
  for its id again. New read route `GET /api/projects/:projectId/end-users/erasures`, for the same
  roles that can erase.
- **Roles.** Each role in the member and invite selectors has a one-line description of what it
  allows, and making someone an owner asks for confirmation first.
- **Sign-in terms.** The terms checkbox sits right above the sign-in button with a larger target.
  Signing in without it says so next to the box instead of doing nothing. The "check your inbox"
  message replaces the form in place, with a way back to use a different email.
- **Pending deletion.** A pending environment, project or organization carries a "Pending deletion"
  badge, the time left and the purge date. The delete confirmation and the toast say who can cancel
  during the 7 days, a zero count reads "no spans", and the organization delete counts you as "You".
- **Keyboard and screen readers.** Confirmations of destructive actions are alert dialogs with a
  description; Enter confirms the owner role from the keyboard; focus returns to the control that
  opened a dialog; the onboarding role choice moves with the arrow keys; headings follow their order;
  repeated controls have distinct names. Empty names, accepting an invitation, leaving an
  organization and a permission error after a role change each get a message. Name and Save of the
  organization, project and environment moved out of the danger zone.
- **Loading.** Settings, members and account pages show skeletons while they load, the organization
  name no longer flashes a placeholder, the organization list is fetched once per page, and the
  delete impact loads only when its dialog opens. Dates on `/projects` read like "6 Dec 2026".
- **Project page.** The page has three tabs: Environments, Export and Project settings (`?tab=`).
  Environments lists one compact row per environment (ingest status, active keys, Open, and a menu with
  Settings, Keys and Copy id) instead of a table with every view link, and one API keys section with an
  environment selector (tabs, or a select on narrow screens and past four environments; `?env=<slug>`)
  instead of one key card per environment at the bottom of the page. A project with no data yet shows
  three getting-started steps. The create key dialog names its environment.
- The resource and scope rows of the ledger are stored once per UTC day instead of once per chain,
  so a retention cut never removes what a later span references. The content index of
  `evidence_event` is no longer unique.
- A fifth database role, `ctxflow_purger`, owns the functions that delete evidence. The app role still
  has no `UPDATE`, `DELETE` or `TRUNCATE` on the ledger. The organization delete of the sign-in layer is
  off, and `delete-user` is on.
- Internal: a feature catalog and route gating layer for features that need an entitlement. No
  route is gated today; the runtime limits still come from `CTXFLOW_LIMITS_*`.

### Fixed

### Upgrade notes

- Ingest no longer reads `user.id` or `enduser.id` from resource attributes. Send them as span
  attributes, or end-user search and erasure will not find those traces.
- The server refuses to start without `CTXFLOW_DATABASE_URL`.
- `DATABASE_MIGRATION_URL` is now `CTXFLOW_DATABASE_MIGRATION_URL` (the `migrate` command). `GOOGLE_CLIENT_ID`, `GOOGLE_CLIENT_SECRET`, `GITHUB_CLIENT_ID` and
  `GITHUB_CLIENT_SECRET` are now `CTXFLOW_GOOGLE_CLIENT_ID`, `CTXFLOW_GOOGLE_CLIENT_SECRET`,
  `CTXFLOW_GITHUB_CLIENT_ID` and `CTXFLOW_GITHUB_CLIENT_SECRET`; rename them in your environment
  (`deploy/.env` in the deployment kit). Without the
  renamed OAuth variables the sign-in buttons are hidden without an error.
- Run the role bootstrap before the migrations: `bootstrap-roles` (or `sh docker/initdb/01-roles.sh`)
  creates `ctxflow_purger`; a migration fails with a clear message when it is missing. The
  deployment kit does this on every `up`.
- Two migrations of this release need a maintenance window on a big ledger: one replaces an index of
  `evidence_event`, which blocks ingest of the busiest chains while it builds; another backfills the
  end-user lookup from the whole ledger and creates an index without `CONCURRENTLY`, holding locks
  for the length of the scan.
- New optional variables: `CTXFLOW_LEDGER_RETENTION_DAYS` and `CTXFLOW_LIMITS_*` (see the README). Unset
  means keep forever and no limit; a set invalid value stops the boot.

## [0.3.1] - 2026-12-05

- Fixed: in Traces sorted by name, the next page answered `400 Invalid trace query`. The cursor checked
  the lowest span name of the trace, the sort uses its title (root span name); both use the title now.
- The record write line of a turn links to the record page (`records/detail?source=&id=`).
- Every scrollbar of the web app has the same look, from the theme tokens: thin, transparent track,
  rounded thumb. The browser's native controls (scrollbars, date and select inputs) follow the light
  or dark theme.
- Fixed: with the MCP streamable HTTP transport, the session requests that carry no MCP call (the
  `initialized` notification `POST`, the event stream `GET`, the closing `DELETE`) were counted as
  reads and writes of the tool they ran in, so a read-only tool showed as a write. An HTTP call to
  an endpoint (host, port and route) that carries MCP calls in the same trace is now MCP transport:
  it is folded under its tool call and never sets the access of the tool. Normalizer step
  `ctxflow-core-operations@3`: the chains are replayed once after the deploy.
- Fixed noise in the turn detail: the internal ASGI `http send` spans (only a response status code, no
  request) and the SQLAlchemy `connect` span (a connection open, no operation or table) are no longer
  shown as HTTP or Database calls. `otel-client` is version 7, so chains replay once after the deploy.
- Fixed the trace title: the trace list and the trace page name a trace by its root span (the one with
  no parent, the earliest if there are several), else by its earliest span when the root has not
  arrived, instead of the first span name in alphabetical order. **API change (additive):**
  `TraceSummary.name`; sorting by name sorts by it. `spanNames` is unchanged.
- A trace is a pipeline run only when it declares a pipeline or has ingestion steps (`ingest.parse`,
  `chunk`, `embed`, `upsert`, `delete`, `run`, `document`). Traces of record writes (`data.write`) or
  loose `step()` steps only, also inside an agent turn, leave Pipelines and the pipeline figures of
  Health, and their steps no longer link to a run page. Health names a run with no pipeline name by
  its step names, as Pipelines does. **API change (additive):** `PipelineLastRun.stepNames` and
  `stepNameCount`. **Upgrade note:** a migration adds `step.kind`
  (backfilled from the span name; a step renamed with `ctxflow.step.name` stays `generic` until its
  trace is normalized again) and redefines the view `pipeline_run_list`.
- Each record write in the turn detail opens to its write: the status, duration and writer of the
  `data.write` span, the records that span wrote, the steps around it (from the tool call) and
  under it with their status and duration, a link to the span, and a Lineage action that opens the
  chain of the written record version. Additive API change: `RecordWriteView` in
  `GET /api/environments/:environmentId/turns/:turnRef` gains `span`, `write` and `steps`; the
  steps of the trace are read in one query. The provenance sheet can start from an artifact.
- Added the record detail page, opened from a row of Records (`.../records/detail?source=&id=`): the
  latest version, last written and last read, the version history (every write newest first, with
  version, time, writer, outcome, the turn and tool, the steps around the write, the call above it
  and links to its span and to the lineage of that version) and the latest reads. **API change:**
  new `GET /api/environments/:environmentId/data/record` (the
  writes are paged with `cursor` and `limit`; 404 when nothing wrote or read the record). The
  provenance sheet also opens from an artifact version, not only from an item of a turn.
  "Called from" also shows the request the write served, the nearest SERVER span above it: an HTTP
  request (`Request POST /api/notes · 201 · notes-api`: method, route template or path without
  query, status code, service) or the server span of an MCP `tools/call`
  (`MCP tools/call save_note`), with the client call when both exist, outermost first. **API
  change (additive):** `RecordWrite.origin` (`RecordWriteOrigin`). **Upgrade note:** a migration
  adds five nullable columns to `span_projection` (`http_method`,
  `http_target`, `http_status_code`, `mcp_method`, `mcp_tool`, filled for SERVER spans only; never
  the query, a full URL or a header) and fills them in the same migration for the existing rows
  from the span the ledger stored, with the same rules as the projection (one `UPDATE` over the
  SERVER rows, so older writes show their request right after deploy; no cursor reset, a row not
  indexed yet gets its facts when it is projected). No adapter version changes, no normalizer replay.

## [0.3.0] - 2026-12-04

- Added the Traces view for each environment: browse traces or spans with received-time, service,
  status, search, sorting, pagination, and refresh controls, then open an observed span tree with
  safe metadata and stable links. Desktop headers sort every displayed data column in both
  directions, while tablet and mobile layouts use compact cards and filter sheets. The selector and
  headers cover received time, duration, name, service, and the tab-specific span/error or status
  counts; pagination uses opaque cursors with deterministic tie-breaks.
- The trace page shows an execution timeline (Gantt) above the span tree: each received span is a
  bar on an axis relative to the earliest span start, its width from the reported duration (sub-ms
  kept). A zero-duration span is a marker; a span with no end or an end before its start is listed
  as "No timing", never drawn. Selecting a row selects the same span in the tree, the metadata and
  the URL. UI only: no API or storage change.
- **Links to and from Traces.** Each turn, tool call, model call, HTTP/DB/MCP operation, pipeline
  step and Tools call links to the received span it came from; a pipeline run of a trace links to
  the trace. The trace page links back to the turns and pipeline runs of its spans. **API change
  (additive):** `SpanLink` (`traceRef`, `spanRef`, the hashed refs of the trace explorer) as
  `TurnDetail.span`, `ToolCallView.span`, `OperationView.span` (so `AppCallRow` and step calls),
  `ModelTransport.llmCall`, `StepView.span` and `ActionCall.span`; `PipelineRunSummary.traceRef`
  (a run of kind `trace` only); `TraceDetail.links` (`turns`, `steps`). The trace detail endpoint takes `span` (a span ref) and always returns
  that span, also in a trace over the 1,000-span limit. A span can carry more than one item (the
  records of a `data.write`, the data of a tool with no span of its own), so a link opens the span
  that carries the item. Also: Tools opens the turn on the call (`?call=`), users link between
  Tools and Conversations, sources link to their conversations, records to the pipeline runs that
  touched them, steps to the runs of their worker and of the artifacts they did not pass on, and
  Data received to Traces. The trace page reads the `#span-` hash after it mounts, so a reload or a
  shared link selects that span in the timeline and the tree.

- **Provenance and pipeline reads.** **API change (additive):** `GET /api/environments/:environmentId/provenance` (`start=item|artifact|run`, `direction`, `depth` up to 12, `expand`) returns a `ProvenanceGraph` (at most 40 nodes, groups of more than 6 siblings, `bounds` for what was left out); `GET .../pipelines` and `GET .../pipelines/:runRef` list the runs (declared pipelines and runs of a trace with no pipeline) and give one run with its steps, counts by kind, turns and calls. `ToolCallView.spanRef` and `TurnDetail.step` are new. Contracts: `shared/provenance.ts`, `shared/pipelines.ts`. **Behaviour change:** App calls leave out the calls that run inside a step (`turn_id is null and step_span_ref is null`; they are in `StepView.calls`). **Upgrade note:** a migration adds `pipeline.ref` (backfilled with the formula of 0051), the function `artifact_of_item`, the view `artifact_collision`, `provenance_walk`, `artifact_consumers`, the view `pipeline_run_list`, rewrites `artifact_plain_match` with the same columns and rules (so it can be read one value at a time) and builds the indexes `context_item_item_ref_idx`, `context_item_text_hash_idx`, `step_started_idx` and a new `call_operation_app_idx`. **Deploy off hours:** the `context_item` indexes block writes to that table while they build.
- **Freshness compares at the millisecond.** The OTel JS SDK floors a span start to the ms while the end is start plus a sub-ms delta, so a read that started right after a write in the same process could carry a start before the write's end, and the read of v2 was judged against v1 (false `stale_context`: `hash_mismatch` or `version_mismatch`). `lineage_verdict`, `c6_slice`, `context_item_resolved` and `chunk_ref_of` now compare the read instant at the 1 ms floor, write first on ties (an event of the same ms as `t` is before the read). Known residual error: a write that ends in the same ms after the read started, or in the last microsecond of the ms (its +1 µs moves it to the next ms), counts as before. `CREATE OR REPLACE` only: storage and adapters do not change, no replay.
- **Partial record indexes.** Partial indexes `context_item_record_idx` and `source_event_record_idx` (only the `record` rows) serve the record reads and record writes of Data received, so an environment with no records answers at once. Additive, no backfill.
- **Labels: "items", not "chunks".** The delivered and stale figures count every identified item (chunk and record) since the records release, so Usage ("Items delivered", "Turns by items delivered", the stale card), Health ("Items per turn") and the stale issue text say items. Figures that really are chunk-only (Documents, chunk numbers, "Never retrieved", documents delivered most) keep "chunks". No figure changes; the `chunks` fields of the API keep their name.
- **Data received shows calls and records.** **API change (additive):** `GET /api/environments/:environmentId/capabilities` adds `derived`: three rows that are not signals (no new enum value, no migration), `calls` (rows of `call_operation`), `record_reads` (`record` context items) and `record_writes` (`record` source events), each `{ id, name, side, present, lastSeen, unlockedBy }`. The page lists calls and record reads under "From the agent" and record writes under "From the ingestion" (a `data.write` span comes from the pipeline that writes the data). The source signal still counts a `data.write` span (the Health and Sources figures already read it from document events only), and its text now says so. The line of signals this version does not collect reads "Not collected by this version", and the ingestion entry says it is not a signal of its own (its spans count as index writes and source reads), so it no longer reads as a contradiction of the ingestion group.
- **`/turns/<trace id>` opens the first turn of the trace.** A bare 32-hex trace id in the turn URL answers `302` to the ref URL (`<trace id>-<root span id>`) of the earliest turn of that trace in the environment; a trace with no turn there is still `404`. Same tenant, project and environment isolation as the numeric id redirect.
- **Record reads.** A span that declares `ctxflow.data.source` and `ctxflow.data.record_ids` (with `ctxflow.data.record_versions` by position) gives one `record` context item per valid id (`item_ref` and `ctxflow.source_id` = `<source>/<id>`, no text or content hash), and its tool call is a `retrieval`, for ctxflow-shaped, GenAI `execute_tool` and MCP `tools/call` spans. `declared_c1` also keeps `ctxflow.data.source` and `ctxflow.data.kind`. **Upgrade note:** adapter `ctxflow` is now version 15 and `otel-genai` version 7, so every chain is replayed once after the deploy. **Fixture change:** in the SQL reference fixture `no_retrieval` was unavailable (no retrieval tool calls) and is now 0 for the agent with two low-confidence `no_retrieval` rows (turns without a read); the chunk counts of that fixture count `chunk` items only. **Effect:** an agent with a record tool is now an agent with retrieval, so its turns without any read get a low-confidence `no_retrieval`.
- **Records are no documents or chunks.** **API change:** the readers of document-shaped data count `chunk` items only, so a `record` item no longer appears in the project catalog (documents and chunks), in the document filter of Conversations, in the topics that name a conversation, in the documents delivered most, or in the chunk numbers of a turn (`chunkOrdinal` is `null` for a record). The titles and versions of a turn (`sourceTitle`, `version`) still cover records. A `record` item is delivered (it counts in the totals of Delivered and has its own lineage). An environment with chunks only answers exactly as before.
- **Declared titles (semconv 0.2.4).** The SDK can declare `ctxflow.conversation.title` and `ctxflow.source_title`, a new `gated` key type. With the project's «Store text» off, the ingest drops gated keys at any depth (top level, and inside filter values such as `retrieval.documents.{i}.document.metadata`) before the ledger, with no error. The adapters read the conversation title (trimmed, 1 to 256 code points); `conversation.title` keeps the last title declared, a span without one does not clear it. **API change (additive):** `title` on conversation summaries and the turn context, `conversationTitle` on tool calls, and `sourceTitle` (the last title declared for the `source_id` in the environment, else `null`) on `CatalogDocument`, the turn's context items, `SourceRow`, `NeverDocumentRow`, `NeverChunkRow`, the documents delivered most and the Health attention rows of a document. The values are raw; the UI names conversations and documents by the declared title when there is one. **Upgrade note:** a migration adds the nullable column, no backfill; no adapter version changes, since no ledger row before 0.2.4 can hold a title.
- **API change:** `NeverDocumentRow.indexName` is replaced by `indexCount` (one row per document, not per index). `SourceRow.versionFacts`, `CatalogDocument.versionsLookedUp` and `ItemLineage.versionsLookedUp` say which versions the ingestion read and whether they were looked up, so the UI shows one readable version label per source.
- UI: the turns of a conversation are a vertical thread; the turn page draws the lineage of its context (source, version, chunk, retrieval, answer); tables become cards below `md` and the Conversations filters move to a sheet; the API key dialog and the waiting Health page offer a prompt for a coding agent (it names the `OTEL_EXPORTER_OTLP_TRACES_*` variables, never the key).
- **Removed:** the `/design` showcase pages and their fixtures. `/ui-kit` exists only in development builds.
- Dependencies: `cross-spawn` forced to `>=7.1.0` (GHSA-ghv9-86vm-4v8m); `cn` removed.

- **Stable links after a replay.** Conversations and turns have a `ref` (`conversation.ref` = `base64url(sha256(environment_id || 0x00 || conversation_key))` cut to 16 bytes; `turn.ref` = `<trace_id>-<root_span_id>`) that is the same after the normalizer derives the data again, where the row ids are new. **API change:** `GET .../conversations/:conversationRef/turns`, `GET .../turns/:turnRef`, `.../neighbours` and `.../text` take the `ref`; a numeric id answers `404`. `ConversationSummary.ref`, `TurnSummary.ref`, `Omission.turnRef` / `conversationRef`, `ActionCall.turnRef` / `conversationRef` and the `turnRef` of the Health "failed tool" row are new; `ConversationContext.prevTurnId` / `nextTurnId` are replaced by `prevTurnRef` / `nextTurnRef`. The web routes use the ref, and `/conversations/<id>` and `/turns/<id>` answer 301 to the ref URL while the id exists. **Upgrade note:** a migration adds the columns and fills the existing rows with the same formula, no replay. The backfill takes an ACCESS EXCLUSIVE lock on `conversation` and `turn` and updates every row of both in one transaction, so run it when the normalizer is idle; the time grows with the number of turns. A guard in the migration fails it if row level security is not forced on both tables afterwards. Links shared before this release break at the first replay after it (their ids are gone) and cannot be recovered.

- Semconv synced to edge release 0.2.2 (`0c8f82d`): semconv version 0.2.2, and the usage briefs and the `rag-turn` golden follow the edge.
- **Removed: `docs/edge-quickstart.md`.** The vendored copy of the edge quickstart is gone, as the quickstart now lives on https://docs.ctxflow.sh/getting-started/quickstart/; the README and `.prettierignore` no longer mention it.
- `GET /v1/whoami` adds `environment.kind` (`development`, `staging`, `production` or `other`, from the environment slug, as the console does), so a client can warn that a key is not for production; `ctxflow-otel check` does. Additive: clients that ignore the field keep working, and a client must treat a missing `kind` (an older core) as unknown.
- **Fixed: a native tool that retrieves is a tool call in every count; failed retrievals get their own omission.** A LlamaIndex `FunctionTool` (or an MCP search tool flagged `ctxflow.retrieval.tool`) that returns items is merged into a call of kind `retrieval` that keeps its own name. Tools, `GET /api/environments/:environmentId/actions/calls`, "Calls per tool" and Usage skipped it (they counted kind `tool` only), while Health counted every row, the generic `retrieval` spans and `rerank` included ("8 of 118 calls failed" against 87 calls in Tools). One definition now: a tool call is a logical call (a client and server pair counts once) that has a row of kind `tool`, or of kind `retrieval` with a name of its own. It is judged on the whole call, so a pair whose client row is a tool and whose failing row is a generic `retrieval` span is one failed tool call. Health, Tools, Usage, the tools signal, the "Tool calls linked" metric, the failed-tool counts of Conversations and the turn detail use it, so the totals match. The chunks such a call returns stay delivered context. A failed generic `retrieval` span or `rerank` is no tool call: it is the new omission kind `retrieval_failed` ("Retrieval failed", visible even when the environment has only rerank calls), with its own figure "Failed retrievals" on Health, the issue "Failed retrieval" in Conversations, the red dot of the turn tab and its own part of the turn summary (`N retrievals failed`, apart from `N tools failed`). The turn summary counts a native retrieval tool as a tool. **Upgrade note:** a migration replaces the view `omission` (new branch `retrieval_failed`, `tool_failed` judged per call), with the same columns; the view `metric_m4` is replaced too: the metric now counts the logical calls that have a server row and a tool-call row (one per call), where it counted server rows of kind `tool`, so a retrieval tool with a name of its own is in it and Usage "Tool calls linked" covers the same server-side calls as Tools. **The "Tool calls linked" figure changes:** on the reference parity fixture it moves from 5/5 to 24/26 (the only fixture figure that changed: the MCP search calls of that fixture are retrieval tools with a name, they were outside the metric); the normalizer stage `ctxflow-core-tool-calls@1` changes the version tag, so every chain is replayed once after the deploy and the tools signal is recomputed for existing environments. The tool call of the turn detail has a new boolean `tool` (the same definition, for the UI). A turn whose only tool has no kind is low-confidence `no_retrieval`, as for any tool. Omission counts keyed by kind (`omissionsByKind`, `byKind`) have a new key `retrieval_failed`.
- **Removed: context usage judgement.** ctxflow no longer says whether the model used a retrieved chunk (the lexical overlap check `lexical-overlap-v1` gave false "unused" for paraphrases, summaries and other languages). It only states which chunks were **delivered to the model**: the items a retrieval or tool call of the turn returned (`context_item`), counted once per turn. Gone are the scorer, the usage computed from the stored text, the ingest of `ctxflow.usage` spans, the tables `usage_assessment` and `usage_unevaluated`, the index `evidence_event_usage_link_idx`, the view `metric_m8` and the usage metric and its scored and complete variants (with `unlinkedAssessments`), the omission kind `context_ignored` (and `usageAssessmentIds` of omission evidence), the "Unused context" issue, the `usage` of the turn detail, the `used` and `assessed` counters of the catalog, the usage badges and columns, the "usage not evaluated" state of the capabilities (`unevaluated`), and the conformance vectors `usage-*.json`. The usage signal stays in the signal list as not collected. `ctxflow.usage` spans from an SDK or collector before 0.2.2 are still accepted (`2xx`) and ignored: they are no tool call, retrieval or signal. **Upgrade note:** a migration drops those tables, index and view and recreates `consulted_item`, `metric_turn` and `omission` without the usage columns and branch (forward only; the data was derived and is not kept); the normalizer stage `ctxflow-core-usage@1` is gone, which changes the adapter tag, so every chain is replayed once after the deploy.
- Delivered context: `GET /api/environments/:environmentId/data/delivered` returns the chunks given to the model in a range: total, per turn, turns by chunks delivered (`0`, `1`, `2-3`, `4-6`, `7+`) and the documents delivered most. The Usage page shows it as the "Chunks delivered" card with that detail, Health shows "Chunks per turn", "chunks" being the identified items of every kind (chunk and record), counted once per turn, and the turn page lists the chunks delivered in the turn, with no verdict of use.
- Semconv synced to 0.2.1 (edge `fb4f3ce`): the `ctxflow.usage` attributes are marked deprecated and the `rag-turn` golden has no `ctxflow.usage` span.
- Semconv synced to edge `45680f8`: only the brief of `ctxflow.retrieval.tool` changes (a retrieval tool-call flag; it delivers no chunks).

- Sibling retrievals are one call: a manual `retrieval` span next to the retriever span of an OpenInference instrumentation that parents it to its own dispatcher (LlamaIndex `FunctionTool.acall`, not the current span) no longer gives two retrieval calls with every item twice. Retrievals named `retrieval` (never a named tool call, nor one with a pair or tool call id) under the same described parent (a tool call, or the turn root), same side, overlapping in time by at least 0.8 of their union and with exactly the same item content hashes (all items hashed) join, and then the tool call and the retrieval are one retrieval call as before. Different hashes, partial overlap, no hash or sequential repeats stay apart. Only the items of sibling-joined spans are matched by content hash (any rank); nested and cross-dialect merges still match by item ref. When the refs differ (source ids vs chunk ids) the best source's refs win, unless they repeat within the list (two chunks of one document) and the other source's are unique: then those are kept, so chunk-level joins still work. **Upgrade note:** adapter `openinference` is now version 6, so every chain is replayed once after the deploy.
- `GET /v1/whoami`: with only an API key (`Authorization: Bearer`), an integrator reads the project name, the environment name and the time of the newest event ingested for that environment (`null` before the first), to check that the key targets the environment they expect and that data arrives. `401` for a missing, malformed, unknown or revoked key, `503` when the database cannot be read. Read-only: it ingests nothing and does not touch `last_used_at`. `ctxflow-otel check` shows it.
- MCP tool calls no longer collapse into one per turn: a JSON-RPC id pairs the client and server sides only together with `mcp.session.id` (clients that open a session per call send id 2 every time); without a session id the sides are paired by the span tree. An MCP `tools/call` span without `gen_ai.operation.name` (client side of the Python SDK, name `MCP send tools/call <tool>`) is now a tool call, and `mcp.method.name` selects the OTel GenAI adapter. The turn page names a call from its server row, as the Tools view does. **Upgrade note:** adapter `otel-genai` is now version 6, so every chain is replayed once after the deploy.
- MCP 2.x client spans are now tool call rows, so remote calls of MCP SDK 2.x users have a client side: the "Turns rebuilt" metric is now measured for them, and a turn synthesized on the trace root that has client rows can now get a `no_retrieval` omission (low confidence when the turn has tool calls, see below). A plain tool call nested in a tool call of the same name and side (an agent framework's `execute_tool X` around `MCP send tools/call X`) is one call; a client call named only `MCP send tools/call` pairs with the server call it encloses; the failed-by-tool list names a call from its server row.
- Omission `no_retrieval` has a `confidence` (`high` | `low`; view only, nothing to recompute): a turn that used tools (kind `tool`) but no retrieval may be an action that needs no documents, so it is listed with low confidence (reason «The turn used tools but no retrieval») and not counted (summary, conversation and turn counters, Health). A turn with no tool call at all is still `high`. The omission list and the turn detail's `omissions` list them; the turn page shows the turn as «No retrieval call» with a «Low confidence» mark and the reason, neutral instead of the amber warning, and the turn's `omissionsByKind` does not count it.
- **Upgrade note:** «Store text» is on by default, also for every existing project. After this deploy, projects whose producers send text start storing it, kept 30 days. Switch it off per project on the project page to drop the content on arrival (the span is accepted, see below).

- Text leaves the customer by default: with the project's «Store text» on (default, also for existing projects) content attributes are stored apart from the ledger in `span_text` (RLS), capped at 64 KiB per attribute, 512 KiB and 256 rows per span and 10,000 rows per request; off, ingestion rejects content as before, before any write. Retention per project (30 days by default) with the scheduled `text:sweep`; metrics, hashes, ids and lineage stay. Settings on the project page (`PATCH /api/projects/:id/settings`).
- Turn text: `GET .../turns/:id/text` and the turn page show the prompt, the answer, each tool call's input, result and error, and each retrieved chunk's text, with a state when there is none (expired, over the cap, not received, Store text off).
- Semantic conventions synced with ctxflow-edge `d378030`: `ctxflow.custody.mode` (shown on Data received, `custodyMode` in capabilities) and `ctxflow.custody.applied` accepted; keyed values `k:<key id>:<hex>`; `db.query.text` and `db.statement` are content (stored with Store text on, rejected with it off).
- Hashes of different formats (plain sha256, keyed with another key id) are not comparable: source-state lineage gives `unknown` / `hash_not_comparable` (or compares versions for the pipeline), never a false stale.
- Worker retired: the Adapters page, the worker setup, the adapter endpoints (`/api/.../adapters`, `GET /api/adapters/signing-key`, `GET /v1/adapters`), the signing code and the adapter schema are removed; the old endpoints answer `410 Gone`. `CTXFLOW_ADAPTER_SIGNING_KEY` is no longer read (a deployment that still sets it boots; delete the secret). Observer events (`index.change`, `source.version`) are still ingested, no longer advertised. The tables `adapter` and `adapter_version` stay until a later migration.
- **API change:** `EnvironmentStatus.observers` (`GET /api/environments/:id/status` and the `status` of each row of `GET /api/projects/:id/environments`) is renamed `ingestion`, same shape. Copy: the ingest status and Data received name the ingestion; unlock texts point to the ctxflow SDK and the collector (content hash, usage, index writes and source reads) and the ingestion entry says the `ingest.*` spans count as index writes and source reads.
- Guide links are absolute URLs of `https://docs.ctxflow.sh`; the app no longer serves `/docs` and redirects the old paths (301). `markdown-it` removed.
- API key dialog: the SDK path first, custody off by default and no HMAC key; a Custody switch adds `CTXFLOW_CUSTODY` and `CTXFLOW_HMAC_KEY` (`openssl rand -hex 32`). The default collector snippet no longer claims it removes content.
- Custody key id: `ctxflow.custody.key_id` accepted (semconv synced with ctxflow-edge `dc18492`); every declared id is kept with its last-seen time in `environment.custody_keys`; `custodyKeys` in capabilities (ids of the last 7 days); Data received shows "Key configured" or warns "Different keys" when there are more.
- Flexible spec: an unknown `ctxflow.*` attribute key no longer rejects the request; it is left out and never stored. Known keys keep their type check (`400`) and custody is unchanged. New attribute limits (128 per span, event, link, resource and scope; keys up to 256 characters; value strings up to 8 KiB and lists up to 10,000 items) leave the excess out instead of rejecting; the 5 MB body cap stays a `413`. What is left out is counted per environment, returned as `ignoredAttributes` in capabilities and shown on Data received ("N attributes ignored in the last 7 days").
- **Removed: custody.** There is no custody mode: the text, ids and metadata arrive as the app sends them, and every hash is a plain sha256. Gone are `ctxflow.custody.*` and the `k:<key id>:<hex>` values from the semantic conventions (synced with ctxflow-edge), the custody key id and mode (`environment.custody_mode`, `environment.custody_keys`; `custodyMode` and `custodyKeys` of the capabilities response; the lines of Data received), the Custody switch of the key dialog, and the `hash_not_comparable` verdict (`hash_scheme` and `hashes_comparable` functions, `source_change_lag.unmeasurable_reason`): a migration drops them and lineage compares plain hashes. An old SDK that still sends `ctxflow.custody.*` has those keys ignored and counted.
- **Behaviour change:** with the project's «Store text» off, a span that carries content is now accepted (`200`): the content and the status message are dropped and no `span_text` row is written. Before it was rejected with `400`.
- The item content hash signal is filled from `ctxflow.retrieval.item_hashes`, or from the sha256 of the normalized text of `retrieval.documents.{i}.document.content`, which the ingest makes before it takes the text off the span (OpenInference without the SDK). Adapters: `ctxflow` v14, `openinference` v5 (the ledger is replayed). Replaying pre-release ledger data loses `content_hash` for spans that only had the custody HMAC attribute, and item refs change from `hmac:<hash>` to `hash:<hash>`. A producer-sent `ctxflow_core.*` attribute is ignored and counted, like an unknown `ctxflow.*` key.
- Login with GitHub (`GITHUB_CLIENT_ID`, `GITHUB_CLIENT_SECRET`, optional like Google); `/api/auth-providers` reports `{ google, github }`. An OAuth sign-up with an email the provider has not verified is refused, and invitations need a verified email.

## [0.2.0] - 2026-11-24

- Data side: four views (index health, source freshness, content never queried, coverage per signal). Coming in this release: they land before the tag.
- Lineage: index validity and source state per context item; `stale_context` omission; lineage in the turn detail and on chunk marks. Without the source observer (source signal) they show "not available", never a false zero.
- Adapters page (observers) with signed adapters in the control plane, signing-key and validate endpoints.
- Observer events `index.change` and `source.version` normalized into `index_event` and `source_event`.
- Not-available items grouped by the missing signal.
- Semantic conventions synced with ctxflow-edge 0.2.0.
- Turns the edge worker could not evaluate for lack of text (`ctxflow.usage.not_evaluated=no_text`): table `usage_unevaluated`, `unevaluated` on the usage capability, one line on the usage page with the link to `CTXFLOW_CUSTODY=collector`. They never count as assessed or used. Adapter `ctxflow` version 12.
- Index and source from the pipeline: `ingest.*` spans become `index_event` and `source_event` rows (`origin = pipeline`), joined to the retrieved items by id with the HMAC text hash as backup; source-state lineage compares versions when there is no hash; items with no id are stored and `not_verifiable`; GenAI retrieval spans carrying `ctxflow.retrieval.item_*` give context items. Adapter `ctxflow` version 13.
- `package.json` version 0.2.0. No container image: the core runs from this repository.
