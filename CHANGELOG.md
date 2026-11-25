# Changelog

Release notes for the product (v0.2) are in the docs repository: `docs/changelog.md` in ctxflow-docs. This file lists only what changes in this repository.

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
