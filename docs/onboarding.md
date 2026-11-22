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

Today the results are available through the API. The web UI shows projects, environments, keys and members. There are no conversation or turn endpoints yet.

The capabilities endpoint tells which signals (turns, identity, tools, context...) ctxflow has seen for an environment, when, with what coverage, and what unlocks the missing ones:

```sh
curl -H "Cookie: <session cookie>" \
  <core>/api/environments/<environmentId>/capabilities
```

The API uses the browser session cookie. The environment id is in the URL of the project page, or in `GET <core>/api/projects/<projectId>/environments`.
Data appears after a few seconds: the normalizer processes new traces in the background.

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

**Mail.** Sign-in links and invitations are sent by SMTP. In production the server refuses to start unless `CTXFLOW_SMTP_URL` (with `CTXFLOW_MAIL_FROM`) or `CTXFLOW_MAIL_TRANSPORT=log` is set. The `log` transport prints a startup warning: anyone who can read the server log can sign in with the links, so use it only for a local or self-hosted trial. If sending fails, the user sees "We could not send the sign-in email" and the cause is in the server log.
