import postgres from "postgres";
import { afterAll, beforeAll, describe, expect, inject, it } from "vitest";
import {
  RECENT_WINDOW,
  WINDOW,
  getJson,
  postTraces,
  startServer,
  type RunningServer,
} from "./harness.ts";
import { seedSession, seedTenant, type Tenant } from "./seed.ts";
import { UNNAMED_TOOL, type Page } from "../../shared/agent-read";
import {
  pipelineBody,
  type KeyValue,
  type PipelineSpan,
} from "./pipeline-spans.ts";
import type {
  AnalyticsEnvironmentMetricsBody as EnvironmentMetrics,
  AnalyticsOmissionPageBody as OmissionPage,
  AnalyticsOmissionSummaryBody as OmissionSummary,
  AnalyticsHealthBody as HealthSummary,
  AnalyticsMetricResultBody as MetricResult,
  AnalyticsConversationSummaryBody,
  AnalyticsItemLineageBody,
  AnalyticsTurnDetailBody,
} from "../../app/src/generated/api/types.gen";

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

type Attr = string | number | boolean;

function attribute(key: string, value: Attr) {
  if (typeof value === "string") return { key, value: { stringValue: value } };
  if (typeof value === "boolean") return { key, value: { boolValue: value } };
  return Number.isInteger(value)
    ? { key, value: { intValue: String(value) } }
    : { key, value: { doubleValue: value } };
}

let spanCounter = 0;
/** A unique 16-hex span id. */
const spanId = () => (++spanCounter).toString(16).padStart(16, "0");

/** Wall clock of the scenario: `nano("08:10:05")` is 2027-01-15T08:10:05Z. */
const DAY = "2027-01-15";
const nano = (time: string, plusMs = 0) =>
  String(BigInt(Date.parse(`${DAY}T${time}Z`) + plusMs) * 1_000_000n);

/** An OTLP string-array attribute. */
function stringList(key: string, values: string[]) {
  return {
    key,
    value: {
      arrayValue: { values: values.map((stringValue) => ({ stringValue })) },
    },
  };
}

/** A `data.write` span of the pipeline: the writer declares the new version of its records. */
function recordWriteBody(
  source: string,
  ids: string[],
  versions: string[],
  endsAt: string,
  endOffsetNs = 0n,
) {
  const id = spanId();
  return {
    resourceSpans: [
      {
        resource: {
          attributes: [attribute("service.name", "orders-pipeline")],
        },
        scopeSpans: [
          {
            scope: { name: "ctxflow-otel" },
            spans: [
              {
                traceId: id.padStart(32, "c"),
                spanId: id,
                parentSpanId: "",
                name: "data.write",
                kind: 1,
                startTimeUnixNano: nano(endsAt, -50),
                endTimeUnixNano: String(BigInt(nano(endsAt)) + endOffsetNs),
                attributes: [
                  attribute("ctxflow.data.source", source),
                  attribute("ctxflow.data.operation", "write"),
                  stringList("ctxflow.data.record_ids", ids),
                  stringList("ctxflow.data.record_versions", versions),
                ],
                status: { code: 0 },
              },
            ],
          },
        ],
      },
    ],
  };
}

/** One turn whose tool call read the records `ids` (at `versions`) from `source`, starting at `t`. */
function recordReadBody(
  label: string,
  t: string,
  source: string,
  ids: string[],
  versions: string[],
) {
  const turn = `e${String(++spanCounter).padStart(15, "0")}`;
  const call = `f${String(++spanCounter).padStart(15, "0")}`;
  const identity = { "session.id": `s-${label}`, "user.id": "golden-user" };
  const span = (
    id: string,
    name: string,
    from: number,
    to: number,
    attrs: Record<string, Attr>,
    parent = "",
    lists: ReturnType<typeof stringList>[] = [],
  ) => ({
    traceId: `8${"0".repeat(31)}`,
    spanId: id,
    parentSpanId: parent,
    name,
    kind: 1,
    startTimeUnixNano: nano(t, from),
    endTimeUnixNano: nano(t, to),
    attributes: [
      ...Object.entries(attrs).map(([k, v]) => attribute(k, v)),
      ...lists,
    ],
    status: { code: 0 },
  });
  return {
    resourceSpans: [
      {
        resource: { attributes: [attribute("service.name", "records-agent")] },
        scopeSpans: [
          {
            scope: { name: "ctxflow-otel" },
            spans: [
              span(turn, "agent.turn", -1000, 3000, identity),
              span(
                call,
                "agent.tool_call",
                0,
                2000,
                {
                  ...identity,
                  "ctxflow.tool.name": "get_customer",
                  "ctxflow.tool.kind": "tool",
                  "ctxflow.tool.status": "OK",
                  "ctxflow.data.kind": "api",
                  "ctxflow.data.source": source,
                },
                turn,
                [
                  stringList("ctxflow.data.record_ids", ids),
                  stringList("ctxflow.data.record_versions", versions),
                ],
              ),
            ],
          },
        ],
      },
    ],
  };
}

/**
 * The ref of the turn of the environment's trace that has retrieved items, else of its only trace
 * (`<trace>-<turn span>`): the earliest root span, which is the turn span of these scenarios.
 */
async function onlyTurnRef(tenant: Tenant): Promise<string> {
  const rows = await admin<{ ref: string }[]>`
    select distinct on (s.trace_id) s.trace_id || '-' || s.span_id as ref from span s
    where s.environment_id = ${tenant.environmentId}
      and (not exists (select 1 from span_document d join span x on x.id = d.span_id
                       where x.environment_id = s.environment_id and x.tool_kind = 'retrieval')
        or s.trace_id in (select x.trace_id from span_document d join span x on x.id = d.span_id
                          where x.environment_id = s.environment_id and x.tool_kind = 'retrieval'))
    order by s.trace_id, (s.parent_span_id is not null), s.started_at, s.span_id`;
  expect(rows).toHaveLength(1);
  const [row] = rows;
  if (row === undefined) throw new Error("no turn");
  return row.ref;
}

/** `stale_context` omissions of the environment as `GET .../omissions?${WINDOW}` returns them. */
async function staleOmissions(tenant: Tenant, cookie: string) {
  return getJson<OmissionPage>(
    server,
    cookie,
    `/api/v1/environments/${tenant.environmentId}/omissions?${WINDOW}&kind=stale_context`,
  );
}

const H1 = "11".repeat(32);
const H2 = "22".repeat(32);
const H3 = "33".repeat(32);
const H9 = "99".repeat(32);
/** A source and chunk id longer than 256 characters (bounded by the ingest). */
const LONG = "L".repeat(300);
const at = (time: string) => `${DAY}T${time}.000000Z`;

/**
 * One event of a source or of an index, written as an ingestion span of the pipeline: a source event
 * is an `ingest.parse` (insert, update) or a chunk-less `ingest.delete` of the source, an index event
 * is an `ingest.upsert` or `ingest.delete` that names the chunk. `since`, `resync` and `level` have
 * no span form: they are kept in the scenarios but ignored here (the level follows the hash).
 */
interface IngestEvent {
  kind: "index" | "source";
  /** `index`: index name; `source`: source name. It is the `service.name` of the writer. */
  name: string;
  key: string;
  op: "insert" | "update" | "delete";
  observedAt: string;
  since?: string;
  resync?: boolean;
  hash?: string;
  /** Declared source `source_id` of an index event. */
  sourceId?: string;
  version?: string;
  level?: "N1" | "N2";
}

let eventCounter = 0;

/** OTLP request with the pipeline spans of `events`. */
function ingestBody(events: IngestEvent[]) {
  return pipelineBody(
    ...events.map((e): PipelineSpan => {
      const n = ++eventCounter;
      const common = {
        service: e.name,
        trace: n,
        span: n,
        at: e.observedAt,
        ...(e.hash === undefined ? {} : { sourceHash: e.hash }),
      };
      if (e.kind === "source") {
        return {
          ...common,
          name: e.op === "delete" ? "ingest.delete" : "ingest.parse",
          sourceId: e.key,
          sourceVersion: e.version ?? "v",
        };
      }
      return {
        ...common,
        name: e.op === "delete" ? "ingest.delete" : "ingest.upsert",
        ids: [e.key],
        ...(e.sourceId === undefined ? {} : { sourceId: e.sourceId }),
      };
    }),
  );
}

interface Retrieval {
  /** Label of the turn, the key of the result. */
  label: string;
  /** Start of the retrieval tool call. */
  t: string;
  chunk: string;
  /** Declared source of the span. */
  sourceId?: string;
  sourceHash?: string;
}

/** The turn of one retrieval: the turn starts one second before `t`, the tool call at `t`. */
function retrievalBody(r: Retrieval, trace: string) {
  const metadata: Record<string, string> = {
    ...(r.sourceId === undefined ? {} : { "ctxflow.source_id": r.sourceId }),
    ...(r.sourceHash === undefined
      ? {}
      : { "ctxflow.source_hash": r.sourceHash }),
  };
  const identity = [
    attribute("ctxflow.conversation.id", `s-${r.label}`),
    attribute("ctxflow.end_user.id", "golden-user"),
  ];
  const span = (
    id: string,
    name: string,
    from: number,
    to: number,
    attributes: KeyValue[],
    parent = "",
  ) => ({
    traceId: trace,
    spanId: id,
    parentSpanId: parent,
    name,
    kind: 1,
    startTimeUnixNano: nano(r.t, from),
    endTimeUnixNano: nano(r.t, to),
    attributes,
    status: { code: 0 },
  });
  return {
    resourceSpans: [
      {
        resource: { attributes: [attribute("service.name", "golden-agent")] },
        scopeSpans: [
          {
            scope: { name: "ctxflow-otel" },
            spans: [
              span(turnSpanOf(trace), "agent.turn", -1000, 3000, [
                ...identity,
                attribute("ctxflow.agent.operation", "invoke"),
              ]),
              span(
                `b${trace.slice(-15)}`,
                "agent.tool_call",
                100,
                2000,
                [
                  ...identity,
                  attribute("ctxflow.tool.name", "search"),
                  attribute("ctxflow.tool.kind", "retrieval"),
                  attribute("ctxflow.tool.status", "OK"),
                  stringList("ctxflow.retrieval.item_ids", [r.chunk]),
                  ...(Object.keys(metadata).length === 0
                    ? []
                    : [
                        stringList("ctxflow.retrieval.item_metadata", [
                          JSON.stringify(metadata),
                        ]),
                      ]),
                ],
                turnSpanOf(trace),
              ),
            ],
          },
        ],
      },
    ],
  };
}

/** The span id of the turn of `trace`. */
const turnSpanOf = (trace: string) => `a${trace.slice(-15)}`;

/** Posts the retrievals as one turn each and returns the turn ref of each label. */
async function ingestRetrievals(
  tenant: Tenant,
  retrievals: Retrieval[],
): Promise<Map<string, string>> {
  const refs = new Map<string, string>();
  for (const [i, r] of retrievals.entries()) {
    const trace = `7${String(i).padStart(31, "0")}`;
    refs.set(r.label, `${trace}-${turnSpanOf(trace)}`);
    const res = await postTraces(
      server,
      tenant.secret,
      retrievalBody(r, trace),
    );
    expect(res.status).toBe(200);
  }
  return refs;
}

/** The lineage of the only retrieved item of a turn, read from the turn detail over HTTP. */
async function lineageOf(
  tenant: Tenant,
  cookie: string,
  ref: string | undefined,
): Promise<AnalyticsItemLineageBody> {
  if (ref === undefined) throw new Error("no turn");
  const detail = await getJson<AnalyticsTurnDetailBody>(
    server,
    cookie,
    `/api/v1/environments/${tenant.environmentId}/turns/${ref}`,
  );
  const items = detail.toolCalls.flatMap((c) => c.contextItems);
  expect(items).toHaveLength(1);
  const [item] = items;
  if (item === undefined) throw new Error("no item");
  return item.lineage;
}

/** Stale context of the environment as `GET .../metrics?${WINDOW}` returns it. */
async function staleContextOf(
  tenant: Tenant,
  cookie: string,
): Promise<MetricResult> {
  const metrics = await getJson<EnvironmentMetrics>(
    server,
    cookie,
    `/api/v1/environments/${tenant.environmentId}/metrics?${WINDOW}`,
  );
  const stale = metrics.metrics.find((m) => m.id === "stale-context");
  if (stale === undefined)
    throw new Error("stale context is not in the metrics");
  return stale;
}

/** The `stale_context` row of `GET .../omissions/summary?${WINDOW}`. */
async function staleSummary(tenant: Tenant, cookie: string) {
  const summary = await getJson<OmissionSummary>(
    server,
    cookie,
    `/api/v1/environments/${tenant.environmentId}/omissions/summary?${WINDOW}`,
  );
  const row = summary.kinds.find((k) => k.kind === "stale_context");
  if (row === undefined) throw new Error("no stale_context in the summary");
  return row;
}

describe("lineage golden timeline (POST /v1/traces, GET .../turns/:id, /metrics, /omissions)", () => {
  it("gives current, stale by hash, stale by delete, unknown, ambiguous and applies a late event", async () => {
    const tenant = await seedTenant(admin, "lineage");
    const cookie = await seedSession(admin, tenant);

    // Source "corpus", doc-1: baseline v1 (resync), v2 and v3 after a lag, then deleted.
    const src = (
      name: string,
      key: string,
      op: IngestEvent["op"],
      observedAt: string,
      extra: Partial<IngestEvent> = {},
    ): IngestEvent => ({
      kind: "source",
      name,
      key,
      op,
      observedAt: at(observedAt),
      ...extra,
    });
    const idx = (
      name: string,
      key: string,
      op: IngestEvent["op"],
      observedAt: string,
      extra: Partial<IngestEvent> = {},
    ): IngestEvent => ({
      kind: "index",
      name,
      key,
      op,
      observedAt: at(observedAt),
      ...extra,
    });
    const observed: IngestEvent[] = [
      src("corpus", "doc-1", "insert", "08:00:00", {
        resync: true,
        hash: H1,
        version: "v1",
      }),
      src("corpus", "doc-1", "update", "08:10:10", {
        since: at("08:10:00"),
        hash: H2,
        version: "v2",
      }),
      src("corpus", "doc-1", "update", "08:20:10", {
        since: at("08:20:00"),
        hash: H3,
        version: "v3",
      }),
      src("corpus", "doc-1", "delete", "08:30:10", {
        since: at("08:30:00"),
        version: "v3",
      }),
      // doc-2: baseline, then a resync after an outage that shows another hash.
      src("corpus", "doc-2", "insert", "08:00:00", { resync: true, hash: H1 }),
      src("corpus", "doc-2", "update", "08:40:00", { resync: true, hash: H9 }),
      // doc-4 in two sources with different hashes; one of them deletes it later.
      src("corpus", "doc-4", "insert", "08:00:00", { resync: true, hash: H1 }),
      src("mirror", "doc-4", "insert", "08:00:00", { resync: true, hash: H2 }),
      src("corpus", "doc-4", "delete", "08:30:10", { since: at("08:30:00") }),
      // doc-5 is only seen at level versions-only (no hash of the original).
      src("corpus", "doc-5", "insert", "08:00:00", {
        resync: true,
        level: "N1",
      }),
      // Index "idx": chunk-1 keeps the declared source hash of doc-1; chunk-3 is deleted at 08:10:10.
      idx("idx", "chunk-1", "insert", "08:00:00", {
        resync: true,
        sourceId: "doc-1",
        hash: H1,
      }),
      idx("idx", "chunk-3", "insert", "08:00:00", { resync: true }),
      idx("idx", "chunk-3", "delete", "08:10:10", { since: at("08:10:00") }),
      // Events of "late-idx" start at 08:30: before that nothing is known (never_observed).
      idx("late-idx", "chunk-4", "insert", "08:30:00", {
        since: at("08:29:50"),
      }),
      // "idx" is watched since 08:00; chunk-5 appears at 08:25, outside any window of t = 08:05.
      idx("idx", "chunk-5", "insert", "08:25:10", { since: at("08:25:00") }),
      // chunk-6: two indexes with other declared source hashes of doc-1 (the span gives none).
      idx("a", "chunk-6", "insert", "08:00:00", {
        resync: true,
        sourceId: "doc-1",
        hash: H1,
      }),
      idx("b", "chunk-6", "insert", "08:00:00", {
        resync: true,
        sourceId: "doc-1",
        hash: H2,
      }),
      // chunk-7: the declared source hash changes H1 -> H2 inside the window of t = 08:05:05.
      idx("idx", "chunk-7", "insert", "08:00:00", {
        resync: true,
        sourceId: "doc-1",
        hash: H1,
      }),
      idx("idx", "chunk-7", "update", "08:05:10", {
        since: at("08:05:00"),
        sourceId: "doc-1",
        hash: H2,
      }),
      // chunk-8: first seen at 08:25:10 (non-resync), t = 08:25:05 is inside its window: its hash
      // is not a candidate before any observed interval.
      idx("idx", "chunk-8", "insert", "08:25:10", {
        since: at("08:25:00"),
        sourceId: "doc-1",
        hash: H2,
      }),
      // chunk-9: a resync baseline changes the declared source hash after t (a gap, not a poll window).
      idx("idx", "chunk-9", "insert", "08:00:00", {
        resync: true,
        sourceId: "doc-1",
        hash: H1,
      }),
      idx("idx", "chunk-9", "update", "08:05:10", {
        resync: true,
        sourceId: "doc-1",
        hash: H2,
      }),
      // chunk-10: the interval at t has no hash, the next event (in its window) has one.
      idx("idx", "chunk-10", "insert", "08:00:00", {
        resync: true,
        sourceId: "doc-1",
      }),
      idx("idx", "chunk-10", "update", "08:05:10", {
        since: at("08:05:00"),
        sourceId: "doc-1",
        hash: H2,
      }),
      // chunk-11: its interval declares another source id (doc-9) than the span (doc-1).
      idx("idx", "chunk-11", "insert", "08:00:00", {
        resync: true,
        sourceId: "doc-9",
        hash: H1,
      }),
      // Bounded keys (longer than 256 characters, or starting with "sha256:").
      src("corpus", LONG, "insert", "08:00:00", { resync: true, hash: H1 }),
      src("corpus", "sha256:prefixed", "insert", "08:00:00", {
        resync: true,
        hash: H1,
      }),
      idx("idx", LONG, "insert", "08:00:00", {
        resync: true,
        sourceId: LONG,
        hash: H1,
      }),
      // doc-12: corpus changes H1 -> H2 inside the window while mirror stays at H1.
      src("corpus", "doc-12", "insert", "08:00:00", { resync: true, hash: H1 }),
      src("corpus", "doc-12", "update", "08:10:10", {
        since: at("08:10:00"),
        hash: H2,
      }),
      src("mirror", "doc-12", "insert", "08:00:00", { resync: true, hash: H1 }),
      // doc-13: mirror already deleted it, corpus deletes it inside the window: the combined
      // outcome (deletion wins) is stale either way.
      src("corpus", "doc-13", "insert", "08:00:00", { resync: true, hash: H1 }),
      src("corpus", "doc-13", "delete", "08:10:10", { since: at("08:10:00") }),
      src("mirror", "doc-13", "insert", "08:00:00", { resync: true, hash: H1 }),
      src("mirror", "doc-13", "delete", "08:02:00", { since: at("08:01:50") }),
      // doc-6: a content-hashes level event with no source hash.
      src("corpus", "doc-6", "insert", "08:00:00", { resync: true }),
      // chunk-2 is in index "a" and was deleted from index "b" at 08:02.
      idx("a", "chunk-2", "insert", "08:00:00", { resync: true }),
      idx("b", "chunk-2", "insert", "07:00:00", { resync: true }),
      idx("b", "chunk-2", "delete", "08:02:00", { since: at("08:01:50") }),
    ];
    expect(
      (await postTraces(server, tenant.secret, ingestBody(observed))).status,
    ).toBe(200);

    const turns = await ingestRetrievals(tenant, [
      {
        label: "before-first",
        t: "07:59:00",
        chunk: "chunk-1",
        sourceId: "doc-1",
        sourceHash: H1,
      },
      {
        label: "current",
        t: "08:05:00",
        chunk: "chunk-1",
        sourceId: "doc-1",
        sourceHash: H1,
      },
      {
        label: "stale-hash",
        t: "08:15:00",
        chunk: "chunk-1",
        sourceId: "doc-1",
        sourceHash: H1,
      },
      {
        label: "window",
        t: "08:10:05",
        chunk: "chunk-1",
        sourceId: "doc-1",
        sourceHash: H1,
      },
      {
        label: "current-v3",
        t: "08:25:00",
        chunk: "chunk-1",
        sourceId: "doc-1",
        sourceHash: H3,
      },
      {
        label: "stale-delete",
        t: "08:35:00",
        chunk: "chunk-1",
        sourceId: "doc-1",
        sourceHash: H3,
      },
      {
        label: "resync-gap",
        t: "08:20:00",
        chunk: "chunk-x",
        sourceId: "doc-2",
        sourceHash: H1,
      },
      {
        label: "multi-source",
        t: "08:05:00",
        chunk: "chunk-x",
        sourceId: "doc-4",
        sourceHash: H1,
      },
      {
        label: "delete-wins",
        t: "08:35:00",
        chunk: "chunk-x",
        sourceId: "doc-4",
        sourceHash: H2,
      },
      {
        label: "n1",
        t: "08:05:00",
        chunk: "chunk-x",
        sourceId: "doc-5",
        sourceHash: H1,
      },
      {
        label: "no-item-hash",
        t: "08:05:00",
        chunk: "chunk-x",
        sourceId: "doc-2",
      },
      { label: "no-source-id", t: "08:05:00", chunk: "chunk-x" },
      {
        label: "index-hash",
        t: "08:05:00",
        chunk: "chunk-1",
        sourceId: "doc-1",
      },
      { label: "index-window", t: "08:10:05", chunk: "chunk-3" },
      { label: "index-deleted", t: "08:15:00", chunk: "chunk-3" },
      { label: "multi-index", t: "08:05:00", chunk: "chunk-2" },
      { label: "events-later", t: "08:05:00", chunk: "chunk-4" },
      { label: "not-indexed-yet", t: "08:05:00", chunk: "chunk-5" },
      {
        label: "conflicting-indexes",
        t: "08:05:00",
        chunk: "chunk-6",
        sourceId: "doc-1",
      },
      {
        label: "index-hash-window",
        t: "08:05:05",
        chunk: "chunk-7",
        sourceId: "doc-1",
      },
      {
        label: "no-published-hash",
        t: "08:05:00",
        chunk: "chunk-x",
        sourceId: "doc-6",
        sourceHash: H1,
      },
      {
        label: "hash-before-observation",
        t: "08:25:05",
        chunk: "chunk-8",
        sourceId: "doc-1",
      },
      {
        label: "hash-resync-gap",
        t: "08:05:00",
        chunk: "chunk-9",
        sourceId: "doc-1",
      },
      {
        label: "c1-conflict-hash",
        t: "08:05:00",
        chunk: "chunk-1",
        sourceId: "doc-1",
        sourceHash: H2,
      },
      {
        label: "c1-conflict-id",
        t: "08:05:00",
        chunk: "chunk-1",
        sourceId: "doc-2",
        sourceHash: H1,
      },
      {
        label: "unhashed-cur-hashed-nxt",
        t: "08:05:05",
        chunk: "chunk-10",
        sourceId: "doc-1",
      },
      {
        label: "other-source-interval",
        t: "08:05:00",
        chunk: "chunk-11",
        sourceId: "doc-1",
      },
      {
        label: "long-keys",
        t: "08:05:00",
        chunk: LONG,
        sourceId: LONG,
        sourceHash: H1,
      },
      {
        label: "prefixed-key",
        t: "08:05:00",
        chunk: "chunk-x",
        sourceId: "sha256:prefixed",
        sourceHash: H1,
      },
      {
        label: "combined-changes",
        t: "08:10:05",
        chunk: "chunk-x",
        sourceId: "doc-12",
        sourceHash: H1,
      },
      {
        label: "combined-same",
        t: "08:10:05",
        chunk: "chunk-x",
        sourceId: "doc-13",
        sourceHash: H1,
      },
      {
        label: "late",
        t: "08:05:00",
        chunk: "chunk-x",
        sourceId: "doc-3",
        sourceHash: H1,
      },
    ]);
    const of = (label: string) => lineageOf(tenant, cookie, turns.get(label));

    // Stale context states and reasons.
    const states = async (labels: string[]) =>
      Promise.all(
        labels.map(async (l) => {
          const i = await of(l);
          return [l, i.sourceState, i.sourceReasonCode] as const;
        }),
      );
    expect(
      await states([
        "before-first",
        "current",
        "stale-hash",
        "window",
        "current-v3",
        "stale-delete",
        "resync-gap",
        "multi-source",
        "delete-wins",
        "n1",
        "no-item-hash",
        "no-source-id",
        "index-hash",
        "late",
      ]),
    ).toEqual([
      ["before-first", "unknown", "source_not_observed"],
      ["current", "current", "hash_match"],
      ["stale-hash", "stale", "hash_mismatch"],
      // No span form: a poll window (`since`) has no span form; an ingest event is exact, so at
      // 08:10:05 the v2 read of 08:10:10 is not published yet and the item is current.
      ["window", "current", "hash_match"],
      ["current-v3", "current", "hash_match"],
      ["stale-delete", "stale", "source_deleted"],
      // No span form: a resync baseline has no span form (same as "window": the exact event is current).
      ["resync-gap", "current", "hash_match"],
      ["multi-source", "ambiguous", "multiple_sources"],
      ["delete-wins", "stale", "source_deleted"],
      // No span form: a versions-only level event is one with no source hash; a parse that declares only a
      // version carries no hash to compare, so the reason is `no_published_hash`.
      ["n1", "unknown", "no_published_hash"],
      ["no-item-hash", "unknown", "no_item_hash"],
      ["no-source-id", "unknown", "no_source_id"],
      ["index-hash", "current", "hash_match"],
      ["late", "unknown", "source_not_observed"],
    ]);

    // The decision carries the published version, the hash origin and the evidence.
    const stale = await of("stale-hash");
    expect(stale).toMatchObject({
      t: "2027-01-15T08:15:00.100Z",
      tOrigin: "tool_call",
      confidence: "verified",
      hashOrigin: "span",
      published: {
        sourceName: "corpus",
        hash: H2,
        version: "v2",
        level: "content-hashes",
      },
    });
    expect(stale.sourceEventIds).toHaveLength(1);
    expect(stale.evidenceIds.length).toBeGreaterThan(0);
    expect(await of("index-hash")).toMatchObject({
      hashOrigin: "index",
      confidence: "observed",
    });

    // Chunk validity: validity and reason, never confused with stale context.
    expect(
      await Promise.all(
        [
          "current",
          "before-first",
          "index-window",
          "index-deleted",
          "multi-index",
        ].map(async (l) => {
          const i = await of(l);
          return [l, i.validity, i.validityReasonCode] as const;
        }),
      ),
    ).toEqual([
      ["current", "valid", "in_interval"],
      ["before-first", "unknown", "never_observed"],
      // No span form: no poll window in a span; the exact delete is at 08:10:10, after t.
      ["index-window", "valid", "in_interval"],
      ["index-deleted", "not_valid", "deleted_before_t"],
      ["multi-index", "ambiguous", "multiple_indexes"],
    ]);

    // Before the first observation nothing is inferred; the proof of "not there yet" needs a watcher.
    expect(
      await Promise.all(
        ["events-later", "not-indexed-yet"].map(async (l) => {
          const i = await of(l);
          return [l, i.validity, i.validityReasonCode] as const;
        }),
      ),
    ).toEqual([
      ["events-later", "unknown", "never_observed"],
      ["not-indexed-yet", "not_valid", "not_indexed_yet"],
    ]);
    // The future insert that proves the chunk was not there yet is in the evidence.
    const notYet = await of("not-indexed-yet");
    expect(notYet.indexEventIds).toHaveLength(1);
    expect(notYet.evidenceIds.length).toBeGreaterThan(0);

    // Declared source hashes of the index (the span gives none): conflicting indexes and a change inside the window.
    expect(await of("conflicting-indexes")).toMatchObject({
      sourceState: "ambiguous",
      sourceReasonCode: "multiple_indexes",
    });
    const hashWindow = await of("index-hash-window");
    expect(hashWindow).toMatchObject({
      validity: "valid",
      // No span form: no poll window in a span. The declared source change H1 -> H2 is at 08:05:10, after t
      // (08:05:05), so the exact event in force at t is H1: current.
      sourceState: "current",
      sourceReasonCode: "hash_match",
      hashOrigin: "index",
    });
    expect(hashWindow.indexEventIds).toHaveLength(1);
    expect(await of("no-published-hash")).toMatchObject({
      sourceState: "unknown",
      sourceReasonCode: "no_published_hash",
    });

    // No hash from a future insert alone; a resync that changes the hash is a gap; a span whose
    // A declared source that contradicts the index interval is only observed.
    expect(await of("hash-before-observation")).toMatchObject({
      // No span form: the poll window (`since` 08:25:00) made it ambiguous; the exact insert is
      // at 08:25:10, after t, so the chunk was not indexed yet.
      validity: "not_valid",
      sourceState: "unknown",
      sourceReasonCode: "no_item_hash",
      hashOrigin: null,
    });
    expect(await of("hash-resync-gap")).toMatchObject({
      // No span form: a resync baseline has no span form; the exact declared source at t (H1) matches.
      sourceState: "current",
      sourceReasonCode: "hash_match",
    });
    expect(await of("c1-conflict-hash")).toMatchObject({
      sourceState: "stale",
      confidence: "observed",
    });
    // No span form: doc-2 was in a resync gap at 08:05; the exact read in force at t matches (H1).
    expect(await of("c1-conflict-id")).toMatchObject({
      sourceState: "current",
      confidence: "observed",
    });

    // No span form: "an unhashed interval next to a hashed event in its window is ambiguous" needs
    // a poll window. With exact events the interval at t has no hash and the later hashed event is
    // not in force yet, so there is no hash to compare. An interval of another source id gives no
    // hash at all.
    const mixed = await of("unhashed-cur-hashed-nxt");
    expect(mixed).toMatchObject({
      sourceState: "unknown",
      sourceReasonCode: "no_item_hash",
    });
    expect(mixed.indexEventIds).toHaveLength(1);
    expect(await of("other-source-interval")).toMatchObject({
      sourceState: "unknown",
      sourceReasonCode: "no_item_hash",
      hashOrigin: null,
    });

    // Bounded keys are found from the raw declared ids.
    expect(await of("long-keys")).toMatchObject({
      validity: "valid",
      sourceState: "current",
      sourceReasonCode: "hash_match",
    });
    expect(await of("prefixed-key")).toMatchObject({
      sourceState: "current",
      sourceReasonCode: "hash_match",
    });
    // No span form: the ambiguity of a change inside a poll window has no span form. The outcome
    // is still combined over all sources: at t both read H1, so the item is current on 2 events.
    const changes = await of("combined-changes");
    expect(changes).toMatchObject({
      sourceState: "current",
      sourceReasonCode: "hash_match",
    });
    expect(changes.sourceEventIds).toHaveLength(2);
    expect(await of("combined-same")).toMatchObject({
      sourceState: "stale",
      sourceReasonCode: "source_deleted",
    });

    // Stale context over the 32 turns, one item each: 6 stale (3 deleted, 1 chunk deleted, 2 hash), 11 current, 2 ambiguous
    // (several sources, several indexes), 13 unknown. The rate counts the known ones only and the
    // coverage says what is left out. The poll windows, resync gaps and the versions-only level have no span
    // form, so their items are decided by the exact events (current) or have no hash to compare;
    // a delete carries no hash, so the 3 deleted sources are known at level versions-only.
    const staleContext = await staleContextOf(tenant, cookie);
    expect(staleContext).toMatchObject({
      status: "partial",
      numerator: 6,
      denominator: 17,
      ratio: 6 / 17,
      coverage: {
        total: 32,
        known: 17,
        ambiguous: 2,
        knownByLevel: { versionsOnly: 3, contentHashes: 13 },
        sources: { known: 7, retrieved: 10 },
        unknown: [
          { reasonCode: "no_source_id", count: 5 },
          { reasonCode: "no_item_hash", count: 4 },
          { reasonCode: "no_published_hash", count: 2 },
          { reasonCode: "source_not_observed", count: 2 },
        ],
      },
    });
    expect(staleContext.unlockedBy).toContain("ctxflow.source_id");

    // Health's freshness by turn reads the same slice: one item per turn, so the same 6 of 17, over the
    // turns with an item of known state.
    const health = await getJson<HealthSummary>(
      server,
      cookie,
      `/api/v1/environments/${tenant.environmentId}/health?${RECENT_WINDOW}`,
    );
    expect(health.data.freshness.value?.turns).toMatchObject({
      numerator: 6,
      denominator: 17,
    });

    // Omission: one `stale_context` per stale item, with the stale context reason and the deciding evidence.
    const before = await staleOmissions(tenant, cookie);
    expect(before.unavailable).toEqual([]);
    expect(
      before.items.map((o) => o.reasonCode).sort((a, b) => a.localeCompare(b)),
    ).toEqual([
      "chunk_deleted",
      "hash_mismatch",
      "hash_mismatch",
      "source_deleted",
      "source_deleted",
      "source_deleted",
    ]);
    for (const o of before.items) {
      expect(o.kind).toBe("stale_context");
      expect(o.subject).not.toBe("");
      expect(o.evidence.contextItemRefs).toHaveLength(1);
      expect(o.evidence.toolCallIds).toHaveLength(1);
      expect(o.evidence.evidenceIds.length).toBeGreaterThan(2);
    }
    const staleTurn = before.items.find(
      (o) => o.turnRef === turns.get("stale-hash"),
    );
    expect(staleTurn).toMatchObject({
      reasonCode: "hash_mismatch",
      subject: "chunk-1",
    });
    expect(staleTurn?.evidence.evidenceIds).toEqual(
      expect.arrayContaining(stale.evidenceIds),
    );

    // The summary count is the numerator of stale context (one rule, two read paths), and so are the
    // conversation counts: `stale_context` is available because some item is known.
    expect(await staleSummary(tenant, cookie)).toMatchObject({
      status: "available",
      count: staleContext.numerator,
    });
    const conversations = await getJson<Page<AnalyticsConversationSummaryBody>>(
      server,
      cookie,
      `/api/v1/environments/${tenant.environmentId}/conversations?${WINDOW}`,
    );
    for (const c of conversations.items) {
      expect(c.omissionKindsUnavailable.map((k) => k.kind)).not.toContain(
        "stale_context",
      );
    }

    // Late data: a source.version that arrives after the turn changes the verdict on the next query.
    expect(
      (
        await postTraces(
          server,
          tenant.secret,
          ingestBody([
            src("corpus", "doc-3", "insert", "08:01:00", {
              resync: true,
              hash: H2,
            }),
          ]),
        )
      ).status,
    ).toBe(200);
    expect(await of("late")).toMatchObject({
      sourceState: "stale",
      sourceReasonCode: "hash_mismatch",
    });
    // The metric and the omissions change on the same next query, with no recalculation.
    expect(await staleContextOf(tenant, cookie)).toMatchObject({
      status: "partial",
      numerator: 7,
      denominator: 18,
      coverage: {
        known: 18,
        sources: { known: 8, retrieved: 10 },
        unknown: expect.not.arrayContaining([
          expect.objectContaining({
            reasonCode: "source_not_observed",
            count: 2,
          }),
        ]),
      },
    });
    expect(await staleSummary(tenant, cookie)).toMatchObject({ count: 7 });
    const after = await staleOmissions(tenant, cookie);
    expect(after.items).toHaveLength(7);
    expect(
      after.items.find((o) => o.turnRef === turns.get("late")),
    ).toMatchObject({ reasonCode: "hash_mismatch", subject: "chunk-x" });
  }, 180_000);

  it("gives the state of the source now (latest) without changing chunk validity or stale context", async () => {
    const tenant = await seedTenant(admin, "lineage-latest");
    const cookie = await seedSession(admin, tenant);
    const src = (
      key: string,
      op: IngestEvent["op"],
      observedAt: string,
      extra: Partial<IngestEvent>,
    ): IngestEvent => ({
      kind: "source",
      name: "corpus",
      key,
      op,
      observedAt: at(observedAt),
      ...extra,
    });
    const baseline = (key: string): IngestEvent =>
      src(key, "insert", "08:00:00", { resync: true, hash: H1, version: "v1" });
    expect(
      (
        await postTraces(
          server,
          tenant.secret,
          ingestBody([
            // doc-a: v2 published at 08:10, so an item served H1 at 08:15 is stale by hash.
            baseline("doc-a"),
            src("doc-a", "update", "08:10:10", {
              since: at("08:10:00"),
              hash: H2,
              version: "v2",
            }),
            // doc-b: deleted at 08:10.
            baseline("doc-b"),
            src("doc-b", "delete", "08:10:10", {
              since: at("08:10:00"),
              version: "v1",
            }),
            // doc-c: current at 08:05, changed at 08:20 (after the retrieval).
            baseline("doc-c"),
            src("doc-c", "update", "08:20:10", {
              since: at("08:20:00"),
              hash: H2,
              version: "v2",
            }),
            // doc-d: never changes.
            baseline("doc-d"),
          ]),
        )
      ).status,
    ).toBe(200);
    const turns = await ingestRetrievals(tenant, [
      {
        label: "stale-hash",
        t: "08:15:00",
        chunk: "chunk-a",
        sourceId: "doc-a",
        sourceHash: H1,
      },
      {
        label: "stale-delete",
        t: "08:15:00",
        chunk: "chunk-b",
        sourceId: "doc-b",
        sourceHash: H1,
      },
      {
        label: "current-changed-later",
        t: "08:05:00",
        chunk: "chunk-c",
        sourceId: "doc-c",
        sourceHash: H1,
      },
      {
        label: "current-unchanged",
        t: "08:05:00",
        chunk: "chunk-d",
        sourceId: "doc-d",
        sourceHash: H1,
      },
      {
        label: "never-observed",
        t: "08:05:00",
        chunk: "chunk-x",
        sourceId: "doc-missing",
        sourceHash: H1,
      },
      { label: "no-source-id", t: "08:05:00", chunk: "chunk-y" },
    ]);
    const of = (label: string) => lineageOf(tenant, cookie, turns.get(label));
    const observedAt = (time: string) => `${DAY}T${time}.000Z`;

    // Stale by hash: the verdict is the one at t (v2 published), `latest` is the newest event.
    expect(await of("stale-hash")).toMatchObject({
      sourceState: "stale",
      sourceReasonCode: "hash_mismatch",
      validity: "unknown",
      validityReasonCode: "no_index_signal",
      published: { hash: H2, version: "v2" },
      latest: {
        version: "v2",
        hash: H2,
        observedAt: observedAt("08:10:10"),
        deleted: false,
        level: "content-hashes",
      },
    });
    // Deleted source: `deleted` with no version or hash.
    expect(await of("stale-delete")).toMatchObject({
      sourceState: "stale",
      sourceReasonCode: "source_deleted",
      latest: {
        version: null,
        hash: null,
        observedAt: observedAt("08:10:10"),
        deleted: true,
        // No span form: a pipeline delete carries no hash, so it is level versions-only.
        level: "versions-only",
      },
    });
    // Current at t and changed afterwards: the mark stays current, `latest` is the later state.
    expect(await of("current-changed-later")).toMatchObject({
      sourceState: "current",
      sourceReasonCode: "hash_match",
      published: { hash: H1, version: "v1" },
      latest: { version: "v2", hash: H2, deleted: false },
    });
    expect(await of("current-unchanged")).toMatchObject({
      sourceState: "current",
      sourceReasonCode: "hash_match",
      latest: { version: "v1", hash: H1, deleted: false },
    });
    // No observation of the source, or no source id: `latest` is null and the verdicts hold.
    expect(await of("never-observed")).toMatchObject({
      sourceState: "unknown",
      sourceReasonCode: "source_not_observed",
      latest: null,
    });
    expect(await of("no-source-id")).toMatchObject({
      sourceState: "unknown",
      sourceReasonCode: "no_source_id",
      latest: null,
    });
    // Stale context counts the known items only: 2 stale of 4 known (the two unknown ones stay out).
    expect(await staleContextOf(tenant, cookie)).toMatchObject({
      status: "partial",
      numerator: 2,
      denominator: 4,
    });
  }, 180_000);

  it("is unavailable, never 0, when retrieval ids and source reads exist but no item has a known state", async () => {
    const tenant = await seedTenant(admin, "lineage-unknown");
    const cookie = await seedSession(admin, tenant);
    // The source reads signal comes from an observed source; the retrieved item names another one: not observed.
    expect(
      (
        await postTraces(
          server,
          tenant.secret,
          ingestBody([
            {
              kind: "source",
              name: "corpus",
              key: "doc-other",
              op: "insert",
              observedAt: at("08:00:00"),
              resync: true,
              hash: H1,
            },
          ]),
        )
      ).status,
    ).toBe(200);
    const turns = await ingestRetrievals(tenant, [
      {
        label: "unobserved",
        t: "08:05:00",
        chunk: "chunk-x",
        sourceId: "doc-missing",
        sourceHash: H1,
      },
    ]);
    const turnId = turns.get("unobserved");
    expect((await lineageOf(tenant, cookie, turnId)).sourceReasonCode).toBe(
      "source_not_observed",
    );
    expect(await staleContextOf(tenant, cookie)).toMatchObject({
      status: "unavailable",
      numerator: null,
      denominator: null,
      ratio: null,
      coverage: { total: 1, known: 0 },
    });
    const unavailable = {
      kind: "stale_context",
      unlockedBy: expect.stringContaining("source reads"),
    };
    expect((await staleOmissions(tenant, cookie)).unavailable).toEqual([
      expect.objectContaining(unavailable),
    ]);
    expect(await staleSummary(tenant, cookie)).toMatchObject({
      status: "unavailable",
      count: null,
    });
    const conversations = await getJson<Page<AnalyticsConversationSummaryBody>>(
      server,
      cookie,
      `/api/v1/environments/${tenant.environmentId}/conversations?${WINDOW}`,
    );
    expect(conversations.items).toHaveLength(1);
    expect(conversations.items[0]?.omissionKindsUnavailable).toEqual(
      expect.arrayContaining([expect.objectContaining(unavailable)]),
    );
    const detail = await getJson<AnalyticsTurnDetailBody>(
      server,
      cookie,
      `/api/v1/environments/${tenant.environmentId}/turns/${turnId ?? ""}`,
    );
    expect(detail.unavailableOmissions).toEqual(
      expect.arrayContaining([expect.objectContaining(unavailable)]),
    );
  }, 180_000);

  it("gives stale_context to a record read at v7 after the pipeline wrote v8, and current to one read at the written v8 (data.write, C-E)", async () => {
    const tenant = await seedTenant(admin, "lineage-record-write");
    const cookie = await seedSession(admin, tenant);
    const source = "GET /customers/{id}";
    // The writer says it changed records 1003 and 1004 to v8; the read (1003 at v7, 1004 at v8)
    // comes after it.
    expect(
      (
        await postTraces(
          server,
          tenant.secret,
          recordWriteBody(source, ["1003", "1004"], ["8", "8"], "08:00:00"),
        )
      ).status,
    ).toBe(200);
    expect(
      (
        await postTraces(
          server,
          tenant.secret,
          recordReadBody(
            "rec",
            "08:05:00",
            source,
            ["1003", "1004"],
            ["7", "8"],
          ),
        )
      ).status,
    ).toBe(200);
    const detail = await getJson<AnalyticsTurnDetailBody>(
      server,
      cookie,
      `/api/v1/environments/${tenant.environmentId}/turns/${await onlyTurnRef(tenant)}`,
    );
    const lineages = Object.fromEntries(
      detail.toolCalls
        .flatMap((c) => c.contextItems)
        .map((i) => [i.ref, i.lineage]),
    );
    expect(Object.keys(lineages)).toHaveLength(2);
    expect(lineages[`${source}/1003`]).toMatchObject({
      sourceState: "stale",
      sourceReasonCode: "version_mismatch",
    });
    expect(lineages[`${source}/1004`]).toMatchObject({
      sourceState: "current",
      sourceReasonCode: "version_match",
    });
    const stale = await staleOmissions(tenant, cookie);
    expect(stale.items).toHaveLength(1);
    expect(stale.items[0]).toMatchObject({
      kind: "stale_context",
      reasonCode: "version_mismatch",
      turnRef: detail.ref,
    });

    // The provenance graph, on the span rows: the write is a step whose outputs are the record
    // versions, and an item resolves to the version it declares when a step names it.
    const steps = await admin<{ name: string; status: string }[]>`
      select coalesce(step_name, name) as name, step_status as status from span
      where environment_id = ${tenant.environmentId} and step_kind is not null`;
    expect(steps).toEqual([{ name: "data.write", status: "ok" }]);
    const outputs = await admin<{ record: string; version_key: string }[]>`
      select r.artifact_ref as record, 'v:' || r.version_label as version_key
      from span_artifact_ref r
      where r.environment_id = ${tenant.environmentId} and r.direction = 'output'
        and r.artifact_kind = 'record' order by 1`;
    expect(outputs).toEqual([
      { record: `${source}/1003`, version_key: "v:8" },
      { record: `${source}/1004`, version_key: "v:8" },
    ]);
    const resolved = await admin<
      { item_ref: string; in_graph: boolean; version_key: string | null }[]
    >`
      select i.item_ref,
        exists (select 1 from span_artifact_ref r where r.environment_id = x.environment_id
          and r.artifact_kind = 'record' and r.artifact_ref = i.item_ref) as in_graph,
        (select 'v:' || r.version_label from span_artifact_ref r
          where r.environment_id = x.environment_id and r.direction = 'output'
            and r.artifact_kind = 'record' and r.artifact_ref = i.item_ref
            and r.version_label = (i.declared ->> 'ctxflow.source_version') limit 1) as version_key
      from span_document i join span x on x.id = i.span_id
      where x.environment_id = ${tenant.environmentId} order by 1`;
    expect(resolved).toEqual([
      { item_ref: `${source}/1003`, in_graph: true, version_key: null },
      { item_ref: `${source}/1004`, in_graph: true, version_key: "v:8" },
    ]);
  }, 180_000);

  it("gives current to a record read that starts in the same millisecond as the end of the write of that version (OTel ms floor)", async () => {
    const tenant = await seedTenant(admin, "lineage-record-ms-tie");
    const cookie = await seedSession(admin, tenant);
    const source = "GET /orders/{id}";
    // v8 was written earlier, so a read judged before the v9 write would find v8 and be stale.
    expect(
      (
        await postTraces(
          server,
          tenant.secret,
          recordWriteBody(source, ["2001"], ["8"], "08:09:00"),
        )
      ).status,
    ).toBe(200);
    // The write ends at T + 0.010384 ms; the read starts at T (the OTel SDK floors a start to the ms),
    // so its start is before the end of the write although the read came after it.
    expect(
      (
        await postTraces(
          server,
          tenant.secret,
          recordWriteBody(source, ["2001"], ["9"], "08:10:00", 10_384n),
        )
      ).status,
    ).toBe(200);
    expect(
      (
        await postTraces(
          server,
          tenant.secret,
          recordReadBody("tie", "08:10:00", source, ["2001"], ["9"]),
        )
      ).status,
    ).toBe(200);
    const detail = await getJson<AnalyticsTurnDetailBody>(
      server,
      cookie,
      `/api/v1/environments/${tenant.environmentId}/turns/${await onlyTurnRef(tenant)}`,
    );
    const lineages = Object.fromEntries(
      detail.toolCalls
        .flatMap((c) => c.contextItems)
        .map((i) => [i.ref, i.lineage]),
    );
    expect(lineages[`${source}/2001`]).toMatchObject({
      sourceState: "current",
      sourceReasonCode: "version_match",
    });
    expect((await staleOmissions(tenant, cookie)).items).toHaveLength(0);
  }, 180_000);
});

/** One OTLP span of the operations scenario; `from` and `to` are ms after 08:00:00. */
function opSpan(
  trace: string,
  id: string,
  parent: string,
  name: string,
  kind: number,
  from: number,
  to: number,
  attrs: Record<string, Attr>,
) {
  return {
    traceId: trace,
    spanId: id,
    parentSpanId: parent,
    name,
    kind,
    startTimeUnixNano: nano("08:00:00", from),
    endTimeUnixNano: nano("08:00:00", to),
    attributes: Object.entries(attrs).map(([k, v]) => attribute(k, v)),
    status: { code: 0 },
  };
}

describe("operations of a turn (POST /v1/traces, GET .../turns/:id)", () => {
  it("shows the HTTP POST, DB UPDATE and MCP resources/read calls under their tool with the read/write mark, and an unnamed tool as unknown", async () => {
    const tenant = await seedTenant(admin, "turn-operations");
    const cookie = await seedSession(admin, tenant);
    const trace = "5".repeat(32);
    const identity = { "session.id": "s-ops", "user.id": "ops-user" };
    const [turn, tool, post, update, read, unnamed] = [
      "5a00000000000001",
      "5a00000000000002",
      "5a00000000000003",
      "5a00000000000004",
      "5a00000000000005",
      "5a00000000000006",
    ] as const;
    const res = await postTraces(server, tenant.secret, {
      resourceSpans: [
        {
          resource: { attributes: [attribute("service.name", "ops-agent")] },
          scopeSpans: [
            {
              scope: { name: "ctxflow-otel" },
              spans: [
                opSpan(trace, turn, "", "agent.turn", 1, -1000, 3000, identity),
                opSpan(trace, tool, turn, "agent.tool_call", 1, 0, 1000, {
                  ...identity,
                  "ctxflow.tool.name": "update_order",
                  "ctxflow.tool.kind": "tool",
                }),
                // C-B: an HTTP POST client call of the tool.
                opSpan(trace, post, tool, "POST", 3, 100, 220, {
                  "http.request.method": "POST",
                  "url.template": "/customers/{id}",
                  "server.address": "api.example.com",
                  "http.response.status_code": 201,
                }),
                // C-D: a database UPDATE of the tool.
                opSpan(
                  trace,
                  update,
                  tool,
                  "UPDATE client.orders",
                  3,
                  300,
                  340,
                  {
                    "db.system.name": "postgresql",
                    "db.operation.name": "UPDATE",
                    "db.collection.name": "client.orders",
                  },
                ),
                // The tool with no name.
                opSpan(trace, unnamed, turn, "agent.tool_call", 1, 1500, 1600, {
                  ...identity,
                  "ctxflow.tool.kind": "tool",
                }),
              ],
            },
          ],
        },
        {
          resource: { attributes: [attribute("service.name", "files-mcp")] },
          scopeSpans: [
            {
              scope: { name: "mcp-server" },
              spans: [
                // C-G: an MCP server span, no resource uri.
                opSpan(trace, read, tool, "resources/read", 2, 500, 520, {
                  "mcp.method.name": "resources/read",
                }),
              ],
            },
          ],
        },
      ],
    });
    expect(res.status).toBe(200);
    const detail = await getJson<AnalyticsTurnDetailBody>(
      server,
      cookie,
      `/api/v1/environments/${tenant.environmentId}/turns/${await onlyTurnRef(tenant)}`,
    );
    const tools = Object.fromEntries(
      detail.toolCalls.map((c) => [c.toolName, c]),
    );
    expect(Object.keys(tools).sort()).toEqual([UNNAMED_TOOL, "update_order"]);
    const ops = tools["update_order"]?.activity.operations ?? [];
    expect(ops.map((o) => o.method)).toEqual([
      "POST",
      "UPDATE",
      "resources/read",
    ]);
    expect(ops[0]).toMatchObject({
      protocol: "http",
      method: "POST",
      target: "/customers/{id}",
      targetTemplate: "/customers/{id}",
      templateDerived: false,
      host: "api.example.com",
      statusCode: 201,
      status: "ok",
      access: "write",
      accessBasis: "method",
      durationMs: 120,
    });
    expect(ops[1]).toMatchObject({
      protocol: "db",
      system: "postgresql",
      method: "UPDATE",
      target: "client.orders",
      access: "write",
    });
    expect(ops[2]).toMatchObject({
      protocol: "mcp",
      method: "resources/read",
      sides: ["server"],
      serverName: "files-mcp",
      target: null,
      access: "read",
    });
    // The tool did write: its own mark follows its calls.
    expect(tools["update_order"]).toMatchObject({ access: "write" });
    // The tool with no name is a tool call, "unknown", with no operations of its own.
    expect(tools[UNNAMED_TOOL]?.activity.operations).toEqual([]);
  }, 180_000);
});
