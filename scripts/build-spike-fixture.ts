/**
 * Builds the OTLP/JSON fixtures of the parity test from a export of the spike's `otel_spans`
 * (one gzip JSONL file per database). Usage:
 *
 *   node scripts/build-spike-fixture.ts <export-dir>
 *
 * Reads `<name>.spans.jsonl.gz` for the names in `DATABASES` and `expected.json`, and writes
 * `tests/fixtures/spike/<name>.otlp.json.gz` (an array of `ExportTraceServiceRequest`) and
 * `tests/fixtures/spike/expected.json`. The spike prefix `ctxobs.` becomes `ctxflow.` in keys and
 * span names, and `ctxflow.turn` is cast to an integer (the spike sometimes wrote a string). Any
 * attribute that the content registry (`server/semconv/content-keys.json`) names is dropped, so
 * the fixtures never hold content, except `document.metadata`, which is reduced to its C1 keys
 * (source identity and version; same rule as `pickC1`). Nanosecond timestamps are kept exact. The raw export is not committed.
 */
import { readFileSync, writeFileSync } from "node:fs";
import { dirname, join } from "node:path";
import { fileURLToPath } from "node:url";
import { gunzipSync, gzipSync } from "node:zlib";
import {
  CHUNKER_VERSION,
  EMBED_MODEL,
  SOURCE_HASH,
  SOURCE_ID,
  SOURCE_VERSION,
} from "../server/semconv/generated.ts";

/** Databases of the spike in scope for M06 (the n8n one is a separate dialect, out of scope). */
const DATABASES = ["ctxobs", "ctxobs_sql", "ctxobs_unst"] as const;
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

const source = process.argv[2];
if (source === undefined) {
  throw new Error("usage: node scripts/build-spike-fixture.ts <export-dir>");
}
const content = contentPatterns();
for (const name of DATABASES) {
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
const expected: unknown = JSON.parse(
  readFileSync(join(source, "expected.json"), "utf8"),
);
writeFileSync(
  join(outDir, "expected.json"),
  `${JSON.stringify(expected, null, 2)}\n`,
);
