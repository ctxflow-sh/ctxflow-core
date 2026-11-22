# Getting started with ctxflow

From zero to your first traces in ctxflow. `<core>` is the base URL of your ctxflow server (for example `https://ctxflow.example.com`).

## 1. Sign in

Open `<core>/login`. Two ways:

- **Email link**: enter your email. You receive a link that works once and expires in 5 minutes.
- **Google**: shown only when the operator configured Google (see Operator notes).

## 2. Create your organization

On first sign-in ctxflow asks for an organization name. All projects, keys and members belong to it. You can invite teammates from `<core>/members`; they receive an email with a link (valid 48 hours).

## 3. Create a project and an environment

Open `<core>/projects` and create a project. It starts with default environments (Development, Staging and Production). An environment is where data from one deployment of your agent goes.

## 4. Create an API key

Open the project page, pick the environment and create an API key. **The secret is shown once**: copy it now. If you lose it, revoke it and create another. Keys look like `ctx_xxxxxxxx_...`.

## 5. Send traces

ctxflow receives OpenTelemetry traces over OTLP/HTTP.

- Endpoint: `<core>/v1/traces`
- Header: `Authorization: Bearer <key>`
- Body: protobuf or JSON, optionally gzip. Max 5 MB per request.

For an OpenTelemetry exporter, set:

```sh
export OTEL_EXPORTER_OTLP_TRACES_ENDPOINT=<core>/v1/traces
export OTEL_EXPORTER_OTLP_TRACES_HEADERS="Authorization=Bearer <key>"
export OTEL_EXPORTER_OTLP_PROTOCOL=http/protobuf
```

Message content (prompts, tool inputs and outputs) is never accepted: a request that carries it is rejected with `400` and nothing is stored.

## 6. See the results

Today the results are available through the API (the web UI shows projects, environments, keys and members). Every read endpoint below needs the permission `environment:read` and answers `404` for a project, environment or conversation of another organization.

### Authentication

The API uses your browser session cookie. Read tokens for scripts are not available yet (planned). Until then:

- **In the browser** (simplest): sign in, open any page of `<core>`, open the developer console and call `fetch` with the same session, for example `await (await fetch("/api/environments/<environmentId>/metrics")).json()`.
- **With `curl`**: the cookie is HttpOnly, so the console cannot read it. Copy it from the developer tools (Application, Cookies, `<core>`). The name depends on the protocol: `better-auth.session_token` over `http`, `__Secure-better-auth.session_token` over `https`. Send it as `-H "Cookie: <cookie name>=<cookie value>"`.

The examples below use `<cookie>` for that `<cookie name>=<cookie value>` pair.

### Where the ids are

- **Project id**: shown on the project page (`<core>/projects`, open the project), with a copy button, and in its URL (`<core>/projects/<projectId>`).
- **Environment id**: shown on the same page, in the list of environments, with a copy button. The API gives it too: `GET <core>/api/projects/<projectId>/environments` returns the environments in creation order (Development, Staging, Production, then yours), each with its `id` and `slug`.

```sh
curl -H "Cookie: <cookie>" "<core>/api/projects/<projectId>/environments"
```

### When data appears

Data is not instant. The collector and the edge worker send spans after the turn ends (the worker waits about 8 seconds for the last spans of a turn to arrive, the "settle" time). Then ctxflow ingests them and the normalizer builds turns in the background: normally within a few seconds of ingestion; a periodic sweep runs every minute and picks up whatever the first pass missed. So expect up to about a minute after the agent finishes before conversations and turns are complete, and the usage data (`used`, `assessed`, `no overlap detected`) comes last because it needs the worker.

To check what has arrived, ask the capabilities endpoint. It lists signals S1 to S11 with `present`, `firstSeen`, `lastSeen` and `coverage`. An empty environment has every signal `present: false`, and each missing signal says what unlocks it (`unlockedBy`):

```sh
curl -H "Cookie: <cookie>" "<core>/api/environments/<environmentId>/capabilities"
# {"environmentId":"...","signals":[{"signal":"S1","name":"Turn","present":true,"firstSeen":"...",
#   "lastSeen":"...","coverage":{"numerator":4,"denominator":4},"unlockedBy":null}, ...]}
```

If S1 stays absent after a minute, the spans did not arrive (check the key, the endpoint and the collector log). If S4 is present but S7 (Usage) is not, the edge worker is missing or the SDK sent no text to it.

### Conversations, turns and turn detail

List the conversations of an environment, newest first (the user id is shown as received):

```sh
curl -H "Cookie: <cookie>" \
  "<core>/api/environments/<environmentId>/conversations?limit=20"
# {"items":[{"id":12,"key":"...","agent":{"id":3,"serviceName":"my-agent",...},"principalRef":"luis",
#            "firstSeen":"...","lastSeen":"...","turnCount":2}],"nextCursor":"..."}
```

List pages use `limit` (1-100, default 50) and `cursor`: pass the previous `nextCursor` to get the next page; it is `null` on the last page.

Turns of a conversation, in time order (`conversationId` is the numeric `id`, not the `key`):

```sh
curl -H "Cookie: <cookie>" \
  "<core>/api/environments/<environmentId>/conversations/<conversationId>/turns"
```

One turn with its tokens, model, status, tool calls (`side` client or server, `kind`, `pairId` linking both sides of a call), the context items they returned (`ref`, `score`, `declaredC1`, `hasContentHash`) and its `omissions` (see below):

```sh
curl -H "Cookie: <cookie>" \
  "<core>/api/environments/<environmentId>/turns/<turnId>"
```

Two turn fields need a note:

- `status` is the status of the turn span itself, as OpenTelemetry defines it: `ok`, `error` or `unset`. `unset` is the default and means the instrumentation did not set a status; it does **not** mean success or failure. A turn whose tool failed is still `unset` when your code did not mark the turn span as an error: the failure is on the tool call (`toolCalls[].status`) and shows as a `tool_failed` omission. Set the status of the turn span if you want the turn itself to read `error`.
- `closed` is reserved for a future "no more spans of this trace are expected" mark. It is always `false` today; ignore it.

### Metrics

Usage metrics of an environment. Every metric is a numerator over a denominator; the `ratio` is only a convenience and is `null` when the denominator is 0.

```sh
curl -H "Cookie: <cookie>" \
  "<core>/api/environments/<environmentId>/metrics?from=2026-11-01T00:00:00Z&to=2026-12-01T00:00:00Z&agent=3"
# {"environmentId":"...","range":{"from":"...","to":"..."},"agentId":3,
#  "metrics":[{"id":"M3","label":"...","unit":"retrieval calls","definition":"...","status":"available",
#              "numerator":3,"denominator":4,"ratio":0.75,"reason":null}, ...],
#  "unlinkedAssessments":{"numerator":0,"denominator":9}}
```

Query (all optional): `from` (inclusive) and `to` (exclusive), ISO 8601 with a time zone offset or `Z`, on the start time of the turn (`from` must be before `to`, else `400`); `agent`, the numeric agent id (`agent.id` of the conversations list; an agent of another environment answers `404`). On a large environment always send a time range.

| Id            | What it counts (numerator / denominator)                                                                                                                     | Unit            |
| ------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------ | --------------- |
| `M3`          | Retrieval calls that returned at least one item with an id / all retrieval calls                                                                             | retrieval calls |
| `M4`          | **Server** tool calls whose turn names a conversation and a user / all server tool calls                                                                     | tool calls      |
| `M5`          | Turns whose remote client tool calls all have a server twin and whose context items are all resolved / all agent turns                                       | turns           |
| `M8`          | Scored items with overlap detected between the item text and the answer / scored items linked to a retrieved item, in turns with a complete usage assessment | scored items    |
| `M8_SCORED`   | Items the usage evaluator scored / all context items of the turn, in turns with a complete usage assessment                                                  | context items   |
| `M8_COMPLETE` | Turns whose usage assessment reports all the retrievals / turns with a usage assessment                                                                      | turns           |

Notes:

- **M4 counts server tool calls only.** A tool that runs inside your agent process and sends no span from a server (for example a client-only function tool) is a client call and is not in M4: with only such calls M4 is `0` of `0`. M4 is about calls the server side saw and could tie to a user and a conversation.
- **M8 says "overlap detected", never "ignored".** The check is `lexical-overlap-v1` (3-grams, threshold 0.2); how well it matches a human judgment is unknown. `unlinkedAssessments` counts scored items with no retrieved item behind them; they are not in M8.
- **`unavailable`.** A metric whose signals are missing in the environment comes with `"status":"unavailable"`, `numerator`, `denominator` and `ratio` as `null`, and a `reason` that names the missing signal and what unlocks it. It is never `0`. `M3` is unavailable only when the environment has recorded no retrieval call at all. An available metric with denominator 0 has `ratio: null` and a `reason`.

### Omissions

What a turn shows it lacks. There are three kinds today. Each comes with a reason and the ids of the evidence behind it. Two more kinds of the architecture (`stale_context`, `unattributed`) are not computed.

| Kind              | Definition                                                                                                                                                                                                        | Needs                                                     |
| ----------------- | ----------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- | --------------------------------------------------------- |
| `context_ignored` | A retrieved item scored by `lexical-overlap-v1` whose text does **not overlap** the answer, in a turn with a complete usage assessment. Read it as "no overlap detected", not as proof that the agent ignored it. | S4 retrieval with ids, S7 usage                           |
| `no_retrieval`    | An agent turn with no retrieval call, of an agent that makes retrieval calls in the environment, and no remote client call without a server twin (that call could have been the retrieval).                       | S1 turn, S3 tools, and retrieval calls in the environment |
| `tool_failed`     | A tool call, client or server side, with status `error`. The client and the server call of one pair count once.                                                                                                   | S3 tools                                                  |

**Availability.** A kind whose signals are missing is `unavailable` with a `reason`. It is never counted as 0, and its rows are not listed (without the signals they would be false: with no retrieval recorded, every turn would lack one). `no_retrieval` also needs retrieval calls to exist in the environment.

Summary of the kinds, with the count of each in the slice (`count` is `null` when the kind is unavailable):

```sh
curl -H "Cookie: <cookie>" \
  "<core>/api/environments/<environmentId>/omissions/summary?from=2026-11-01T00:00:00Z&to=2026-12-01T00:00:00Z"
# {"environmentId":"...","range":{...},"agentId":null,
#  "kinds":[{"kind":"context_ignored","label":"...","definition":"...","status":"available","count":2,"reason":null}, ...]}
```

The list, newest first:

```sh
curl -H "Cookie: <cookie>" \
  "<core>/api/environments/<environmentId>/omissions?kind=tool_failed&limit=20"
# {"items":[{"turnId":7,"conversationId":2,"agentId":3,"occurredAt":"...","kind":"tool_failed",
#   "subject":"pair:...","reasonCode":"tool_error","reason":"...",
#   "evidence":{"toolCallIds":[5],"contextItemIds":[],"usageAssessmentIds":[],"evidenceIds":[41,42]}}],
#  "nextCursor":null,"unavailable":[{"kind":"...","reason":"..."}]}
```

Both take `from`, `to` and `agent` as in Metrics; the list also takes `kind` (`context_ignored`, `no_retrieval` or `tool_failed`), `limit` and `cursor`. The omissions of one turn are also inside its detail (`omissions`), for the available kinds only. There is no per-conversation omissions endpoint.

### Consulted catalog

What the agent retrieves and uses, per project: the documents (grouped by the `source_id` of your C1 metadata) with how many times they were retrieved, in how many turns, in how many of those the answer used them, and the versions seen. A chunk counts once per turn, however many searches or reranks returned it. Add `environment`, `from` and `to` to narrow it:

```sh
curl -H "Cookie: <cookie>" \
  "<core>/api/projects/<projectId>/catalog/documents?environment=<environmentId>&limit=20"
# {"items":[{"sourceId":"kb/refunds","chunks":2,"retrieved":3,"turns":3,"used":1,"assessed":3,
#            "lastRetrievedAt":"...","versions":["v2"],"versionsCount":1}],"nextCursor":null,
#  "coverage":{"retrieved":6,"withoutSource":0}}

# chunks of one document (URL-encode the source id; unknownSource=true = items with no source_id)
curl -G -H "Cookie: <cookie>" \
  --data-urlencode "source=kb/refunds" \
  "<core>/api/projects/<projectId>/catalog/chunks"
```

`used` is the number of retrievals whose turn had overlap detected between the answer and the item (`lexical-overlap-v1`), and `assessed` the number that were checked at all. They need the edge worker (`usage`); without it they are 0. `coverage.withoutSource` counts retrievals whose documents declared no `source_id`. Never any content, only ids, versions and counts.

## Operator notes

Run the built server (`node .output/server/index.mjs`) with `NODE_ENV=production` and these variables:

| Variable                                   | Required   | Purpose                                                                                              |
| ------------------------------------------ | ---------- | ---------------------------------------------------------------------------------------------------- |
| `NUXT_DATABASE_URL`                        | yes        | Postgres connection as the `ctxflow_app` role                                                        |
| `BETTER_AUTH_SECRET`                       | yes        | 32+ characters (`openssl rand -base64 32`)                                                           |
| `BETTER_AUTH_URL`                          | yes        | Public base URL of the server                                                                        |
| `CTXFLOW_SMTP_URL`                         | see mail   | SMTP connection, for example `smtps://user:pass@smtp.example.com:465`                                |
| `CTXFLOW_MAIL_FROM`                        | with SMTP  | Sender address, for example `ctxflow@example.com`                                                    |
| `CTXFLOW_SMTP_ALLOW_PLAINTEXT`             | no         | `1` allows SMTP without TLS (local relays such as Mailpit). Default: `smtps://` or STARTTLS required |
| `CTXFLOW_MAIL_TRANSPORT`                   | no         | `log`: write emails (links) to the server log instead of sending. Trials only                        |
| `GOOGLE_CLIENT_ID`, `GOOGLE_CLIENT_SECRET` | no         | Enable Google sign-in. Redirect URI: `<core>/api/auth/callback/google`                               |
| `CTXFLOW_TRUSTED_IP_HEADER`                | no         | Behind a reverse proxy: header your proxy sets with the client IP (see Reverse proxy)                |
| `DATABASE_MIGRATION_URL`                   | migrations | Postgres connection as the owner role `ctxflow`, only for `pnpm db:migrate` (see Database)           |

**Mail.** Sign-in links and invitations are sent by SMTP. A built server (`node .output/server/index.mjs`, whatever `NODE_ENV` is) refuses to start unless `CTXFLOW_SMTP_URL` (with `CTXFLOW_MAIL_FROM`) or `CTXFLOW_MAIL_TRANSPORT=log` is set. The `log` transport prints a startup warning: anyone who can read the server log can sign in with the links, so use it only for a local or self-hosted trial. If sending fails, the user sees "We could not send the sign-in email" and the cause is in the server log.

**Database and migrations.** The server does not migrate by itself. Before the first start, and after every upgrade, run the migrations from a checkout of the repository (it needs `pnpm install`), as the owner role, not as `ctxflow_app`:

```sh
DATABASE_MIGRATION_URL=postgres://ctxflow:<owner password>@<host>:5432/ctxflow pnpm db:migrate
```

The roles must exist first. They need a Postgres superuser once: `ctxflow` (owner, `NOSUPERUSER NOBYPASSRLS`), `ctxflow_app` (`LOGIN`, the role of `NUXT_DATABASE_URL`) and the two `NOLOGIN BYPASSRLS` roles `ctxflow_key_resolver` and `ctxflow_chain_scanner`, both granted to the owner. With `docker compose` this happens on the first start of an empty volume (`docker/initdb/01-roles.sh`); on any other Postgres run that script as the superuser (`POSTGRES_USER`, `POSTGRES_DB`, `PGHOST`, `PGPASSWORD` set, and `CTXFLOW_OWNER_PASSWORD`, `CTXFLOW_APP_PASSWORD`). A migration that needs a missing role stops with a message that names it. Details: README, "Database roles".

**A warning in migration 0004 is harmless.** On a fresh database `pnpm db:migrate` prints PostgreSQL notices from migration `0004_api_key_rls` such as `no privileges could be revoked` or `no privileges were granted`. They come from a grant order that migration `0011_resolver_acl` corrects right after, and it checks the result (it fails if the function is still open to everyone). If `pnpm db:migrate` ends without an error, the database is correct. The 0004 file is not edited, because databases that already applied it must keep the same history.

**Behind a reverse proxy.** The sign-in rate limit counts requests per client address. By default the address is the socket address, so behind a proxy every user shares the proxy's address and one bucket: a few sign-ins from different people can lock each other out. Set `CTXFLOW_TRUSTED_IP_HEADER` to the name of a header that your proxy sets with the client IP and **replaces** when a client sends it (for example `x-real-ip`). Do not set it when no such proxy exists: a client could then choose its own address.
