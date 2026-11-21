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

Core modules (`ingest`, `ledger`, `normalize`, `reconcile`, `analytics`, `control`) are added under `server/` as directories with a pure-function interface, no in-memory state and Postgres as the integration point, so a module can later move to its own process.

## Run locally

Requires Node ≥ 24, pnpm 11 and Docker.

```sh
pnpm install
cp .env.example .env
docker compose up -d --wait postgres   # CTXFLOW_PG_PORT to change the host port
pnpm db:migrate                        # apply migrations
pnpm dev
curl localhost:3000/api/health         # {"status":"ok","db":"ok"}
```

## Auth

[Better Auth](https://better-auth.com) with the Drizzle adapter (ADR-004): email magic link, Google OAuth and the organization plugin (the org UI comes later). Handler at `/api/auth/*`; the session lives in an HttpOnly cookie. A global route middleware sends signed-out users to `/login` and signed-in users away from it.

| Variable                                   | Purpose                                                                                                        |
| ------------------------------------------ | -------------------------------------------------------------------------------------------------------------- |
| `NUXT_DATABASE_URL`                        | Postgres connection (also used by `drizzle-kit`)                                                               |
| `BETTER_AUTH_SECRET`                       | Required, 32+ characters, `openssl rand -base64 32` (checked at startup)                                       |
| `BETTER_AUTH_URL`                          | Public base URL of the app, e.g. `http://localhost:3000`                                                       |
| `GOOGLE_CLIENT_ID`, `GOOGLE_CLIENT_SECRET` | Optional. Without both, the Google button is hidden. Redirect URI: `$BETTER_AUTH_URL/api/auth/callback/google` |

No mail provider yet: `sendMagicLink` (`server/auth/send-magic-link.ts`) logs the link to the server console outside production and fails in production. Replace its body to plug a provider in. Magic-link tokens are stored hashed. Server code reads the session with `requireSession(event)`.

Better Auth rate limiting is in memory per process; with more than one replica it needs database storage.

After changing auth plugins, regenerate the schema with `npx @better-auth/cli generate`, then `pnpm db:generate && pnpm db:migrate`.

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
