/**
 * Builds the OTLP/JSON fixtures of the parity test from an export of the spike databases (one
 * gzip JSONL file per table and database). Usage:
 *
 *   node scripts/build-spike-fixture.ts <export-dir>
 *
 * Two independent stages; each one runs only when its input is in the export directory.
 *
 * 1. Spans (M06). Reads `<name>.spans.jsonl.gz` for the names in `DATABASES` and writes
 *    `tests/fixtures/spike/<name>.otlp.json.gz` (an array of `ExportTraceServiceRequest`). The
 *    spike prefix `ctxobs.` becomes `ctxflow.` in keys and span names, and `ctxflow.turn` is cast
 *    to an integer (the spike sometimes wrote a string). Any attribute that the content registry
 *    (`server/semconv/content-keys.json`) names is dropped, so the fixtures never hold content,
 *    except `document.metadata`, which is reduced to its C1 keys (source identity and version;
 *    same rule as `pickC1`). Nanosecond timestamps are kept exact.
 *
 * 2. Observer events (M12 T8). Reads `<name>.index_events.jsonl.gz` and
 *    `<name>.source_events.jsonl.gz` (`OBSERVE_DATABASES`) and writes
 *    `tests/fixtures/spike/<name>.observe.otlp.json.gz`: one `index.change` span per row of the
 *    spike's `index_events` and one `source.version` span per row of `source_events`, with their
 *    real times (the conversations are from 2026-11-18, so re-observing today would not do).
 *    Export the rows read-only, one JSON object per line, for example:
 *
 *      psql ... -At -c "\copy (select row_to_json(t) from (select id, index_name, chunk_id, op,
 *        content_hash, text_hash, metadata, (observed_at at time zone 'UTC')::text as observed_at,
 *        poll_interval_s from index_events order by id) t) to stdout" | gzip > <db>.index_events.jsonl.gz
 *      (same with id, source_id, op, content_hash, observed_at, poll_interval_s from
 *       source_events; `text_hash` exists only in `ctxobs_unst`, use `null as text_hash` elsewhere)
 *
 *    Mapping to the M11 contract (edge registry `c4-index.yaml` and `c6-source-state.yaml`); the
 *    spike had no equivalent of some fields, so they are derived, never invented as data:
 *    - `observe.observed_at`: the row's `observed_at`, exact to the microsecond (UTC, RFC 3339).
 *      The span start and end time is the same instant.
 *    - `observe.poll_interval_s`: the row's value (5 in every row; a double).
 *    - `observe.since`: `observed_at - poll_interval_s` (the spike did not keep the previous poll).
 *    - `observe.resync`: false. The spike has no baseline concept: its first poll inserted the
 *      existing rows as plain `insert`s, so the M12 `resync` rules are not exercised by the parity.
 *    - `observe.level`: N2. The spike always hashed (content of the chunk, bytes of the file).
 *    - `observe.text_hash` (index): the row's `text_hash` where the spike has one (`ctxobs_unst`),
 *      else its `content_hash` (`ctxobs`: the only hash of the chunk its observer stored). Same
 *      for the three ops, so an `update` keeps the hash of the new state and a `delete` the last.
 *    - `observe.version` (index): the chunk's `ctxobs.source_version` from `metadata`. The spike's
 *      source events have no version, so `source.version` spans carry none.
 *    - C1 of an index event: the C1 keys of `metadata` (`ctxobs.` becomes `ctxflow.`), nothing else
 *      (so `_node_content`, the chunk body, never reaches the fixture). `ctxflow.source_hash` is in
 *      `ctxobs` metadata and not in `ctxobs_unst`'s; it is not added for the latter.
 *    - `observe.index`: the row's `index_name`. `observe.source`: `SOURCE_NAME` (the spike had one
 *      source, a directory of documents). `ctxflow.source_id`: the row's `source_id`.
 *    - `ctxflow.source_hash` (source): the row's `content_hash` (sha256 of the file; of the last
 *      known one for a `delete`).
 *    - `observe.config_version`: `spike@1`. `observe.event_id`: sha256 hex of
 *      `<database>\0<table>\0<row id>`: unique and stable, not the edge formula (which needs the
 *      fingerprints the spike never kept).
 *    - Trace and span ids: the first 32 and 16 hex chars of that sha256 (each event is its own
 *      root span, as the worker emits them). Resource: `service.name` = `SERVICE_NAME`.
 *
 * `tests/fixtures/spike/expected.json` is maintained by hand in the repo (each figure cites its
 * spike report); this script no longer writes it.
 *
 * The raw exports are not committed.
 */
import { createHash } from "node:crypto";
import { existsSync, readFileSync, writeFileSync } from "node:fs";
import { dirname, join } from "node:path";
import { fileURLToPath } from "node:url";
import { gunzipSync, gzipSync } from "node:zlib";
import {
  CHUNKER_VERSION,
  EMBED_MODEL,
  ID_MODE,
  INDEX_CHANGE_SPAN,
  OBSERVE_CHUNK_ID,
  OBSERVE_CONFIG_VERSION,
  OBSERVE_EVENT_ID,
  OBSERVE_INDEX,
  OBSERVE_LEVEL,
  OBSERVE_OBSERVED_AT,
  OBSERVE_OP,
  OBSERVE_POLL_INTERVAL_S,
  OBSERVE_RESYNC,
  OBSERVE_SINCE,
  OBSERVE_SOURCE,
  OBSERVE_TEXT_HASH,
  OBSERVE_VERSION,
  SOURCE_HASH,
  SOURCE_ID,
  SOURCE_VERSION,
  SOURCE_VERSION_SPAN,
} from "../server/semconv/generated.ts";

/** Databases of the spike in scope for M06 (the n8n one is a separate dialect, out of scope). */
const DATABASES = ["ctxobs", "ctxobs_sql", "ctxobs_unst"] as const;
/** Databases with observer events (the SQL-API one has none; the n8n one is out of scope). */
const OBSERVE_DATABASES = ["ctxobs", "ctxobs_unst"] as const;
/** Name of the observed source of every `source.version` span (the spike had a single one). */
const SOURCE_NAME = "spike-docs";
/** `observe.config_version` of every span. */
const CONFIG_VERSION = "spike@1";
/** `service.name` of the observer resource. */
const SERVICE_NAME = "ctxobs-spike-observer";
/** Spans per OTLP request. */
const REQUEST_SIZE = 100;

const root = join(dirname(fileURLToPath(import.meta.url)), "..");
const outDir = join(root, "tests", "fixtures", "spike");

type Scalar = string | number | boolean;
type Value = Scalar | Scalar[];

interface ExportRow {
  trace_id: string;
  span_id: string;
  parent_span_id: string | null;
  name: string;
  kind: string;
  start_ns: string;
  end_ns: string;
  status: string;
  attributes: Record<string, Value>;
  resource: Record<string, Scalar>;
}

interface AnyValue {
  stringValue?: string;
  boolValue?: boolean;
  intValue?: string;
  doubleValue?: number;
  arrayValue?: { values: AnyValue[] };
}
interface KeyValue {
  key: string;
  value: AnyValue;
}

const KINDS: Record<string, number> = {
  INTERNAL: 1,
  SERVER: 2,
  CLIENT: 3,
  PRODUCER: 4,
  CONSUMER: 5,
};
const STATUS: Record<string, number> = { UNSET: 0, OK: 1, ERROR: 2 };
/** C1 keys of a document's metadata (the only part of it that is not content). */
const C1_KEYS: readonly string[] = [
  SOURCE_ID,
  SOURCE_VERSION,
  SOURCE_HASH,
  CHUNKER_VERSION,
  EMBED_MODEL,
];
const METADATA_KEY = /^retrieval\.documents\.\d+\.document\.metadata$/;

/** Metadata JSON string reduced to its C1 keys (prefix translated); undefined when none is left. */
function c1Metadata(raw: Value): string | undefined {
  if (typeof raw !== "string") return undefined;
  const parsed = JSON.parse(translate(raw)) as Record<string, unknown>;
  const kept = Object.fromEntries(
    Object.entries(parsed).filter(
      ([k, v]) => C1_KEYS.includes(k) && typeof v === "string",
    ),
  );
  return Object.keys(kept).length === 0 ? undefined : JSON.stringify(kept);
}

/** Numbers that are doubles even when the value is whole (1.0). */
const DOUBLE_KEY = /(?:\.score|\.scores|\.threshold)$/;

interface ContentRegistry {
  dialects: Record<string, { content: { regex: string }[] }>;
}

function contentPatterns(): RegExp[] {
  const registry = JSON.parse(
    readFileSync(join(root, "server", "semconv", "content-keys.json"), "utf8"),
  ) as ContentRegistry;
  return Object.values(registry.dialects).flatMap((d) =>
    d.content.map((c) => new RegExp(c.regex)),
  );
}

function scalar(key: string, value: Scalar): AnyValue {
  if (typeof value === "string") return { stringValue: value };
  if (typeof value === "boolean") return { boolValue: value };
  if (Number.isInteger(value) && !DOUBLE_KEY.test(key)) {
    return { intValue: String(value) };
  }
  return { doubleValue: value };
}

function anyValue(key: string, value: Value): AnyValue {
  return Array.isArray(value)
    ? { arrayValue: { values: value.map((v) => scalar(key, v)) } }
    : scalar(key, value);
}

const translate = (text: string): string =>
  text.replaceAll("ctxobs.", "ctxflow.");

function toAttributes(
  attributes: Record<string, Value>,
  content: RegExp[],
  dropped: Set<string>,
): KeyValue[] {
  const out: KeyValue[] = [];
  for (const [rawKey, rawValue] of Object.entries(attributes)) {
    const key = translate(rawKey);
    if (METADATA_KEY.test(key)) {
      const metadata = c1Metadata(rawValue);
      if (metadata !== undefined)
        out.push({ key, value: anyValue(key, metadata) });
      continue;
    }
    if (content.some((re) => re.test(key))) {
      dropped.add(key);
      continue;
    }
    // Known spike defect: the turn index is sometimes a string.
    const value =
      key === "ctxflow.turn" && typeof rawValue === "string"
        ? Number.parseInt(rawValue, 10)
        : rawValue;
    out.push({ key, value: anyValue(key, value) });
  }
  return out;
}

function toRequests(
  rows: ExportRow[],
  content: RegExp[],
  dropped: Set<string>,
) {
  const requests: unknown[] = [];
  for (let i = 0; i < rows.length; i += REQUEST_SIZE) {
    const byResource = new Map<
      string,
      { resource: ExportRow["resource"]; spans: unknown[] }
    >();
    for (const row of rows.slice(i, i + REQUEST_SIZE)) {
      const id = JSON.stringify(row.resource);
      const group = byResource.get(id) ?? { resource: row.resource, spans: [] };
      byResource.set(id, group);
      group.spans.push({
        traceId: row.trace_id,
        spanId: row.span_id,
        parentSpanId: row.parent_span_id ?? "",
        name: translate(row.name),
        kind: KINDS[row.kind] ?? 0,
        startTimeUnixNano: String(row.start_ns),
        endTimeUnixNano: String(row.end_ns),
        attributes: toAttributes(row.attributes, content, dropped),
        status: { code: STATUS[row.status] ?? 0 },
      });
    }
    requests.push({
      resourceSpans: [...byResource.values()].map((g) => ({
        resource: {
          attributes: Object.entries(g.resource).map(([key, value]) => ({
            key,
            value: scalar(key, value),
          })),
        },
        scopeSpans: [{ scope: { name: "spike" }, spans: g.spans }],
      })),
    });
  }
  return requests;
}

interface IndexEventRow {
  id: number;
  index_name: string;
  chunk_id: string;
  op: string;
  content_hash: string;
  text_hash: string | null;
  metadata: Record<string, unknown>;
  /** `YYYY-MM-DD HH:MM:SS.ffffff` in UTC. */
  observed_at: string;
  poll_interval_s: number;
}

interface SourceEventRow {
  id: number;
  source_id: string;
  op: string;
  content_hash: string;
  observed_at: string;
  poll_interval_s: number;
}

interface ObserveSpan {
  traceId: string;
  spanId: string;
  parentSpanId: string;
  name: string;
  kind: number;
  startTimeUnixNano: string;
  endTimeUnixNano: string;
  attributes: KeyValue[];
  status: { code: number };
}

/** Rows of a gzip JSONL export file. */
function readJsonl<T>(dir: string, base: string): T[] {
  return gunzipSync(readFileSync(join(dir, `${base}.jsonl.gz`)))
    .toString("utf8")
    .split("\n")
    .filter((line) => line.length > 0)
    .map((line) => JSON.parse(line) as T);
}

const SPIKE_TIME =
  /^(\d{4})-(\d{2})-(\d{2}) (\d{2}):(\d{2}):(\d{2})(?:\.(\d{1,6}))?$/;

/** Microseconds since the epoch of a spike timestamp (UTC, microsecond precision kept exact). */
function toMicros(text: string): bigint {
  const m = SPIKE_TIME.exec(text);
  if (m === null) throw new Error(`unexpected timestamp: ${text}`);
  const [y, mo, d, h, mi, s] = m.slice(1, 7).map(Number);
  const seconds = Date.UTC(y ?? 0, (mo ?? 1) - 1, d, h, mi, s) / 1000;
  return BigInt(seconds) * 1_000_000n + BigInt((m[7] ?? "").padEnd(6, "0"));
}

/** RFC 3339 UTC text with microseconds, as the edge writes `observed_at` and `since`. */
function toRfc3339(micros: bigint): string {
  const whole = new Date(Number(micros / 1000n)).toISOString().slice(0, 19);
  return `${whole}.${String(micros % 1_000_000n).padStart(6, "0")}Z`;
}

const str = (key: string, value: string): KeyValue => ({
  key,
  value: { stringValue: value },
});

/** Attributes shared by both event kinds: the C4/C6 observer contract fields. */
function observeCommon(
  db: string,
  table: string,
  row: { id: number; op: string; observed_at: string; poll_interval_s: number },
): { attributes: KeyValue[]; span: Omit<ObserveSpan, "name" | "attributes"> } {
  const observed = toMicros(row.observed_at);
  const since = observed - BigInt(Math.round(row.poll_interval_s * 1e6));
  const eventId = createHash("sha256")
    .update(`${db}\0${table}\0${row.id}`)
    .digest("hex");
  const nanos = String(observed * 1000n);
  return {
    attributes: [
      str(OBSERVE_OP, row.op),
      str(OBSERVE_LEVEL, "N2"),
      str(OBSERVE_OBSERVED_AT, toRfc3339(observed)),
      str(OBSERVE_SINCE, toRfc3339(since)),
      {
        key: OBSERVE_POLL_INTERVAL_S,
        value: { doubleValue: row.poll_interval_s },
      },
      str(OBSERVE_CONFIG_VERSION, CONFIG_VERSION),
      { key: OBSERVE_RESYNC, value: { boolValue: false } },
      str(OBSERVE_EVENT_ID, eventId),
    ],
    span: {
      traceId: eventId.slice(0, 32),
      spanId: eventId.slice(32, 48),
      parentSpanId: "",
      kind: KINDS.INTERNAL ?? 1,
      startTimeUnixNano: nanos,
      endTimeUnixNano: nanos,
      status: { code: STATUS.UNSET ?? 0 },
    },
  };
}

/** `index.change` span of a row of the spike's `index_events`. */
function indexChange(db: string, row: IndexEventRow): ObserveSpan {
  const common = observeCommon(db, "index_events", row);
  const attributes = [
    ...common.attributes,
    str(OBSERVE_INDEX, row.index_name),
    str(OBSERVE_CHUNK_ID, row.chunk_id),
    str(OBSERVE_TEXT_HASH, row.text_hash ?? row.content_hash),
  ];
  const metadata = row.metadata;
  // Only the C1 keys of the metadata; `ctxobs.source_version` is also the chunk's version.
  const c1: readonly [string, string][] = [
    [SOURCE_ID, SOURCE_ID],
    [SOURCE_VERSION, SOURCE_VERSION],
    [SOURCE_HASH, SOURCE_HASH],
    [ID_MODE, ID_MODE],
    [CHUNKER_VERSION, CHUNKER_VERSION],
    [EMBED_MODEL, EMBED_MODEL],
  ];
  for (const [key] of c1) {
    const value = metadata[translateBack(key)];
    if (typeof value === "string" && value !== "") {
      attributes.push(str(key, value));
      if (key === SOURCE_VERSION) attributes.push(str(OBSERVE_VERSION, value));
    }
  }
  return { ...common.span, name: INDEX_CHANGE_SPAN, attributes };
}

/** `source.version` span of a row of the spike's `source_events`. */
function sourceVersion(db: string, row: SourceEventRow): ObserveSpan {
  const common = observeCommon(db, "source_events", row);
  return {
    ...common.span,
    name: SOURCE_VERSION_SPAN,
    attributes: [
      ...common.attributes,
      str(OBSERVE_SOURCE, SOURCE_NAME),
      str(SOURCE_ID, row.source_id),
      str(SOURCE_HASH, row.content_hash),
    ],
  };
}

/** The spike's name of a `ctxflow.` key. */
const translateBack = (key: string): string =>
  key.replace(/^ctxflow\./, "ctxobs.");

/** OTLP requests (one resource, `REQUEST_SIZE` spans each) of the observer spans. */
function observeRequests(spans: ObserveSpan[]): unknown[] {
  const requests: unknown[] = [];
  for (let i = 0; i < spans.length; i += REQUEST_SIZE) {
    requests.push({
      resourceSpans: [
        {
          resource: { attributes: [str("service.name", SERVICE_NAME)] },
          scopeSpans: [
            {
              scope: { name: "spike" },
              spans: spans.slice(i, i + REQUEST_SIZE),
            },
          ],
        },
      ],
    });
  }
  return requests;
}

const source = process.argv[2];
if (source === undefined) {
  throw new Error("usage: node scripts/build-spike-fixture.ts <export-dir>");
}
const content = contentPatterns();
for (const name of DATABASES) {
  if (!existsSync(join(source, `${name}.spans.jsonl.gz`))) {
    console.log(`${name}: no spans export, spans fixture left as it is`);
    continue;
  }
  const text = gunzipSync(
    readFileSync(join(source, `${name}.spans.jsonl.gz`)),
  ).toString("utf8");
  const rows = text
    .split("\n")
    .filter((line) => line.length > 0)
    // Quote the nanosecond timestamps before parsing: a JSON number above 2^53 loses digits.
    .map(
      (line) =>
        JSON.parse(
          line.replace(/"(start_ns|end_ns)":\s*(\d+)/g, '"$1":"$2"'),
        ) as ExportRow,
    );
  const dropped = new Set<string>();
  const requests = toRequests(rows, content, dropped);
  writeFileSync(
    join(outDir, `${name}.otlp.json.gz`),
    gzipSync(JSON.stringify(requests), { level: 9 }),
  );
  console.log(
    `${name}: ${rows.length} spans, ${requests.length} requests, dropped content keys: ${dropped.size === 0 ? "none" : [...dropped].join(", ")}`,
  );
}
for (const name of OBSERVE_DATABASES) {
  if (
    !existsSync(join(source, `${name}.index_events.jsonl.gz`)) ||
    !existsSync(join(source, `${name}.source_events.jsonl.gz`))
  ) {
    console.log(`${name}: no observer export, observer fixture left as it is`);
    continue;
  }
  const indexRows = readJsonl<IndexEventRow>(source, `${name}.index_events`);
  const sourceRows = readJsonl<SourceEventRow>(source, `${name}.source_events`);
  const spans = [
    ...indexRows.map((r) => indexChange(name, r)),
    ...sourceRows.map((r) => sourceVersion(name, r)),
  ];
  const requests = observeRequests(spans);
  writeFileSync(
    join(outDir, `${name}.observe.otlp.json.gz`),
    gzipSync(JSON.stringify(requests), { level: 9 }),
  );
  console.log(
    `${name}: ${indexRows.length} index.change + ${sourceRows.length} source.version spans, ${requests.length} requests`,
  );
}
