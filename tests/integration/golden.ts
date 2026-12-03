/**
 * Replays an SDK conformance golden as an OTLP/JSON request (edge `docs/sdk-spec.md` section 7.6).
 * Ids: every golden trace and span id gets a fresh random one, the same for the same golden id, so
 * two replays never collide. Times: a golden has none; they come from the tree `parentSpanId`
 * defines, depth first with the children in file order, a counter `t` that starts at 0 and a
 * fixed instant: entering a span sets its start to `T0 + t ms` (then `t + 1`), leaving it (after its
 * children) its end (then `t + 1`), so a parent encloses its children and siblings do not overlap.
 */
import { randomBytes } from "node:crypto";
import { readFileSync } from "node:fs";
import { resolve } from "node:path";

/** Instant `t = 0` of the replay, in ms since the epoch (2027-01-15T10:00:00Z). */
const T0_MS = Date.parse("2027-01-15T10:00:00Z");

/** Golden of the core's semconv sync (`server/semconv/conformance/<name>.golden.json`). */
export function readGolden(name: string): unknown {
  const path = resolve(
    import.meta.dirname,
    `../../server/semconv/conformance/${name}.golden.json`,
  );
  return JSON.parse(readFileSync(path, "utf8"));
}

interface GoldenSpan {
  traceId: string;
  spanId: string;
  parentSpanId?: string;
  startTimeUnixNano?: string;
  endTimeUnixNano?: string;
  [key: string]: unknown;
}

interface Golden {
  resourceSpans: {
    scopeSpans: { spans: GoldenSpan[] }[];
  }[];
}

const isRecord = (value: unknown): value is Record<string, unknown> =>
  typeof value === "object" && value !== null && !Array.isArray(value);

function isGoldenSpan(value: unknown): value is GoldenSpan {
  return (
    isRecord(value) &&
    typeof value["traceId"] === "string" &&
    typeof value["spanId"] === "string" &&
    (value["parentSpanId"] === undefined ||
      typeof value["parentSpanId"] === "string") &&
    (value["startTimeUnixNano"] === undefined ||
      typeof value["startTimeUnixNano"] === "string") &&
    (value["endTimeUnixNano"] === undefined ||
      typeof value["endTimeUnixNano"] === "string")
  );
}

/** Checks the nested structure the replay reads before narrowing to `Golden`. */
function isGolden(value: unknown): value is Golden {
  if (!isRecord(value) || !Array.isArray(value["resourceSpans"])) return false;
  return value["resourceSpans"].every(
    (rs: unknown) =>
      isRecord(rs) &&
      Array.isArray(rs["scopeSpans"]) &&
      rs["scopeSpans"].every(
        (ss: unknown) =>
          isRecord(ss) &&
          Array.isArray(ss["spans"]) &&
          ss["spans"].every(isGoldenSpan),
      ),
  );
}

/** The golden as a request body, with fresh ids and the times of the tree. Returns it with the span ids by golden id. */
export function replayGolden(golden: unknown): {
  body: unknown;
  spanId: (goldenSpanId: string) => string;
  traceId: (goldenTraceId: string) => string;
} {
  if (!isGolden(golden)) throw new Error("not an OTLP/JSON golden");
  const traces = new Map<string, string>();
  const spans = new Map<string, string>();
  const fresh = (known: Map<string, string>, id: string, bytes: number) => {
    const hit = known.get(id);
    if (hit !== undefined) return hit;
    const created = randomBytes(bytes).toString("hex");
    known.set(id, created);
    return created;
  };
  const all = golden.resourceSpans.flatMap((rs) =>
    rs.scopeSpans.flatMap((ss) => ss.spans),
  );
  const children = new Map<string, GoldenSpan[]>();
  const roots: GoldenSpan[] = [];
  const ids = new Set(all.map((s) => s.spanId));
  for (const s of all) {
    const parent = s.parentSpanId ?? "";
    if (parent === "" || !ids.has(parent)) roots.push(s);
    else children.set(parent, [...(children.get(parent) ?? []), s]);
  }
  let t = 0;
  const timed = new Map<string, { start: string; end: string }>();
  const walk = (s: GoldenSpan): void => {
    const start = T0_MS + t++;
    for (const child of children.get(s.spanId) ?? []) walk(child);
    const end = T0_MS + t++;
    timed.set(s.spanId, {
      start: String(BigInt(start) * 1_000_000n),
      end: String(BigInt(end) * 1_000_000n),
    });
  };
  for (const root of roots) walk(root);
  const body: Golden = {
    resourceSpans: golden.resourceSpans.map((rs) => ({
      ...rs,
      scopeSpans: rs.scopeSpans.map((ss) => ({
        ...ss,
        spans: ss.spans.map((s) => {
          const time = timed.get(s.spanId);
          return {
            ...s,
            traceId: fresh(traces, s.traceId, 16),
            spanId: fresh(spans, s.spanId, 8),
            parentSpanId:
              s.parentSpanId === undefined || s.parentSpanId === ""
                ? ""
                : fresh(spans, s.parentSpanId, 8),
            startTimeUnixNano: time?.start,
            endTimeUnixNano: time?.end,
          };
        }),
      })),
    })),
  };
  return {
    body,
    spanId: (id) => fresh(spans, id, 8),
    traceId: (id) => fresh(traces, id, 16),
  };
}
