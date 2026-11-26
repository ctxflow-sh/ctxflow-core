# Changelog

Release notes for the product (v0.2) are in the docs repository: `docs/changelog.md` in ctxflow-docs. This file lists only what changes in this repository.

## [Unreleased]

- **Upgrade note:** «Store text» is on by default, also for every existing project. After this deploy, projects whose producers send text (an SDK without custody) start storing it, kept 30 days. Switch it off per project on the project page to keep rejecting content as before.

- Text leaves the customer by default (ADR-014): with the project's «Store text» on (default, also for existing projects) content attributes are stored apart from the ledger in `span_text` (migration `0041_span_text`, RLS), capped at 64 KiB per attribute, 512 KiB and 256 rows per span and 10,000 rows per request; off, ingestion rejects content as before, before any write. Retention per project (30 days by default) with the scheduled `text:sweep` (Node and Workers); metrics, hashes, ids and lineage stay. Settings on the project page (`PATCH /api/projects/:id/settings`).
- Turn text: `GET .../turns/:id/text` and the turn page show the prompt, the answer, each tool call's input, result and error, and each retrieved chunk's text, with a state when there is none (expired, over the cap, not received, Store text off).
- Semantic conventions synced with ctxflow-edge `d378030`: `ctxflow.custody.mode` (shown on Data received, `custodyMode` in capabilities) and `ctxflow.custody.applied` accepted; keyed values `k:<key id>:<hex>`; `db.query.text` and `db.statement` are content (stored with Store text on, rejected with it off).
- Hashes of different formats (plain sha256, keyed with another key id) are not comparable: lineage C6 gives `unknown` / `hash_not_comparable` (or compares versions for the pipeline), never a false stale (migration `0042_hash_format`).
- Worker retired (ADR-013, M13 T11): the Adapters page, the worker setup, the adapter endpoints (`/api/.../adapters`, `GET /api/adapters/signing-key`, `GET /v1/adapters`), the signing code and the adapter schema are removed; the old endpoints answer `410 Gone`. `CTXFLOW_ADAPTER_SIGNING_KEY` is no longer read (a deployment that still sets it boots; delete the secret). Observer events (`index.change`, `source.version`) are still ingested, no longer advertised. The tables `adapter` and `adapter_version` stay until a later migration.
- **API change:** `EnvironmentStatus.observers` (`GET /api/environments/:id/status` and the `status` of each row of `GET /api/projects/:id/environments`) is renamed `ingestion`, same shape. Copy: the ingest status and Data received name the ingestion; unlock texts point to the ctxflow SDK and the collector (S6, S7, S9, S10) and S8 says the `ingest.*` spans count as S9 and S10.
- Guide links are absolute URLs of `https://docs.ctxflow.sh`; the app no longer serves `/docs` and redirects the old paths (301). `markdown-it` removed.
- API key dialog (ADR-014, M13 T12): the SDK path first, custody off by default and no HMAC key; a Custody switch adds `CTXFLOW_CUSTODY` and `CTXFLOW_HMAC_KEY` (`openssl rand -hex 32`). The default collector snippet no longer claims it removes content.
- Custody key id: `ctxflow.custody.key_id` accepted (semconv synced with ctxflow-edge `dc18492`); every declared id is kept with its last-seen time in `environment.custody_keys` (migration `0043_custody_keys`); `custodyKeys` in capabilities (ids of the last 7 days); Data received shows "Key configured" or warns "Different keys" when there are more.
- Flexible spec (ADR-015, M13 T14): an unknown `ctxflow.*` attribute key no longer rejects the request; it is left out and never stored. Known keys keep their type check (`400`) and custody is unchanged. New attribute limits (128 per span, event, link, resource and scope; keys up to 256 characters; value strings up to 8 KiB and lists up to 10,000 items) leave the excess out instead of rejecting; the 5 MB body cap stays a `413`. What is left out is counted per environment (migration `0044_ignored_attributes`), returned as `ignoredAttributes` in capabilities and shown on Data received ("N attributes ignored in the last 7 days").
- Login with GitHub (`GITHUB_CLIENT_ID`, `GITHUB_CLIENT_SECRET`, optional like Google); `/api/auth-providers` reports `{ google, github }`. An OAuth sign-up with an email the provider has not verified is refused, and invitations need a verified email.

## [0.2.0] - 2026-11-24

- Data side: four views (index health, source freshness, content never queried, coverage per signal). Coming in this release: they land before the tag.
- Lineage: C4 index validity and C6 source state per context item; `stale_context` omission; lineage in the turn detail and on chunk marks. Without the source observer (S10) they show "not available", never a false zero.
- Adapters page (observers) with signed adapters in the control plane, signing-key and validate endpoints.
- Observer events `index.change` and `source.version` normalized into `index_event` and `source_event`.
- Not-available items grouped by the missing signal.
- Semantic conventions synced with ctxflow-edge 0.2.0 (`server/semconv`).
- Turns the edge worker could not evaluate for lack of text (`ctxflow.usage.not_evaluated=no_text`): table `usage_unevaluated` (migration `0038`), `unevaluated` on the S7 capability, one line on the usage page with the link to `CTXFLOW_CUSTODY=collector`. They never count as assessed or used. Adapter `ctxflow` version 12.
- Index and source from the pipeline (ADR-013): `ingest.*` spans become `index_event` and `source_event` rows (`origin = pipeline`, migration `0040`), joined to the retrieved items by id with the HMAC text hash as backup; C6 compares versions when there is no hash; items with no id are stored and `not_verifiable`; GenAI retrieval spans carrying `ctxflow.retrieval.item_*` give context items. Adapter `ctxflow` version 13.
- `package.json` version 0.2.0. No container image: the core runs from this repository until M09/M19.
