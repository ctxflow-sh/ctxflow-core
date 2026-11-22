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

Today the results are available through the API (the web UI shows projects, environments, keys and members). The API uses your browser session cookie: sign in, then copy the session cookie from the browser developer tools (Application, Cookies): `better-auth.session_token` over http, `__Secure-better-auth.session_token` over https. Copy its name and value into the `Cookie` header. Ids are in the URL of the project page, or in `GET <core>/api/projects/<projectId>/environments`. Data appears a few seconds after ingestion: the normalizer works in the background.

List the conversations of an environment, newest first (the user id is shown as received):

```sh
curl -H "Cookie: <cookie name>=<cookie value>" \
  "<core>/api/environments/<environmentId>/conversations?limit=20"
# {"items":[{"id":12,"key":"...","agent":{"serviceName":"my-agent",...},"principalRef":"luis",
#            "firstSeen":"...","lastSeen":"...","turnCount":2}],"nextCursor":"..."}
```

List pages use `limit` (1-100) and `cursor`: pass the previous `nextCursor` to get the next page; it is `null` on the last page.

Turns of a conversation, in time order:

```sh
curl -H "Cookie: <cookie name>=<cookie value>" \
  "<core>/api/environments/<environmentId>/conversations/<conversationId>/turns"
```

One turn with its tokens, model, status, tool calls (`side` client or server, `kind`, `pairId` linking both sides of a call) and the context items they returned (`ref`, `score`, `declaredC1`, `hasContentHash`):

```sh
curl -H "Cookie: <cookie name>=<cookie value>" \
  "<core>/api/environments/<environmentId>/turns/<turnId>"
```

Which signals ctxflow has seen (turns, identity, tools, context...), when, with what coverage, and what unlocks the missing ones:

```sh
curl -H "Cookie: <cookie name>=<cookie value>" \
  "<core>/api/environments/<environmentId>/capabilities"
```

What the agent retrieves and uses, per project: the documents (grouped by the `source_id` of your C1 metadata) with how many times they were retrieved, in how many turns, in how many of those the answer used them, and the versions seen. A chunk counts once per turn, however many searches or reranks returned it. Add `environment`, `from` and `to` to narrow it:

```sh
curl -H "Cookie: <cookie name>=<cookie value>" \
  "<core>/api/projects/<projectId>/catalog/documents?environment=<environmentId>&limit=20"
# {"items":[{"sourceId":"kb/refunds","chunks":2,"retrieved":3,"turns":3,"used":1,"assessed":3,
#            "lastRetrievedAt":"...","versions":["v2"],"versionsCount":1}],"nextCursor":null,
#  "coverage":{"retrieved":6,"withoutSource":0}}

# chunks of one document (URL-encode the source id; unknownSource=true = items with no source_id)
curl -G -H "Cookie: <cookie name>=<cookie value>" \
  --data-urlencode "source=kb/refunds" \
  "<core>/api/projects/<projectId>/catalog/chunks"
```

`used` is the number of retrievals whose turn had overlap detected between the answer and the item (`lexical-overlap-v1`), and `assessed` the number that were checked at all. They need the edge worker (`usage`); without it they are 0. `coverage.withoutSource` counts retrievals whose documents declared no `source_id`. Never any content, only ids, versions and counts.

An environment, project or conversation of another organization answers `404`.

## Operator notes

Run the built server (`node .output/server/index.mjs`) with `NODE_ENV=production` and these variables:

| Variable                                   | Required  | Purpose                                                                                              |
| ------------------------------------------ | --------- | ---------------------------------------------------------------------------------------------------- |
| `NUXT_DATABASE_URL`                        | yes       | Postgres connection as the `ctxflow_app` role                                                        |
| `BETTER_AUTH_SECRET`                       | yes       | 32+ characters (`openssl rand -base64 32`)                                                           |
| `BETTER_AUTH_URL`                          | yes       | Public base URL of the server                                                                        |
| `CTXFLOW_SMTP_URL`                         | see mail  | SMTP connection, for example `smtps://user:pass@smtp.example.com:465`                                |
| `CTXFLOW_MAIL_FROM`                        | with SMTP | Sender address, for example `ctxflow@example.com`                                                    |
| `CTXFLOW_SMTP_ALLOW_PLAINTEXT`             | no        | `1` allows SMTP without TLS (local relays such as Mailpit). Default: `smtps://` or STARTTLS required |
| `CTXFLOW_MAIL_TRANSPORT`                   | no        | `log`: write emails (links) to the server log instead of sending. Trials only                        |
| `GOOGLE_CLIENT_ID`, `GOOGLE_CLIENT_SECRET` | no        | Enable Google sign-in. Redirect URI: `<core>/api/auth/callback/google`                               |

**Mail.** Sign-in links and invitations are sent by SMTP. A built server (`node .output/server/index.mjs`, whatever `NODE_ENV` is) refuses to start unless `CTXFLOW_SMTP_URL` (with `CTXFLOW_MAIL_FROM`) or `CTXFLOW_MAIL_TRANSPORT=log` is set. The `log` transport prints a startup warning: anyone who can read the server log can sign in with the links, so use it only for a local or self-hosted trial. If sending fails, the user sees "We could not send the sign-in email" and the cause is in the server log.
