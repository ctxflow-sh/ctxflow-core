<p align="center">
  <a href="https://ctxflow.sh">
    <img src=".github/assets/ctxflow-banner.png" alt="ctxflow.sh" width="720">
  </a>
</p>

<h3 align="center">Context observability for AI agents, end to end.</h3>

<p align="center">
  See what every agent retrieved, what it was given, what it did and whether its context was current,<br>
  from the source document to the answer. Built on OpenTelemetry.
</p>

<p align="center">
  <a href="https://github.com/ctxflow-sh/ctxflow-core/releases"><img src="https://img.shields.io/github/v/release/ctxflow-sh/ctxflow-core?label=release&color=27D3E0" alt="Latest release"></a>
  <a href="https://github.com/ctxflow-sh/ctxflow-core/pkgs/container/ctxflow-core"><img src="https://img.shields.io/badge/image-ghcr.io%2Fctxflow--sh%2Fctxflow--core-27D3E0" alt="Container image"></a>
  <a href="LICENSE"><img src="https://img.shields.io/badge/license-Elastic--2.0-blue" alt="License: Elastic License 2.0"></a>
  <a href="https://docs.ctxflow.sh"><img src="https://img.shields.io/badge/docs-docs.ctxflow.sh-27D3E0" alt="Documentation"></a>
</p>

<p align="center">
  <a href="https://ctxflow.sh"><b>Website</b></a> ·
  <a href="https://docs.ctxflow.sh"><b>Documentation</b></a> ·
  <a href="deploy/README.md"><b>Self-host</b></a> ·
  <a href="https://docs.ctxflow.sh/reference/changelogs/"><b>Changelog</b></a> ·
  <a href="https://app.ctxflow.sh"><b>Try the open beta</b></a>
</p>

---

## What is ctxflow?

ctxflow is an observability product for AI agents that work with retrieved context: RAG, tools and MCP servers. Your agent sends OpenTelemetry traces; ctxflow turns them into conversations and turns, and answers four questions about each turn:

- **Retrieved**: Every retrieval call with its chunks, their scores, their source document and its version.
- **Given**: The chunks delivered to the model in the turn, and those a rerank or select step left out.
- **Did**: Every tool call, client and server side, with its user, its status and its failures.
- **Current**: Whether each chunk was still in the index, and whether its source document was still the published version, at the moment of the retrieval.

ctxflow never polls your vector database, buckets or folders: it observes the processes that write and read your index. A figure whose input never arrived is shown as _not measured_, never as a false zero.

## What is in this repository

The ctxflow server, the same one that runs at [app.ctxflow.sh](https://app.ctxflow.sh). One service, one Postgres database:

| Part                | What it does                                                                                                                         |
| ------------------- | ------------------------------------------------------------------------------------------------------------------------------------ |
| **Ingestion**       | Receives OpenTelemetry traces over OTLP/HTTP (`POST /v1/traces`), from the ctxflow SDKs, the ctxflow collector or any OTLP producer. |
| **Evidence ledger** | Stores every span as it arrived, in an append-only ledger with a hash chain. Every view is rebuilt from it.                          |
| **Web app**         | Conversations, turns, retrievals, tool calls, documents, index health and usage.                                                     |
| **HTTP API**        | Typed API under `/api/v1`, with its OpenAPI document at `/api/v1/openapi.json`.                                                      |
| **Control plane**   | Organizations, projects, members, API keys and sign-in.                                                                              |

The code that runs in your agent (SDKs for Python, Node.js and PHP, the semantic conventions and the collector) is in **[ctxflow-edge](https://github.com/ctxflow-sh/ctxflow-edge)**, under Apache-2.0.

## Quickstart

**Hosted.** Sign in at [app.ctxflow.sh](https://app.ctxflow.sh), create a project and an API key, and follow the [quickstart](https://docs.ctxflow.sh/getting-started/quickstart/) to send your first trace.

**Self-hosted.** The image `ghcr.io/ctxflow-sh/ctxflow-core` (amd64 and arm64) and the compose kit in [`deploy/`](deploy/README.md) run ctxflow on one Linux server with Docker: Caddy with automatic TLS, the core, Postgres (or your managed Postgres) and daily backups to S3-compatible storage. To try it on your machine first, use the [local trial compose](deploy/README.md#local-trial) (Postgres and the core, no domain).

```sh
# the kit of the release (the same version as the image): ctxflow-deploy_<version>.tar.gz on the Releases page
tar xzf ctxflow-deploy_<version>.tar.gz && cd ctxflow-deploy
cp .env.example .env && chmod 600 .env
# edit .env: CTXFLOW_VERSION, CTXFLOW_DOMAIN, SMTP and the secrets (see deploy/README.md)
docker compose build backup && docker compose up -d --wait
curl https://<your domain>/api/v1/health   # {"status":"ok","db":"ok",...}
```

Each [release](https://github.com/ctxflow-sh/ctxflow-core/releases) also has the server binary (web app embedded) as `ctxflow_<version>_<os>_<arch>.tar.gz` (`.zip` on windows) for linux, darwin and windows on amd64 and arm64, and `SHA256SUMS`.

The runbook (requirements, managed Postgres, upgrades, backups and restore, secret rotation) is in [`deploy/README.md`](deploy/README.md). Then point your agent at your server, as the [quickstart](https://docs.ctxflow.sh/getting-started/quickstart/) shows.

## Standards, not lock-in

- **OpenTelemetry end to end.** OTLP/HTTP, standard `OTEL_*` variables, no proprietary protocol.
- **Keep your tracing stack.** Instrumentation that emits OpenInference, OTel GenAI or OpenLLMetry works as it is.
- **Your data, your server.** Self-hosted, the traces never leave your network.

---

**Using ctxflow? Start with the docs at [docs.ctxflow.sh](https://docs.ctxflow.sh/getting-started/quickstart/)**. The documents listed under Documentation below are the reference for operators and contributors. In this repo, [Getting started](docs/onboarding.md) covers sign-in, projects, API keys, sending traces and the operator settings (including email).

## Documentation

Everything below the quickstart is in these documents:

- [Getting started](docs/onboarding.md): sign-in, projects, API keys, sending traces and the operator settings.
- [Configuration](docs/configuration.md): every variable, the limits, sign-in and the background sweeps.
- [Internals](docs/internals.md): tenancy, ingestion, the read API, the evidence ledger, the read model and the metrics.
- [Contributing](CONTRIBUTING.md): layout, run locally, run in production, code quality, branches, releases and gates.
- [Self-hosting kit](deploy/README.md) and [the binary without Docker](deploy/binary.md).
- [The Go server](go/README.md) and [how it is layered](go/ARCHITECTURE.md).
- [The documentation site](https://docs.ctxflow.sh).

## Contributing

Contributions are welcome. Read [CONTRIBUTING.md](CONTRIBUTING.md) first: it explains the two licenses of this repository and the Contributor License Agreement. Report vulnerabilities as described in [SECURITY.md](SECURITY.md), never in a public issue. Everyone who takes part follows the [Code of Conduct](https://github.com/ctxflow-sh/.github/blob/main/CODE_OF_CONDUCT.md).

## License

The files under an `ee/` directory, and the files whose name contains `.ee.`, are under the [ctxflow Enterprise license](ee/LICENSE). Everything else is under the [Elastic License 2.0](LICENSE). Third-party components keep their own licenses ([licenses/](licenses/)).
