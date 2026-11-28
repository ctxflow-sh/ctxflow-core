import { randomBytes } from "node:crypto";
import { readFileSync } from "node:fs";
import postgres from "postgres";
import { afterAll, beforeAll, describe, expect, inject, it } from "vitest";
import { z } from "zod";
import {
  postTraces,
  startServer,
  waitNormalized,
  type RunningServer,
} from "./harness.ts";
import { seedTenant } from "./seed.ts";

/**
 * Usage computed by the core (M14b T2): the `rag-turn` golden of the SDK conformance, replayed
 * as sdk-spec section 7.6 says, without its `ctxflow.usage` span. The verdicts the core computes
 * must be the ones that span (the Python SDK's) carries.
 */

const value = z.looseObject({
  stringValue: z.string().optional(),
  boolValue: z.boolean().optional(),
  doubleValue: z.number().optional(),
  arrayValue: z
    .object({
      values: z.array(
        z.looseObject({
          stringValue: z.string().optional(),
          doubleValue: z.number().optional(),
        }),
      ),
    })
    .optional(),
});
const link = z.looseObject({ traceId: z.string(), spanId: z.string() });
const span = z.looseObject({
  traceId: z.string(),
  spanId: z.string(),
  parentSpanId: z.string(),
  name: z.string(),
  attributes: z.array(z.looseObject({ key: z.string(), value })),
  links: z.array(link).optional(),
});
const golden = z.object({
  resourceSpans: z.array(
    z.looseObject({
      scopeSpans: z.array(z.looseObject({ spans: z.array(span) })),
    }),
  ),
});
type Golden = z.infer<typeof golden>;
type Span = z.infer<typeof span>;

const T0_MS = 1_800_000_000_000n;
const USAGE_SPAN = "ctxflow.usage";

let admin: postgres.Sql;
let server: RunningServer;

beforeAll(async () => {
  admin = postgres(inject("adminUrl"));
  server = await startServer();
});

afterAll(async () => {
  server?.process.kill("SIGTERM");
  await admin.end();
});

function loadGolden(): Golden {
  const url = new URL(
    "../../server/semconv/conformance/rag-turn.golden.json",
    import.meta.url,
  );
  return golden.parse(JSON.parse(readFileSync(url, "utf8")));
}

/** Fresh random ids, the same value for the same golden id (7.6, change 1). */
function idMapper() {
  const ids = new Map<string, string>();
  return (goldenId: string): string => {
    if (goldenId === "") return "";
    const known = ids.get(goldenId);
    if (known !== undefined) return known;
    const fresh = randomBytes(goldenId.length / 2).toString("hex");
    ids.set(goldenId, fresh);
    return fresh;
  };
}

/** Start and end times from the tree, depth first, children in file order (7.6, change 2). */
function timesOf(spans: readonly Span[]): Map<string, [string, string]> {
  const own = new Set(spans.map((s) => s.spanId));
  const children = new Map<string, Span[]>();
  const roots: Span[] = [];
  for (const s of spans) {
    if (own.has(s.parentSpanId)) {
      children.set(s.parentSpanId, [
        ...(children.get(s.parentSpanId) ?? []),
        s,
      ]);
    } else {
      roots.push(s);
    }
  }
  const times = new Map<string, [string, string]>();
  let t = 0n;
  const ms = (n: bigint): string => String((T0_MS + n) * 1_000_000n);
  const walk = (s: Span): void => {
    const start = ms(t);
    t += 1n;
    for (const child of children.get(s.spanId) ?? []) walk(child);
    times.set(s.spanId, [start, ms(t)]);
    t += 1n;
  };
  roots.forEach(walk);
  return times;
}

interface Replay {
  /** The request to POST. */
  body: unknown;
  /** Trace id of the turn after the ids were replaced. */
  traceId: string;
  /** The attributes of the removed usage span, by key. */
  expected: Map<string, z.infer<typeof value>>;
}

/** Replays the golden (7.6): usage span removed and kept as expected, new ids, times added. */
function replay(source: Golden): Replay {
  const all = source.resourceSpans.flatMap((r) =>
    r.scopeSpans.flatMap((s) => s.spans),
  );
  const usage = all.find((s) => s.name === USAGE_SPAN);
  if (usage === undefined) throw new Error("the golden has no usage span");
  const kept = all.filter((s) => s !== usage);
  const times = timesOf(kept);
  const id = idMapper();
  const resourceSpans = source.resourceSpans.map((r) => ({
    ...r,
    scopeSpans: r.scopeSpans
      .map((s) => ({
        ...s,
        spans: s.spans
          .filter((x) => x !== usage)
          .map((x) => {
            const [start, end] = times.get(x.spanId) ?? ["0", "0"];
            return {
              ...x,
              traceId: id(x.traceId),
              spanId: id(x.spanId),
              parentSpanId: id(x.parentSpanId),
              startTimeUnixNano: start,
              endTimeUnixNano: end,
              links: (x.links ?? []).map((l) => ({
                ...l,
                traceId: id(l.traceId),
                spanId: id(l.spanId),
              })),
            };
          }),
      }))
      .filter((s) => s.spans.length > 0),
  }));
  return {
    body: { resourceSpans },
    traceId: id(usage.traceId),
    expected: new Map(usage.attributes.map((a) => [a.key, a.value])),
  };
}

const strings = (v: z.infer<typeof value> | undefined): string[] =>
  v?.arrayValue?.values.flatMap((x) => x.stringValue ?? []) ?? [];
const doubles = (v: z.infer<typeof value> | undefined): number[] =>
  v?.arrayValue?.values.flatMap((x) => x.doubleValue ?? []) ?? [];

describe("usage computed by the core: rag-turn golden (sdk-spec 7.6)", () => {
  it("gives the verdicts of the Python usage span", async () => {
    const tenant = await seedTenant(admin, "usage-golden");
    await admin`update project set store_text = true where id = ${tenant.projectId}`;
    const { body, traceId, expected } = replay(loadGolden());

    const res = await postTraces(server, tenant.secret, body);
    expect(res.status).toBe(200);
    await waitNormalized(admin, tenant);

    const ids = strings(expected.get("ctxflow.usage.chunk_ids"));
    const scores = doubles(expected.get("ctxflow.usage.scores"));
    const used = new Set(strings(expected.get("ctxflow.usage.used_chunk_ids")));
    const threshold = expected.get("ctxflow.usage.threshold")?.doubleValue;
    const method = expected.get("ctxflow.usage.method")?.stringValue;
    const complete = expected.get("ctxflow.usage.complete")?.boolValue;
    expect(ids.length).toBeGreaterThan(0);
    expect(scores).toHaveLength(ids.length);

    const rows = await admin<
      {
        item_ref: string;
        score: number;
        used: boolean;
        threshold: number;
        complete: boolean | null;
        scoring_method: string;
      }[]
    >`select item_ref, score, used, threshold, complete, scoring_method
      from usage_assessment
      where tenant_id = ${tenant.tenantId} and environment_id = ${tenant.environmentId}
        and turn_trace_id = ${traceId} order by item_ref`;
    const want = ids
      .map((itemRef, i) => ({
        item_ref: itemRef,
        score: scores[i],
        used: used.has(itemRef),
        threshold,
        complete,
        scoring_method: method,
      }))
      .sort((a, b) => (a.item_ref < b.item_ref ? -1 : 1));
    expect(rows).toEqual(want);
  });
});
