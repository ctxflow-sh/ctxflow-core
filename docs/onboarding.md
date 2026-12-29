# Getting started with ctxflow

From zero to your first traces in ctxflow. `<core>` is the base URL of your ctxflow server (for example `https://ctxflow.example.com`).

## 1. Sign in

Open `<core>/login`. Ways to sign in:

- **First visit to a new instance with password sign-in**: `<core>/login` opens `<core>/setup`. Enter your name, an email and a password (12 to 128 characters) to create the first administrator, who is signed in at once. The email must be one of the addresses in `CTXFLOW_INSTANCE_ADMINS` (any listed address may do it). With none configured, the page says so: set at least one, restart the service and press "Try again". Once the first user exists, `<core>/setup` goes to `<core>/login`.
- **Email and password**: shown when `CTXFLOW_AUTH_METHODS` includes `password`. With a mail transport configured, "Forgot password?" mails a link (valid 30 minutes, works once) that sets a new password and signs you in.
- **Email link**: enter your email. You receive a link that works once and expires in 5 minutes.
- **Google** and **GitHub**: each shown only when the operator configured it (see Operator notes).

The operator can require terms acceptance: with `CTXFLOW_LEGAL_TERMS_URL` set (and the other `CTXFLOW_LEGAL_*` variables), you tick "I agree to the Terms of Service and the Privacy Policy" before you can sign in.

## 2. Create your organization

On first sign-in ctxflow asks for an organization name. All projects, keys and members belong to it. With mail configured, you confirm your email before you can create one: the screen says so and sends the link again. Until you have an organization, the menu at the top right of that screen opens Account and Notifications and signs you out. You can invite teammates from `<core>/members`; they receive an email with a link (valid 48 hours). Each pending invitation has a "Copy link" action, and on an instance without mail the page also shows the link right after you invite: send it to them yourself. A new person opens the link, creates an account for the invited email (when password sign-in is on) and joins; someone with an account signs in as that email. With mail configured, the new account first confirms its email: a notification in the bell, the Account page and the invitation page offer to send the link again (valid 24 hours), and the invitation can be accepted once the email is confirmed. An instance admin (an email in `CTXFLOW_INSTANCE_ADMINS`, confirmed) can help a member who is locked out: the row menu of the member has "Create password reset link" (on an instance with password sign-in), which shows a link to copy and send, valid 30 minutes and single-use. It works without mail. With it the member sets a new password and is signed in, and their other sessions end. The link does not confirm the email. A member who signs in without a password has no link (the dialog says so).

## 3. Create a project and an environment

Open `<core>/projects` and create a project. It starts with three environments, always in this order: Development (`dev`), Staging (`staging`) and Production (`prod`). Add more on the project page. An environment is where data from one deployment of your agent goes, and each one has its own keys and its own views.

The project page shows the project id, the OTLP endpoint (with a copy button) and, for every environment, its id and links to its views (Conversations, Tools, Documents, Context quality).

## 4. Create an API key

Open the project page, find the environment and press **Create key** in its section. **The secret is shown once**: copy it now. If you lose it, revoke it and create another. Keys look like `ctx_xxxxxxxx_...`. The same dialog shows the settings with your key already filled in (see step 5): **From the SDK** (the default) or **Through your collector** (optional). There is also an **Open this environment** button that takes you to the Conversations view of that environment.

A key belongs to one environment only: it sends data there and downloads the prompts live there. Use one key per service or deployment so you can revoke them one by one.

## 5. Send traces

ctxflow receives OpenTelemetry traces over OTLP/HTTP. The minimum is the ctxflow SDK (`ctxflow-otel`) in your agent and in your ingestion pipeline, sending straight to ctxflow: nothing else to install in your network, and ctxflow never connects to your index or your sources (it learns about them from the ingestion spans the SDK sends). The ctxflow collector is optional: use it for third-party instrumentation or to keep the API key in one place. See the [SDK guide](https://docs.ctxflow.sh/instrument/python-sdk/) and the [collector guide](https://docs.ctxflow.sh/collector/deploy/).

- Endpoint: `<core>/v1/traces`
- Header: `Authorization: Bearer <key>`
- Body: protobuf or JSON, optionally gzip. Max 5 MB per request.

For an OpenTelemetry exporter, set:

```sh
export OTEL_EXPORTER_OTLP_TRACES_ENDPOINT=<core>/v1/traces
export OTEL_EXPORTER_OTLP_TRACES_HEADERS="Authorization=Bearer <key>"
export OTEL_EXPORTER_OTLP_PROTOCOL=http/protobuf
```

The OTLP endpoint is also shown on the project page and on the empty-project screen of every environment view.

**Text.** Message content (prompts, answers, retrieved chunks, tool inputs and results, error messages) is stored when the project's **Store text** setting is on, the default. It is kept apart from the evidence and deleted after the project's retention (30 days by default; set both on the project page). Metrics, hashes, ids and lineage stay after the text is deleted. With Store text off, the content is dropped on arrival: the request is accepted (`200`), the span is kept without it and no text is stored. The SDK sends the text, ids and metadata as they are and needs no key. If the data must not leave your network, run ctxflow [self-hosted](https://docs.ctxflow.sh/).

## 6. See the results in the web app

Open the project page and use the links of the environment, or the sidebar, which lists the views of the environment shown in the top bar (the one you opened last, on pages that belong to the organization). The bar shows the environment and one line with the state of its ingest: receiving, silent (no data for over 24 hours), rejected (a revoked or wrong key is still in use), waiting for data, or no key. Use the environment menu to switch environment or project. The keys and the other settings of the environment (ledger retention, name, deletion) are under **Environment settings** in the user menu at the bottom of the sidebar.

A new environment shows one of two screens instead of the views:

- **No data yet**: no key has been used. It shows the endpoint, the exporter settings and a link to this guide.
- **Waiting for the first trace**: a key exists, no span has arrived. The page asks again every few seconds and opens the data by itself, with a message, when the first span lands. Allow up to a minute after a turn ends (see "When data appears").

The views:

| View            | What you find                                                                                                                                                                                                                                                                                                                                                                                                      |
| --------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------ |
| Conversations   | Conversations of the environment, newest first, with filters by user, agent and dates (started in the range, or active in it), 20 per page. Open one to see its turns.                                                                                                                                                                                                                                             |
| Turn timeline   | Opens from a conversation. One tab per turn. The steps of the turn in time order: retrieval calls with their chunks (score, source and version, and a mark of whether the source was current, see "Is the context current?"), tool calls (client and server side) and tokens. The chunks are the context delivered to the model in the turn; with reranks or select steps, what each one discarded is shown apart. |
| Tools           | Tool calls per end user: calls, failures, remote and local calls, and the calls of each user. Calls with no user are in an explicit "unattributed" row. The user id is the one your agent sent, not verified.                                                                                                                                                                                                      |
| Documents       | The documents your agent retrieved (by `source_id`): times retrieved, turns, versions seen. Open one to see its chunks. The **Never retrieved** tab lists the indexed content no agent retrieved.                                                                                                                                                                                                                  |
| Context quality | The items (chunks and records) delivered to the model (total, per turn, turns by items delivered, documents delivered most), what each selection step discarded, the metrics retrievals with ids, tool calls linked, turns rebuilt and stale context and the omissions by kind, as counts over counts (see Metrics and Omissions below).                                                                           |
| Index           | Health of your index: source coverage of the live chunks, ID stability, adds and deletes per day, index lag (see "Data views" below). Needs index writes.                                                                                                                                                                                                                                                          |
| Sources         | Per source document: last version, when it changed, whether the index has it, and documents deleted in the source that are still indexed. Needs source reads.                                                                                                                                                                                                                                                      |
| Data received   | Every signal: what arrived, when it was first and last seen, and what each one unlocks. A signal that stopped arriving is marked.                                                                                                                                                                                                                                                                                  |

**"Not available".** A view never shows a 0 or a percentage it did not measure. When the environment has not received a signal a figure needs, the figure says "not available" and names the integration that unlocks it, for example retrieval ids Retrieval with IDs: "Retriever spans with document.id and score". Send that data and the figure appears; nothing else to configure. The signals:

| Signal          | Name               | Unlocked by                                                                                                                                                                 |
| --------------- | ------------------ | --------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `agent-turns`   | Turn               | Agent spans (`agent.turn` of the ctxflow SDK, OTel GenAI `invoke_agent`, OpenInference AGENT/CHAIN)                                                                         |
| `identity`      | Identity           | `session.id` / `gen_ai.conversation.id` and `user.id` on the spans (user filter, Tools)                                                                                     |
| `tools`         | Tools              | Tool spans (`execute_tool`, OpenInference TOOL, ctxflow SDK tool calls)                                                                                                     |
| `retrieval-ids` | Retrieval with IDs | Retriever spans with `document.id` and score                                                                                                                                |
| `item-metadata` | Item metadata      | `document.metadata` on the retriever spans (`ctxflow.source_id`, `ctxflow.source_version`)                                                                                  |
| `item-hash`     | Item content hash  | Item text hashes (`ctxflow.retrieval.item_hashes`) from the ctxflow SDK, or the collector for other libraries                                                               |
| `usage`         | Usage              | Not collected: the usage judgement was removed (`ctxflow.usage` spans are accepted and ignored)                                                                             |
| `index-writes`  | Index writes       | `ingest.upsert` spans of the ctxflow SDK in your ingestion, see [Ingestion](https://docs.ctxflow.sh/instrument/ingestion/)                                                  |
| `source-reads`  | Source reads       | `ingest.parse` spans of the ctxflow SDK in your ingestion (a `data.write` span, a record write, counts too), see [Ingestion](https://docs.ctxflow.sh/instrument/ingestion/) |

Ingestion and Target system are **not collected as signals of their own**: the Data received page shows them as such, not as "n/a". The ingestion spans count as index writes and source reads.

### Notifications

The bell in the top bar counts your unread notifications and shows a red dot when one of them is critical. It opens a panel with the ten first ones of the inbox. **View all**, or **Notifications** in the user menu, opens the page with the inbox, the archived ones and filters by severity and unread. Notifications are read in the web app only: an API key or an access token is refused.

**Read, archive and delete are yours alone**: they change nothing for other users. Most notifications are conditions, a state that is true now: it leaves every list as soon as it stops being true, and shows no time. **Archive** and **Delete** can be undone from the notice that stays for a few seconds. A deleted or archived condition does not come back while it is the same one: a quota notice stays hidden until next month, a license one until the date changes, a rebuild one until an upgrade needs a new rebuild, a version one until the next release or a change of its security advisories. The email one stays hidden, and you can still confirm your email from Account. A new one, for example the quota going from the warning to over, shows again as unread. A failed ledger verification is an event, with the time it happened; a repeated one of the same environment counts one more and is unread again.

| Notification               | Who sees it                                                              |
| -------------------------- | ------------------------------------------------------------------------ |
| Span quota                 | Every member of the organization                                         |
| License, data rebuild      | Instance administrators                                                  |
| Version of the server      | Instance administrators                                                  |
| Email not verified         | The user                                                                 |
| Failed ledger verification | Who started it; when a service key did, every member of the organization |

Three notifications **block**: a high or critical security advisory of the running version, an expired license (paid features are off) and the span cap (new data is refused). They cannot be archived or deleted. While one is true it shows as a banner under the top bar, read or not; there is one banner, for the first of them in that order, and it says how many more there are. An instance administrator with no active organization also sees the security one at the top of the set-up page. The version of the server is checked once a day: see [Version check](configuration.md#version-check).

An `info` or `warning` event is kept for 30 days after it last happened and a `critical` one for 90. At most 500 events are kept per organization, 200 for the instance and 100 personal ones per user, the oldest removed first. What you did with a condition is forgotten after 180 days without a change; a condition that is still true then shows as unread again.

## 7. Read the results through the API

The data the web views show is also available through the API. Every read endpoint below needs the permission `environment:read` and answers `404` for a project, environment or conversation of another organization.

### Authentication

The API is served under `<core>/api/v1`. The public OpenAPI spec is at `<core>/api/v1/openapi.json`: it lists only the endpoints that are done and public. Send a credential as `Authorization: Bearer <key>`. A credential works only on public endpoints. Create one on the **Credentials** page of the app (`<core>/credentials`):

- **Service key** (`ctxs_...`): belongs to the organization, for CI and other automation. It has a role (viewer, member or admin; never above the role of the person who creates it, else 403), can be limited to one project, and always expires: at most 90 days by default (the operator can set another maximum with `CTXFLOW_SERVICE_KEY_MAX_DAYS`). A key limited to one project cannot create projects or read the usage of the organization.
- **Personal access token** (`ctxp_...`): belongs to you, for your own scripts. It is fixed to one organization, acts with your current role there, and expires in 1 to 365 days.

The secret is shown once. Revoke a credential on the same page. These keys are not the ingest keys (`ctx_...`) of step 4, which send the data of one environment and download its live prompts.

```sh
curl -H "Authorization: Bearer <key>" "<core>/api/v1/projects"
```

The `ctxflow` binary also calls the API from a terminal. Sign in once with your browser, and later commands need no `--token`:

```sh
ctxflow login --api-url <core>
ctxflow projects list
```

With no browser on the computer, or to use a key, read it from a file: `ctxflow login --with-token --api-url <core> < token.txt`.

The other commands, where the key is stored and what takes precedence over it are in [API client](../go/README.md#api-client).

A Bearer request that has no session cookie is not subject to the origin check of mutating requests. The web app uses its session cookie on the same endpoints. In the browser console you can call `fetch("/api/v1/...")` with it. With `curl`, copy the HttpOnly cookie from the developer tools (Application, Cookies, `<core>`): `ctxflow.session_token` over `http`, `__Secure-ctxflow.session_token` over `https`, sent as `-H "Cookie: <cookie name>=<cookie value>"`.

The examples below use `-H "Authorization: Bearer <key>"`.

### Where the ids are

- **Project id**: shown on the project page (`<core>/projects`, open the project), with a copy button, and in its URL (`<core>/projects/<projectId>`). The environment views have the environment id in the URL too (`<core>/projects/<projectId>/environments/<environmentId>/conversations`).
- **Environment id**: shown on the same page, in the list of environments, with a copy button. The API gives it too: `GET <core>/api/v1/projects/<projectId>/environments` returns the environments in creation order (Development, Staging, Production, then yours), each with its `id` and `slug`. The web app lists them in the same order.

```sh
curl -H "Authorization: Bearer <key>" "<core>/api/v1/projects/<projectId>/environments"
```

### When data appears

Data is not instant. The SDK (or the collector) sends spans after the turn ends. Then ctxflow ingests them: the same request writes them to the ledger and to the `span` tables. Conversations and turns are not stored: they are computed when you read, so they show as soon as the spans are ingested. Expect a few seconds after the agent finishes, because the sender exports in batches.

To check what has arrived, ask the capabilities endpoint. It lists every signal, plus calls, record reads and record writes (`derived`). An empty environment has every signal `present: false`, and each missing signal says what unlocks it (`unlockedBy`) and where the guide explains it (`docsPath`):

| Field                                          | Meaning                                                                                                                                                                      |
| ---------------------------------------------- | ---------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `present`, `firstSeen`, `lastSeen`, `coverage` | Whether the signal arrived, when, and over how many units (null when it has no denominator)                                                                                  |
| `collected`                                    | `false` for ingestion and target system: this version never records them                                                                                                     |
| `state`                                        | `active`, `stopped` (identity to item content hash seen, then silent while turns keep arriving: last seen over 7 days before the last turn), `never_seen` or `not_collected` |
| `stoppedDaysAgo`                               | Days between the signal's `lastSeen` and the last turn; only when `stopped`                                                                                                  |
| `emitsOnChange`                                | `true` for index writes and source reads: they arrive only when the ingestion runs, so a quiet ingestion is not a stopped one                                                |
| `unlockedBy`, `docsPath`                       | What unlocks an absent signal, and the guide on the docs site (`https://docs.ctxflow.sh/...`); null while the signal is present                                              |
| `unlocks`                                      | Metrics, omission kinds and views that need the signal: `{ kind, id, label }`                                                                                                |

The response has a `derived` list too, with three rows that are no S-signal: `calls` (HTTP, database and MCP calls), `record_reads` and `record_writes`, each `{ id, name, side, present, lastSeen, unlockedBy }`. The Data received page shows them in the group of their `side` (`agent` or `ingestion`).

```sh
curl -H "Authorization: Bearer <key>" "<core>/api/v1/environments/<environmentId>/capabilities"
# {"environmentId":"...",
#  "signals":[{"signal":"source-reads","name":"Source reads","present":false,
#   "firstSeen":null,"lastSeen":null,"coverage":null,"unlockedBy":"ingest.parse spans of the ctxflow SDK ...",
#   "collected":true,"state":"never_seen","stoppedDaysAgo":null,"emitsOnChange":true,
#   "docsPath":"https://docs.ctxflow.sh/instrument/ingestion/",
#   "unlocks":[{"kind":"metric","id":"stale-context","label":"..."},{"kind":"view","id":"sources","label":"Source freshness"}]}, ...]}
```

If the agent turns signal stays absent after a minute, the spans did not arrive (check the key, the endpoint and the collector log).

### Conversations, turns and turn detail

List the conversations of an environment, newest first (the user id is shown as received):

```sh
curl -H "Authorization: Bearer <key>" \
  "<core>/api/v1/environments/<environmentId>/conversations?from=2026-11-01T00:00:00Z&to=2026-12-01T00:00:00Z&limit=20"
# {"items":[{"id":12,"key":"...","agent":{"id":"my-agent","name":"my-agent"},"principalRef":"alice",
#            "firstSeen":"...","lastSeen":"...","turnCount":2}],"nextCursor":"..."}
```

`from` (inclusive) and `to` (exclusive) are required, ISO 8601 with `Z` or an offset. Optional filters, which combine: `user` (the user id as received), `agent` (numeric agent id). `dateMode` says what the dates bound: `started` (default) the first time the conversation was seen, `active` any activity in the range. The agents of an environment, for the `agent` filter:

```sh
curl -H "Authorization: Bearer <key>" "<core>/api/v1/environments/<environmentId>/agents?from=2026-11-01T00:00:00Z&to=2026-12-01T00:00:00Z"
# [{"id":"my-agent","name":"my-agent"}]
```

List pages use `limit` (1-100, default 50) and `cursor`: pass the previous `nextCursor` to get the next page; it is `null` on the last page.

Turns of a conversation, in time order (`conversationRef` is the `ref` of the conversation from the list, not its numeric `id` and not its `key`; a `ref` is the same after the core derives the data again, an `id` is not, and an `id` in the path answers `404`):

```sh
curl -H "Authorization: Bearer <key>" \
  "<core>/api/v1/environments/<environmentId>/conversations/<conversationRef>/turns"
```

One turn with its tokens, model, status, tool calls (`side` client or server, `kind`, `pairId` linking both sides of a call), the context items they returned (`ref`, `score`, `declaredSource`, `hasContentHash`) and its `omissions` (see below):

```sh
curl -H "Authorization: Bearer <key>" \
  "<core>/api/v1/environments/<environmentId>/turns/<turnRef>"
```

To see what a rerank or a select step discarded, send it as a tool call with `ctxflow.tool.kind` `rerank` or `select`: what it passed on in `ctxflow.retrieval.item_*`, what it received in `ctxflow.selection.input_ids` or `input_hashes` (with `input_scores` and `input_metadata`), and optionally `ctxflow.selection.name` and `reason`. The turn then has `selections`, a `delivery` state on each context item, and `delivered`, `retrievedItems`, `deliveredItems` and `retrievedComplete`. A step that says only what it kept has what it discarded inferred when that is possible (`basis: inferred`). `GET <core>/api/v1/environments/<environmentId>/data/selections` sums what the steps declared, by step and reason, over at most 30 days.

Two turn fields need a note:

- `status` is the status of the turn span: `ok`, `error` or `unset`. A turn that finished without an error is `ok`, also when the instrumentation left the OpenTelemetry status unset (most libraries do). `unset` only shows for a span with no end time yet. A turn whose tool failed is still `ok` when your code did not mark the turn span as an error: the failure is on the tool call (`toolCalls[].status`) and shows as a `tool_failed` omission. Set the status of the turn span if you want the turn itself to read `error`.
- `closed` is reserved for a future "no more spans of this trace are expected" mark. It is always `false` today; ignore it. A turn is complete when its spans stopped arriving (about a minute after the end of the turn), not when `closed` says so.

The text of a turn (prompt, answer, the input, result and error of each tool call, the text of each retrieved chunk), each with a `state`: `stored`, `truncated` (only data stored by earlier versions: part of the text is missing, cut or with whole messages left out), `expired`, `over_cap` (only data stored by earlier versions: left out by their limits of texts per span or per request), `not_received`, `not_shown` (stored, but left out by a bound of the response), `no_text` (the message held no text) or `not_found` (the input does not tell the question, or the model only called tools). A `not_found` text has a `reason`: `answered` (the model already replied to the last message of the person), `no_person`, `no_role` (the messages name no role), `cut_after` or `cut_before` (lost with the cut part of the input), and, for the answer of a step whose model call only called tools and that has no `output.value` of its own, or only a framework's message dump there, `tool_calls_only`:

```sh
curl -H "Authorization: Bearer <key>" \
  "<core>/api/v1/environments/<environmentId>/turns/<turnRef>/text"
```

### Metrics

Metrics of an environment. Every metric is a numerator over a denominator; the `ratio` is only a convenience and is `null` when the denominator is 0.

```sh
curl -H "Authorization: Bearer <key>" \
  "<core>/api/v1/environments/<environmentId>/metrics?from=2026-11-01T00:00:00Z&to=2026-12-01T00:00:00Z&agent=3"
# {"environmentId":"...","range":{"from":"...","to":"..."},"agentId":3,
#  "metrics":[{"id":"retrievals-with-ids","label":"...","unit":"retrieval calls","definition":"...","status":"available",
#              "numerator":3,"denominator":4,"ratio":0.75,"reason":null}, ...]}
```

Query: `from` (inclusive) and `to` (exclusive) are required, ISO 8601 with a time zone offset or `Z`, on the start time of the turn (a missing bound, or `from` not before `to`, is `400`); `agent` (optional), the numeric agent id (`agent.id` of the conversations list; an agent of another environment answers `404`).

| Id                    | What it counts (numerator / denominator)                                                                                                   | Unit            |
| --------------------- | ------------------------------------------------------------------------------------------------------------------------------------------ | --------------- |
| `retrievals-with-ids` | Retrieval calls that returned at least one item with an id / all retrieval calls                                                           | retrieval calls |
| `tool-calls-linked`   | Tool calls seen by the **server** whose turn names a conversation and a user / all of them                                                 | tool calls      |
| `turns-rebuilt`       | Turns whose remote client tool calls all have a server twin and whose context items are all resolved / all agent turns                     | turns           |
| `stale-context`       | Retrieved items whose source was deleted or had another hash when retrieved (stale) / items whose source state is known (current or stale) | retrieved items |

Notes:

- **Tool calls linked is the share of server-seen tool calls tied to a user and a conversation.** It counts **calls the server saw only** (a client and server pair counts once; a tool that returns retrieved items is a tool call). A tool that runs inside your agent process and sends no span from a server (for example a client-only function tool) is a client call and is not in tool calls linked: with only such calls tool calls linked is `0` of `0`. tool calls linked is about calls the server side saw and could tie to a user and a conversation.
- **Stale context is the stale-context rate, and it has a coverage.** Items whose state is `unknown` or `ambiguous` are never counted as current or stale: they are in `coverage` (see "Is the context current?"). Its `status` is `available` (every item has a known state), `partial` (the figures cover the known items only) or `unavailable` (no item has a known state: no figure, never 0). It needs retrieval ids and source reads; index writes and `ctxflow.source_hash` raise the share of known items.
- **`unavailable`.** A metric whose signals are missing in the environment comes with `"status":"unavailable"`, `numerator`, `denominator` and `ratio` as `null`, and a `reason` that names the missing signal and what unlocks it. It is never `0`. `retrievals-with-ids` is unavailable only when the environment has recorded no retrieval call at all. An available metric with denominator 0 has `ratio: null` and a `reason`.

### Omissions

What a turn shows it lacks. There are four kinds today. Each comes with a reason and the ids of the evidence behind it. One more kind of the architecture (`unattributed`) is not computed.

| Kind               | Definition                                                                                                                                                                                                                                                                                                                             | Needs                                                                                                 |
| ------------------ | -------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- | ----------------------------------------------------------------------------------------------------- |
| `no_retrieval`     | An agent turn with no retrieval call, of an agent that makes retrieval calls in the environment, and no remote client call without a server twin (that call could have been the retrieval). A turn that used tools but no retrieval is listed with `confidence: low` (it may be an action that needs no documents) and is not counted. | agent turns turn, tools tools, and retrieval calls in the environment                                 |
| `tool_failed`      | A tool call, client or server side, with status `error`; a tool that returns retrieved items (a native or MCP search tool) is a tool call. The client and the server call of one pair count once.                                                                                                                                      | tools tools                                                                                           |
| `retrieval_failed` | A retrieval call that is no tool call (the generic retrieval span of a framework or SDK, or a rerank or select step) with status `error`, client or server side. One per call; a call is either `tool_failed` or `retrieval_failed`.                                                                                                   | agent turns turns, and retrieval calls recorded                                                       |
| `stale_context`    | A retrieved item whose source was deleted (`source_deleted`) or had another hash than the item (`hash_mismatch`) when it was retrieved. Items with an unknown or ambiguous state are not counted.                                                                                                                                      | retrieval ids retrieval with ids, source reads source reads, and at least one item with a known state |

**Availability.** A kind whose signals are missing is `unavailable` with a `reason`. It is never counted as 0, and its rows are not listed (without the signals they would be false: with no retrieval recorded, every turn would lack one). `no_retrieval` also needs retrieval calls to exist in the environment.

Summary of the kinds, with the count of each in the slice (`count` is `null` when the kind is unavailable):

```sh
curl -H "Authorization: Bearer <key>" \
  "<core>/api/v1/environments/<environmentId>/omissions/summary?from=2026-11-01T00:00:00Z&to=2026-12-01T00:00:00Z"
# {"environmentId":"...","range":{...},"agentId":null,
#  "kinds":[{"kind":"no_retrieval","label":"...","definition":"...","status":"available","count":2,"reason":null}, ...]}
```

The list, newest first:

```sh
curl -H "Authorization: Bearer <key>" \
  "<core>/api/v1/environments/<environmentId>/omissions?from=2026-11-01T00:00:00Z&to=2026-12-01T00:00:00Z&kind=tool_failed&limit=20"
# {"items":[{"turnId":7,"turnRef":"<trace id>-<span id>","conversationId":2,"conversationRef":"...","agentId":3,"occurredAt":"...","kind":"tool_failed",
#   "subject":"pair:...","reasonCode":"tool_error","reason":"...","confidence":"high",
#   "evidence":{"toolCallIds":[5],"contextItemIds":[],"evidenceIds":[41,42]}}],
#  "nextCursor":null,"unavailable":[{"kind":"...","reason":"..."}]}
```

Both take `from`, `to` and `agent` as in Metrics; the list also takes `kind` (`no_retrieval`, `tool_failed`, `retrieval_failed` or `stale_context`), `limit` and `cursor`. The omissions of one turn are also inside its detail (`omissions`), for the available kinds only. Every omission has `confidence`: `high`, or `low` when the evidence allows another reading. Low-confidence omissions appear in the list and in the turn detail, but not in the counts (summary, conversation and turn counters, Health). There is no per-conversation omissions endpoint.

### Is the context current? (chunk validity, source state)

For each chunk the agent retrieved, ctxflow says whether the document it came from was still the published one at the moment of the retrieval. It does this at read time from what your instrumented ingestion reports (see [Ingestion](https://docs.ctxflow.sh/instrument/ingestion/)): the chunks it writes to the index (**index writes**, index writes) and the versions of the documents it reads (**source reads**, source reads). ctxflow never connects to your index or your sources. Without these spans every chunk is `unknown`: ctxflow never guesses. A change made outside the instrumented ingestion is not seen.

**The mark of a chunk** (turn detail, and `lineage` in the API) has two parts:

- **Source state (stale context)**, the main mark:
  - `current`: the hash of the chunk equals the hash the source published at that time (`hash_match`).
  - `stale`: the source had been deleted (`source_deleted`) or its hash differed from the chunk's (`hash_mismatch`).
  - `ambiguous`: the retrieval fell inside the uncertainty window of the change (`within_poll_window`), or in a gap that a resync closes (`resync_gap`), or several sources or indexes disagree (`multiple_sources`, `multiple_indexes`). It may have been current or stale.
  - `unknown`: ctxflow lacks something to judge. The reason says what: no `ctxflow.source_id` on the item (`no_source_id`), no `ctxflow.source_hash` (`no_item_hash`), no read of the source was seen before the retrieval (`source_not_observed`), the source read has a version but no hash of the original (`source_level_versions_only`), the source read has no hash (`no_published_hash`), no source reads at all (`no_source_signal`) or no start time for the retrieval (`no_retrieval_time`).
- **Index validity (chunk validity)**, a second label: "in the index at that time", "removed from the index before", "not yet indexed", or "index state ambiguous". It is separate from stale context: a chunk can be in the index and still stale against its source.

**The stale context card** (Context quality view and `stale-context` in `/metrics`) shows the share of stale items over the items with a known state. Next to it, always, the coverage: how many items are known, how many are **ambiguous**, and how many are unknown, split by reason. The card is `available` when every item is known, `partial` when some are not (the rate covers the known ones only), and `n/a` when none is known (no rate, never 0 %). "C6 on 3 of 5 sources" counts the sources with at least one known item. Items retrieved before the first source read stay unknown; only later retrievals can be judged.

**`stale_context`** is the omission made of the stale items: one per turn and chunk, with `source_deleted` or `hash_mismatch` as reason. It is `unavailable` until at least one item has a known state.

What to send to unlock each part:

| You want                                                           | You need                                                                                                                                                         |
| ------------------------------------------------------------------ | ---------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| Any stale context verdict, the stale context card, `stale_context` | source reads: the ctxflow SDK in your ingestion (`ingest.parse`), and `ctxflow.source_id` and `ctxflow.source_version` on the retrieved items                    |
| A hash to compare (otherwise `no_item_hash`)                       | `ctxflow.source_hash` on the retrieved items, see [Source identity](https://docs.ctxflow.sh/instrument/retrieval/#source-identity) (the SDK ingestion writes it) |
| Whether the chunk was in the index (chunk validity)                | index writes: the ctxflow SDK in your ingestion (`ingest.upsert`)                                                                                                |

### Actions per user

Tool calls of the agent grouped by the user its turns name (`user.id`). One action is one logical call: the client and the server call of one pair count once. Retrieval, rerank and select calls are not actions. Needs tools (tools); the user needs identity, otherwise calls go to the `unattributed` bucket, never dropped. Query: `from`, `to`, `agent` as in Metrics, plus `limit` and `cursor`.

```sh
curl -H "Authorization: Bearer <key>" "<core>/api/v1/environments/<environmentId>/actions/users?from=2026-11-01T00:00:00Z&to=2026-12-01T00:00:00Z&limit=20"
# {"items":[{"userRef":"alice","calls":5,"failures":1,"remoteCalls":3,"localCalls":2,"lastCallAt":"..."}],
#  "nextCursor":null,"summary":{"totals":{...},"users":1,"byTool":[{"toolName":"write_note","calls":5,"failures":1}]},
#  "unattributed":{"calls":0,...},"unavailable":null}
```

The calls themselves, newest first. `user=<id>` keeps one user, `unattributed=true` the calls with no user (both together answer `400`):

```sh
curl -H "Authorization: Bearer <key>" "<core>/api/v1/environments/<environmentId>/actions/calls?from=2026-11-01T00:00:00Z&to=2026-12-01T00:00:00Z&user=alice&limit=20"
# {"items":[{"id":5,"toolName":"write_note","status":"error","remote":true,"sides":["client","server"],
#            "userRef":"alice","agentId":3,"conversationId":2,"conversationRef":"...","turnId":7,"turnRef":"...","conversationKey":"...","occurredAt":"..."}],
#  "nextCursor":null,"unavailable":null}
```

When the tool calls were not received, `unavailable` carries the reason and no number is a 0.

### Data views

Four views read the index writes and source reads of your instrumented ingestion (index writes, source reads) and what the agent retrieved (retrieval ids). They are per environment, like `/metrics`, with the required range `from` (inclusive) and `to` (exclusive), ISO 8601 (a missing bound is `400`). The daily series covers the range, cut to its last 366 days. Every response echoes the range it applied (`range: { from, to, defaulted, label }`).

Every figure is `{ status, value, reason, unlockedBy, docsPath }`. `status` is `available`, `partial` (the value may be off: `reason` says why) or `unavailable` (`value: null`; `unlockedBy` and `docsPath` say what to add). A missing signal is never a 0. Ratios come as `{ numerator, denominator, ratio }`.

| View            | Endpoint                                                            | Needs                                              | Figures                                                                                                                                         |
| --------------- | ------------------------------------------------------------------- | -------------------------------------------------- | ----------------------------------------------------------------------------------------------------------------------------------------------- |
| Index health    | `GET /api/v1/environments/<environmentId>/data/index-health`        | index writes (lag also `ingest.parse` spans)       | `coverage` (declared source per index and total), `idStability` (per `id_mode`), `daily` (adds, updates and deletes per day), `lag` (see below) |
| Sources         | `GET .../data/sources?cursor&limit`                                 | source reads (the index columns also index writes) | `totals`, and one row per source: version, `hash`, `level`, `op`, `lastChangedAt`, `liveChunks`, `indexUpToDate`, `deletedStillIndexed`         |
| Never retrieved | `GET .../data/never-retrieved?level=documents\|chunks&cursor&limit` | retrieval ids and index writes                     | `result.value`: `guard`, `total`, and the page of documents or chunks                                                                           |
| Data received   | `GET .../capabilities`                                              | none                                               | see "When data appears"                                                                                                                         |

```sh
curl -H "Authorization: Bearer <key>" "<core>/api/v1/environments/<environmentId>/data/index-health?from=2027-01-01T00:00:00Z&to=2027-02-01T00:00:00Z"
# {"environmentId":"...","asOf":"...","range":{"from":"2027-01-01T00:00:00.000Z","to":"2027-02-01T00:00:00.000Z","defaulted":false,"label":"..."},
#  "coverage":{"indexes":[{"indexName":"kb_chunks","level":"content-hashes","liveChunks":120,
#     "coverage":{"status":"available","value":{"numerator":114,"denominator":120,"ratio":0.95},"reason":null,"unlockedBy":null,"docsPath":null}}],
#    "total":{...}},
#  "idStability":{"status":"available","value":[{"idMode":"deterministic","stability":{...}}],...},
#  "daily":{"status":"available","value":{"range":{...},"total":42,"peak":15,
#     "days":[{"day":"2027-01-15","inserts":10,"updates":3,"deletes":2,"total":15,"baselines":0}]},...},
#  "lag":{"status":"available","value":{
#     "fromChange":{"status":"available","value":{"medianSeconds":42,"p95Seconds":180,"maxS":300,"measured":12},...},
#     "fromRead":{"status":"available","value":{"medianSeconds":8,"p95Seconds":20,"maxS":31,"measured":4},...},
#     "initialLoad":0,"pending":{"count":1,"oldestAgeS":3600}},...}}
```

The lag is the time until a new version of a source is first written to an index: a source hash (else a version label) not written before for that source and index within retention. Ingesting the same version again is not a change. The first write is the end of the first `ingest.upsert` that did not fail. An upsert counts when it names its source (with or without chunk ids), or when its chunk ids lead to the `ingest.chunk` span that declared them. A hash not written before is a change even when its version label was already written without a hash. The two measures are never mixed:

- `fromChange`: from `ctxflow.source_modified_at` on the `ingest.parse` span (when the source changed) to the first write. It is the only measure of how long the index was out of date.
- `fromRead`: from the start of the first `ingest.parse` of the version to the first write, only for changes without `ctxflow.source_modified_at`. It is pipeline time.
- `initialLoad`: changes made before the first write of their index. They are not in `fromChange`.
- `pending`: versions read in the range and not written, with the age of the oldest. A failed write is pending too.

A negative time is not measured. ID stability is `unavailable` without text hashes. `level` (`N1`, `N2`) is kept for data from the retired observers. With no re-ingestion of an unchanged version in the range, it is `unavailable`, not 0 or 100 %.

```sh
curl -H "Authorization: Bearer <key>" "<core>/api/v1/environments/<environmentId>/data/sources?from=2027-01-01T00:00:00Z&to=2027-02-01T00:00:00Z&limit=20"
# {"environmentId":"...","range":{...},"sort":"deleted_indexed_first",
#  "totals":{"observed":{"status":"available","value":50,...},"changedInRange":{...},
#            "deletedStillIndexed":{...},"indexBehind":{...}},
#  "items":[{"sourceName":"policies","sourceId":"politicas/vacaciones","version":"9f2c...","hash":"9f2c...",
#            "level":"content-hashes","op":"delete","lastChangedAt":"...","firstObservedAt":"...",
#            "liveChunks":{"status":"available","value":3,...},
#            "indexUpToDate":{...},"deletedStillIndexed":{"status":"available","value":true,...}}],
#  "nextCursor":null}
```

The order is: deleted in the source but still indexed, then index behind the source, then the latest change. `lastChangedAt` ignores baselines (`resync`); it is `null` when only baselines exist, and `firstObservedAt` is shown instead. `hash` is `null` when the source read had no hash, and `indexUpToDate` is then `unknown`.

```sh
curl -H "Authorization: Bearer <key>" "<core>/api/v1/environments/<environmentId>/data/never-retrieved?from=2027-01-01T00:00:00Z&to=2027-02-01T00:00:00Z&level=documents"
# {"environmentId":"...","range":{...},"result":{"status":"partial","reason":"...","value":{
#   "guard":{"matchRate":{"numerator":9,"denominator":10,"ratio":0.9},"retrievalIdCoverage":{...},"complete":false},
#   "total":{"numerator":30,"denominator":120,"ratio":0.25},
#   "page":{"level":"documents","items":[{"sourceId":"kb/old-faq","indexName":"kb_chunks","liveChunks":4,
#       "neverRetrievedChunks":4,"fullyNeverRetrieved":true,"inIndexSince":"..."}],"nextCursor":null}}, ...}}
```

A document is listed when at least one of its live chunks was never retrieved in the range. `level=chunks` lists chunks (`chunkId`, `indexName`, `sourceId`, `version`, `inIndexSince`). `sourceId: null` is the "unknown source" row: live chunks that declare no `source_id`. **The guard**: if the ids the agent retrieved do not match the chunk ids of the index (`guard.matchRate`), the list would be wrong, so with a rate of 0 the figure is `unavailable` ("the retriever does not return the `chunk_id`") and below 100 % it is `partial`.

### Consulted catalog

What the agent retrieves, per project: the documents (grouped by the `source_id` of your declared source metadata) with how many times they were retrieved, in how many turns, and the versions seen. A chunk counts once per turn, however many searches, reranks or select steps returned it. Add `environment`, `from` and `to` to narrow it:

```sh
curl -H "Authorization: Bearer <key>" \
  "<core>/api/v1/projects/<projectId>/catalog/documents?environment=<environmentId>&limit=20"
# {"items":[{"sourceId":"kb/refunds","chunks":2,"retrieved":3,"turns":3
#            "lastRetrievedAt":"...","versions":["v2"],"versionsCount":1}],"nextCursor":null,
#  "coverage":{"retrieved":6,"withoutSource":0}}

# chunks of one document (URL-encode the source id; unknownSource=true = items with no source_id)
curl -G -H "Authorization: Bearer <key>" \
  --data-urlencode "source=kb/refunds" \
  "<core>/api/v1/projects/<projectId>/catalog/chunks"
```

`coverage.withoutSource` counts retrievals whose documents declared no `source_id`. Never any content, only ids, versions and counts. The core states which chunks were retrieved in the turn, and how often a selection step left each one out (`filteredOut` and `filteredMostlyBy` on the chunks); it does not judge whether the model used them.

## Operator notes

Run `ctxflow serve` (the Docker image does it by default) with these variables. It listens on `PORT` (default 3000) and `HOST` (default all interfaces). The full list of variables is in the [configuration reference](configuration.md).

| Variable                                                   | Required   | Purpose                                                                                                                                                            |
| ---------------------------------------------------------- | ---------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------ |
| `CTXFLOW_DATABASE_URL`                                     | yes        | Postgres connection as the `ctxflow_app` role                                                                                                                      |
| `CTXFLOW_AUTH_SECRET`                                      | yes        | 32+ characters (`openssl rand -base64 32`)                                                                                                                         |
| `CTXFLOW_BASE_URL`                                         | yes        | Public base URL of the server                                                                                                                                      |
| `CTXFLOW_SERVICE_KEY_MAX_DAYS`                             | no         | Most days a service key may live (1 to 36500); unset = 90. See Authentication                                                                                      |
| `CTXFLOW_AUTH_METHODS`                                     | no         | Comma-separated `password` and `magic-link`; unset = `password`, plus `magic-link` when mail is configured. `magic-link` needs mail                                |
| `CTXFLOW_SMTP_URL`                                         | see mail   | SMTP connection, for example `smtps://user:pass@smtp.example.com:465`                                                                                              |
| `CTXFLOW_MAIL_FROM`                                        | with SMTP  | Sender address, for example `ctxflow@example.com`                                                                                                                  |
| `CTXFLOW_SMTP_ALLOW_PLAINTEXT`                             | no         | `1` allows SMTP without TLS (local relays such as Mailpit). Default: `smtps://` or STARTTLS required                                                               |
| `CTXFLOW_MAIL_TRANSPORT`                                   | no         | `log`: write emails (links) to the server log instead of sending. Trials only                                                                                      |
| `CTXFLOW_GOOGLE_CLIENT_ID`, `CTXFLOW_GOOGLE_CLIENT_SECRET` | no         | Enable Google sign-in. Redirect URI: `<core>/api/auth/callback/google`                                                                                             |
| `CTXFLOW_GITHUB_CLIENT_ID`, `CTXFLOW_GITHUB_CLIENT_SECRET` | no         | Enable GitHub sign-in. Authorization callback URL of the GitHub OAuth app: `<core>/api/auth/callback/github`                                                       |
| `CTXFLOW_TRUSTED_IP_HEADER`                                | no         | Behind a reverse proxy: header your proxy sets with the client IP (see Reverse proxy)                                                                              |
| `CTXFLOW_DATABASE_MIGRATION_URL`                           | migrations | Postgres connection as the owner role `ctxflow`, for `ctxflow migrate`, and for `serve` in its default `auto` mode, which does not start without it (see Database) |

**Mail.** Sign-in links and invitations are sent by SMTP. With `magic-link` in `CTXFLOW_AUTH_METHODS`, the server refuses to start unless `CTXFLOW_SMTP_URL` (with `CTXFLOW_MAIL_FROM`) or `CTXFLOW_MAIL_TRANSPORT=log` is set; without it, mail is optional and invitations are created but not sent: the members page shows the link to copy and send by hand. When `CTXFLOW_AUTH_METHODS` is unset, the email link is on exactly when mail is configured. The `log` transport prints a startup warning: anyone who can read the server log can sign in with the links, so use it only for a local or self-hosted trial. On an instance with `CTXFLOW_SIGNUP=open`, new people create their account at `<core>/register` (a password, an email link, Google or GitHub); with a mail transport the password account must confirm its email. `/login` never creates an account. The sign-in link is sent after the answer: if sending fails, the cause is in the server log (the page still says the link was sent).

**Database and migrations.** With its default `CTXFLOW_UPGRADE_MODE=auto` (image and binary) `ctxflow serve` applies the migrations as the owner role (`CTXFLOW_DATABASE_MIGRATION_URL`) before it starts. With `schema-manual` or `manual` it does not: run them yourself as the owner role, not as `ctxflow_app`, before the first start and after every upgrade (after an upgrade that changes the projection, also `ctxflow span rebuild`):

```sh
CTXFLOW_DATABASE_MIGRATION_URL=postgres://ctxflow:<owner password>@<host>:5432/ctxflow ctxflow migrate
```

The roles must exist first. They need a Postgres superuser once (or, on PostgreSQL 16+, an admin with `CREATEROLE`, `CREATEDB` and `BYPASSRLS`, as the admin role of many managed providers): `ctxflow` (owner, `NOSUPERUSER NOBYPASSRLS`), `ctxflow_app` (`LOGIN`, the role of `CTXFLOW_DATABASE_URL`) and the three `NOLOGIN BYPASSRLS` roles `ctxflow_key_resolver`, `ctxflow_chain_scanner` and `ctxflow_purger`, all granted to the owner. With `docker compose` this happens on the first start of an empty volume (`docker/initdb/01-roles.sh`); on any other Postgres run `ctxflow bootstrap-roles` as the admin (`CTXFLOW_ADMIN_URL`, `CTXFLOW_OWNER_PASSWORD`, `CTXFLOW_APP_PASSWORD`; the image command is the same). A migration that needs a missing role stops with a message that names it. The migrations also create the `btree_gin` extension: it is part of the PostgreSQL contrib package, and some managed services need it allow-listed first (for example `azure.extensions` on Azure). Details: README, "Database roles". The upgrade modes: README, "Upgrades".

**Behind a reverse proxy.** The sign-in rate limit counts requests per client address. By default the address is the socket address, so behind a proxy every user shares the proxy's address and one bucket: a few sign-ins from different people can lock each other out. Set `CTXFLOW_TRUSTED_IP_HEADER` to the name of a header that your proxy sets with the client IP and **replaces** when a client sends it (for example `x-real-ip`). Do not set it when no such proxy exists: a client could then choose its own address.
