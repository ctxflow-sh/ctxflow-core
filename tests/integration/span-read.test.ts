import { execFile } from "node:child_process";
import { readFileSync } from "node:fs";
import { promisify } from "node:util";
import postgres from "postgres";
import { stableRef } from "../../server/utils/ref";
import { afterAll, beforeAll, describe, expect, inject, it } from "vitest";
import {
  getJson,
  getRaw,
  ingestFixture,
  postTraces,
  startServer,
  type RunningServer,
} from "./harness.ts";
import {
  agentSpan,
  agentsInSteps,
  chainSpan,
  dataWriteSpan,
  httpSpan,
  llmSpan,
  otlpSpan,
  pipelineBody,
  requestBody,
  spanOf,
  stepSpan,
  traceOf,
  toolSpan,
  type OtlpSpan,
  type PipelineSpan,
} from "./pipeline-spans.ts";
import {
  seedEnvironment,
  seedSession,
  seedTenant,
  type Tenant,
} from "./seed.ts";
import type { EnvironmentCapabilities } from "../../shared/capabilities";
import type {
  ConversationSummary,
  Page,
  TurnDetail,
  TurnSummary,
} from "../../shared/agent-read";
import type { TraceDetail } from "../../shared/trace-read";
import type { EnvironmentMetrics } from "../../shared/metrics";
import type {
  OmissionKind,
  OmissionPage,
  OmissionSummary,
} from "../../shared/omissions";

const cases = ["ctxobs", "ctxobs_sql", "ctxobs_unst"] as const;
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

const fixture = (file: string) =>
  new URL(`../fixtures/spike/${file}`, import.meta.url);

interface Expected {
  spans: number;
  turns: number;
  tool_calls: number;
  conversations: number;
  retrieved_chunks: number;
  tool_calls_client: number;
  tool_calls_server: number;
  /** Rows of the spike's observer tables (M12 T8); each one is an `index.change` / `source.version` span. */
  index_events: number;
  source_events: number;
}

type Unavailable = { unavailable: string };

/** Spike figures of M3-M5, C6 and the omissions of one database (see `usage.note`). */
interface Usage {
  metrics: Record<
    string,
    { numerator: number; denominator: number } | Unavailable
  >;
  omissions: Record<string, number | Unavailable>;
  /** Omission counts per conversation key and kind. */
  byConversation: Record<string, Partial<Record<OmissionKind, number>>>;
  /** Spike split of the retrieved chunks by C6 state (M12 T8); absent when the DB has none. */
  c6Coverage?: {
    status: string;
    total: number;
    known: number;
    ambiguous: number;
    unknown: Record<string, number>;
  };
}

/** Counts of the spike views (`v_turns`, `v_tool_calls`, `v_retrieved_chunks`) per database. */
const expected = JSON.parse(readFileSync(fixture("expected.json"), "utf8")) as {
  ctxobs: Expected;
  ctxobs_sql: Expected;
  ctxobs_unst: Expected;
  usage: Record<(typeof cases)[number], Usage>;
};

/** Counts of one environment, from the `span` rows and their child rows. */
async function counts(t: Tenant) {
  const [row] = await admin<
    {
      conversations: number;
      turns: number;
      tool_calls: number;
      client: number;
      server: number;
      items: number;
      items_with_c1: number;
    }[]
  >`
    select
      (select count(distinct conversation_key) from span where environment_id = ${t.environmentId})::int as conversations,
      (select count(distinct (trace_id, span_id)) from span where environment_id = ${t.environmentId} and turn_kind = 'agent')::int as turns,
      (select count(distinct (trace_id, span_id)) from span where environment_id = ${t.environmentId} and tool_name is not null)::int as tool_calls,
      (select count(distinct (trace_id, span_id)) from span where environment_id = ${t.environmentId} and tool_name is not null and tool_side = 'client')::int as client,
      (select count(distinct (trace_id, span_id)) from span where environment_id = ${t.environmentId} and tool_name is not null and tool_side = 'server')::int as server,
      (select count(*) from span_document where environment_id = ${t.environmentId} and kind = 'chunk')::int as items,
      (select count(*) from span_document where environment_id = ${t.environmentId} and kind = 'chunk' and declared is not null)::int as items_with_c1`;
  if (row === undefined) throw new Error("no counts");
  return row;
}

describe("span read model parity with the spike views (POST /v1/traces)", () => {
  const tenants = new Map<string, Tenant>();
  beforeAll(async () => {
    for (const name of cases)
      tenants.set(
        name,
        await ingestFixture(admin, server, name, { observe: true }),
      );
  }, 240_000);

  for (const name of cases) {
    const want = expected[name];
    const usage = expected.usage[name];
    const tenantOf = (): Tenant => {
      const tenant = tenants.get(name);
      if (tenant === undefined) throw new Error("not ingested");
      return tenant;
    };

    it(`${name}: ledger, conversations, turns and context items match the spike`, async () => {
      const [ledger] = await admin<
        { spans: number }[]
      >`select count(*)::int as spans from evidence_event where environment_id = ${tenantOf().environmentId} and kind = 'span'`;
      // The ledger holds the spans of the conversations. The retired observer spans (ADR-013) were
      // removed from the corpus, so the count is `want.spans` only (559 and 127).
      expect(ledger?.spans).toBe(want.spans);
      const got = await counts(tenantOf());
      expect(got.conversations).toBe(want.conversations);
      // Turns that come from an `agent.turn` span are exactly the spike's turns ...
      expect(got.turns).toBe(want.turns);
      expect(got.items).toBe(want.retrieved_chunks);
      expect(got.items_with_c1 > 0).toBe(want.retrieved_chunks > 0);
    });

    it(`${name}: M3-M5 and the omissions without observers match the spike (HTTP API, signed-in user)`, async () => {
      const t = tenantOf();
      const cookie = await seedSession(admin, t);
      const base = `/api/environments/${t.environmentId}`;
      const metrics = await getJson<EnvironmentMetrics>(
        server,
        cookie,
        `${base}/metrics`,
      );
      // The spike pinned C6 from observer events, which have no producer any more (ADR-013). C6 is
      // computed at read time from the pipeline spans: `ctxobs` carries `ingest.parse` spans (S10), and
      // its 71 retrieved items all have a known source state (current, N2) with none stale. The other
      // fixtures carry no source reads (S10), so C6 is unavailable and says what unlocks it.
      for (const [id, metric] of Object.entries(usage.metrics)) {
        const got = metrics.metrics.find((m) => m.id === id);
        if (id === "C6" && name === "ctxobs") {
          expect([id, got?.status, got?.numerator, got?.denominator]).toEqual([
            id,
            "available",
            0,
            71,
          ]);
          continue;
        }
        if (id === "C6") {
          expect([id, got?.status, got?.numerator]).toEqual([
            id,
            "unavailable",
            null,
          ]);
          expect(got?.reason).toContain("S10 Source reads");
          continue;
        }
        if ("unavailable" in metric) {
          expect([id, got?.status]).toEqual([id, "unavailable"]);
          expect(got?.reason).toContain(metric.unavailable);
        } else {
          expect([id, got?.numerator, got?.denominator]).toEqual([
            id,
            metric.numerator,
            metric.denominator,
          ]);
        }
      }

      const summary = await getJson<OmissionSummary>(
        server,
        cookie,
        `${base}/omissions/summary`,
      );
      for (const [kind, count] of Object.entries(usage.omissions)) {
        if (kind === "stale_context") {
          // The same as C6: `ctxobs` has source reads, so the kind is available and finds none
          // stale; the other fixtures have none, so it is unavailable and counts nothing.
          const stale = summary.kinds.find((k) => k.kind === kind);
          if (name === "ctxobs") {
            expect([kind, stale?.status, stale?.count]).toEqual([
              kind,
              "available",
              0,
            ]);
            continue;
          }
          expect([kind, stale?.status, stale?.count]).toEqual([
            kind,
            "unavailable",
            null,
          ]);
          expect(stale?.reason).toContain("S10 Source reads");
          continue;
        }
        const got = summary.kinds.find((k) => k.kind === kind);
        if (typeof count === "number") {
          expect([kind, got?.status, got?.count]).toEqual([
            kind,
            "available",
            count,
          ]);
        } else {
          expect([kind, got?.status, got?.count]).toEqual([
            kind,
            "unavailable",
            null,
          ]);
          expect(got?.reason).toContain(count.unavailable);
        }
      }

      // Per conversation: the omissions of the list, grouped by the conversation key.
      const keyOf = new Map(
        (
          await getJson<Page<ConversationSummary>>(
            server,
            cookie,
            `${base}/conversations?limit=100`,
          )
        ).items.map((c) => [c.ref, c.key]),
      );
      const perConversation: Record<
        string,
        Partial<Record<OmissionKind, number>>
      > = {};
      let cursor: string | null = null;
      do {
        const page: OmissionPage = await getJson<OmissionPage>(
          server,
          cookie,
          `${base}/omissions?limit=100${cursor === null ? "" : `&cursor=${encodeURIComponent(cursor)}`}`,
        );
        for (const o of page.items) {
          const key = keyOf.get(o.conversationRef ?? "");
          if (key === undefined)
            throw new Error("omission without conversation");
          const kinds = (perConversation[key] ??= {});
          kinds[o.kind] = (kinds[o.kind] ?? 0) + 1;
        }
        cursor = page.nextCursor;
      } while (cursor !== null);
      const expectedByConversation = Object.fromEntries(
        Object.entries(usage.byConversation).flatMap(([key, kinds]) => {
          const kept = Object.fromEntries(
            Object.entries(kinds).filter(([kind]) => kind !== "stale_context"),
          );
          return Object.keys(kept).length === 0 ? [] : [[key, kept]];
        }),
      );
      expect(perConversation).toEqual(expectedByConversation);
    });

    it(`${name}: tool calls by side match the spike`, async () => {
      const got = await counts(tenantOf());
      expect({
        tool_calls: got.tool_calls,
        client: got.client,
        server: got.server,
      }).toEqual({
        tool_calls: want.tool_calls,
        client: want.tool_calls_client,
        server: want.tool_calls_server,
      });
    });
  }
});

type Attr = string | number | boolean;

interface SpanSpec {
  id: string;
  parent?: string;
  name: string;
  /** OTLP kind: 1 internal, 2 server, 3 client. */
  kind: number;
  /** Start and end in milliseconds after the start of the turn. */
  from: number;
  to: number;
  attrs: Record<string, Attr>;
}

const T0 = 1_800_000_000_000n;
const DEDUP_TRACE = "d3d3d3d3d3d3d3d3d3d3d3d3d3d3d3d3";

function attribute(key: string, value: Attr) {
  if (typeof value === "string") return { key, value: { stringValue: value } };
  if (typeof value === "boolean") return { key, value: { boolValue: value } };
  return Number.isInteger(value)
    ? { key, value: { intValue: String(value) } }
    : { key, value: { doubleValue: value } };
}

/** One OTLP request: the spans of one instrumentation (scope) of the dedup trace. */
function instrumentation(scope: string, spans: SpanSpec[]) {
  return {
    resourceSpans: [
      {
        resource: {
          attributes: [attribute("service.name", "dedup-agent")],
        },
        scopeSpans: [
          {
            scope: { name: scope },
            spans: spans.map((s) => ({
              traceId: DEDUP_TRACE,
              spanId: s.id,
              parentSpanId: s.parent ?? "",
              name: s.name,
              kind: s.kind,
              startTimeUnixNano: String(T0 + BigInt(s.from) * 1_000_000n),
              endTimeUnixNano: String(T0 + BigInt(s.to) * 1_000_000n),
              attributes: Object.entries(s.attrs).map(([k, v]) =>
                attribute(k, v),
              ),
              status: { code: 0 },
            })),
          },
        ],
      },
    ],
  };
}

const IDENTITY = { "session.id": "dedup-session", "user.id": "dedup-user" };

/**
 * The same turn, two search calls and one mail action, as `ctxflow-otel` emits it. The retrieval
 * span is under the server `mcp.tool` span (the shape of the spike).
 */
const ctxflowSpans: SpanSpec[] = [
  {
    id: "c000000000000001",
    name: "agent.turn",
    kind: 1,
    from: 0,
    to: 10_000,
    attrs: {
      ...IDENTITY,
      "gen_ai.operation.name": "invoke_agent",
      "gen_ai.agent.name": "ctxflow-agent",
      "gen_ai.usage.input_tokens": 100,
      "gen_ai.usage.output_tokens": 20,
    },
  },
  {
    id: "c000000000000002",
    parent: "c000000000000001",
    name: "agent.tool_call",
    kind: 1,
    from: 1_000,
    to: 4_000,
    attrs: {
      ...IDENTITY,
      "gen_ai.operation.name": "execute_tool",
      "gen_ai.tool.name": "search_docs",
      "ctxflow.tool.status": "OK",
    },
  },
  {
    id: "c000000000000003",
    parent: "c000000000000002",
    name: "mcp.tool search_docs",
    kind: 2,
    from: 1_200,
    to: 3_800,
    attrs: {
      "mcp.method.name": "tools/call",
      "gen_ai.tool.name": "search_docs",
    },
  },
  {
    id: "c000000000000006",
    parent: "c000000000000003",
    name: "retrieval",
    kind: 1,
    from: 1_300,
    to: 3_700,
    attrs: {
      "retrieval.documents.0.document.id": "chunk-a",
      "retrieval.documents.0.document.score": 0.9,
      "retrieval.documents.1.document.id": "chunk-b",
      "retrieval.documents.1.document.score": 0.7,
    },
  },
  {
    id: "c000000000000004",
    parent: "c000000000000001",
    name: "agent.tool_call",
    kind: 1,
    from: 5_000,
    to: 7_000,
    attrs: {
      ...IDENTITY,
      "gen_ai.operation.name": "execute_tool",
      "gen_ai.tool.name": "send_email",
      "ctxflow.tool.status": "OK",
    },
  },
  {
    id: "c000000000000005",
    parent: "c000000000000004",
    name: "mcp.tool send_email",
    kind: 2,
    from: 5_200,
    to: 6_800,
    attrs: {
      "mcp.method.name": "tools/call",
      "gen_ai.tool.name": "send_email",
    },
  },
];

const run = promisify(execFile);
const apiOf = (t: Tenant) => `/api/environments/${t.environmentId}`;

/** The turns of one trace as the API reads them (`GET .../traces/:ref` links, then each turn). */
async function traceTurns(
  cookie: string,
  t: Tenant,
  traceId: string,
): Promise<TurnDetail[]> {
  const detail = await getJson<TraceDetail>(
    server,
    cookie,
    `${apiOf(t)}/traces/${stableRef(t.environmentId, traceId)}`,
  );
  return Promise.all(
    detail.links.turns.map((turn) =>
      getJson<TurnDetail>(server, cookie, `${apiOf(t)}/turns/${turn.ref}`),
    ),
  );
}

/** The tool calls of the turns as `name/side/kind`, sorted, and the items by call side, in rank order. */
function callsAndItems(turns: TurnDetail[]) {
  const calls = turns.flatMap((t) => t.toolCalls);
  return {
    calls: calls
      .map((c) => ({ tool_name: c.toolName, side: c.side, kind: c.kind }))
      .sort((x, y) =>
        `${x.tool_name}/${x.side}`.localeCompare(`${y.tool_name}/${y.side}`),
      ),
    items: calls.flatMap((c) =>
      c.contextItems.map((i) => ({
        tool_name: c.toolName,
        side: c.side,
        rank: i.rank,
        item_ref: i.ref,
      })),
    ),
  };
}

/** The turns, calls and items of a tenant's environment as the API gives them, comparable across two builds. */
async function snapshot(cookie: string, t: Tenant, traceId: string) {
  const turns = await traceTurns(cookie, t, traceId);
  const strip = <T extends object>(value: T): unknown =>
    JSON.parse(
      JSON.stringify(value, (key, v: unknown) =>
        // The hashed refs of received spans depend on nothing that changes; keep everything else.
        key === "id" && typeof v === "number" ? undefined : v,
      ),
    );
  return strip(turns);
}

describe("the read after a rebuild from the ledger (POST /v1/traces)", () => {
  it("a rebuild from the ledger (span projection dropped, then span:rebuild) reads the same as the incremental projection", async () => {
    const tenant = await seedTenant(admin, "dedup");
    expect(
      (
        await postTraces(
          server,
          tenant.secret,
          instrumentation("ctxflow-otel", ctxflowSpans),
        )
      ).status,
    ).toBe(200);
    const cookie = await seedSession(admin, tenant);
    const base = apiOf(tenant);

    const turns = await traceTurns(cookie, tenant, DEDUP_TRACE);
    expect(turns.map((t) => [t.span.spanRef, t.tokensIn, t.tokensOut])).toEqual(
      [
        [
          stableRef(tenant.environmentId, DEDUP_TRACE, "c000000000000001"),
          100,
          20,
        ],
      ],
    );

    // A tool call has a client and a server row, paired by `pairId`.
    const { calls } = callsAndItems(turns);
    expect(calls.map((c) => `${c.tool_name}/${c.side}`)).toEqual([
      "search_docs/client",
      "search_docs/server",
      "send_email/client",
      "send_email/server",
    ]);
    // The refs are the ids of the links: a conversation ref hashes the environment and its key, a
    // turn ref is `<trace>-<turn span>`.
    const [conversation] = (
      await getJson<Page<ConversationSummary>>(
        server,
        cookie,
        `${base}/conversations`,
      )
    ).items;
    expect(conversation?.ref).toBe(
      stableRef(tenant.environmentId, "dedup-session"),
    );
    const [turn] = (
      await getJson<Page<TurnSummary>>(
        server,
        cookie,
        `${base}/conversations/${conversation?.ref}/turns`,
      )
    ).items;
    expect(turn?.ref).toBe(`${DEDUP_TRACE}-c000000000000001`);

    // A rebuild from the ledger (the span projection dropped, then `span:rebuild`) reads the same.
    const incremental = await snapshot(cookie, tenant, DEDUP_TRACE);
    await admin`delete from span where environment_id = ${tenant.environmentId}`;
    await admin`delete from span_rebuild_cursor where environment_id = ${tenant.environmentId}`;
    await run("pnpm", ["span:rebuild", "--environment", tenant.environmentId], {
      cwd: new URL("../..", import.meta.url),
      env: { ...process.env, CTXFLOW_DATABASE_URL: inject("appUrl") },
    });
    expect(await snapshot(cookie, tenant, DEDUP_TRACE)).toEqual(incremental);
    expect(
      (await getRaw(server, cookie, `${base}/turns/${turn?.ref}`)).status,
    ).toBe(200);
  }, 180_000);
});

/**
 * The ingestion spans that make S9 (index writes) and S10 (source reads): a chunk written and
 * deleted, and a document read. They replace the observer spans (`index.change`, `source.version`,
 * ADR-013), which have no producer any more.
 */
const ingestSpans: PipelineSpan[] = [
  {
    name: "ingest.upsert",
    service: "spike",
    trace: 1,
    span: 1,
    at: "2027-01-15T08:00:00.123Z",
    ids: ["chunk-1"],
    sourceId: "doc-1",
    sourceVersion: "v1",
  },
  {
    name: "ingest.delete",
    service: "spike",
    trace: 2,
    span: 2,
    at: "2027-01-15T08:05:00.000Z",
    ids: ["chunk-1"],
  },
  {
    name: "ingest.parse",
    service: "corpus",
    trace: 3,
    span: 3,
    at: "2027-01-15T08:10:00.000Z",
    sourceId: "doc-1",
    sourceVersion: "v2",
  },
];

describe("ingestion events: ingest.upsert, ingest.delete and ingest.parse (POST /v1/traces)", () => {
  it("shows S9 and S10 with first and last seen, once per span, and isolates tenants", async () => {
    const a = await seedTenant(admin, "ingest-events");
    const b = await seedEnvironment(admin, a, "ingest-events-other");
    const cookie = await seedSession(admin, a);

    expect(
      (await postTraces(server, a.secret, pipelineBody(...ingestSpans))).status,
    ).toBe(200);

    const spansOf = (environmentId: string) =>
      admin<
        { step_kind: string; source_id: string | null; chunks: string[] }[]
      >`
        select s.step_kind, s.step_source_id as source_id,
          coalesce(array_agg(c.chunk_id) filter (where c.chunk_id is not null), '{}') as chunks
        from span s left join span_chunk c on c.span_id = s.id
        where s.environment_id = ${environmentId} and s.step_kind is not null
        group by s.id order by s.seq`;
    expect(await spansOf(a.environmentId)).toEqual([
      { step_kind: "upsert", source_id: "doc-1", chunks: ["chunk-1"] },
      { step_kind: "delete", source_id: null, chunks: ["chunk-1"] },
      { step_kind: "parse", source_id: "doc-1", chunks: [] },
    ]);

    // S9 and S10 are present in the capabilities, with first and last seen (the spans start one
    // second before they end).
    const capabilitiesOf = (environmentId: string) =>
      getJson<EnvironmentCapabilities>(
        server,
        cookie,
        `/api/environments/${environmentId}/capabilities`,
      );
    const seen = async (environmentId: string, id: string) => {
      const signal = (await capabilitiesOf(environmentId)).signals.find(
        (s) => s.signal === id,
      );
      return [signal?.present, signal?.firstSeen, signal?.lastSeen];
    };
    expect(await seen(a.environmentId, "S9")).toEqual([
      true,
      "2027-01-15T07:59:59.123Z",
      "2027-01-15T08:04:59.000Z",
    ]);
    expect(await seen(a.environmentId, "S10")).toEqual([
      true,
      "2027-01-15T08:09:59.000Z",
      "2027-01-15T08:09:59.000Z",
    ]);

    // A pipeline re-sends a span by design: the same span ids add no event, the times do not move.
    expect(
      (await postTraces(server, a.secret, pipelineBody(...ingestSpans))).status,
    ).toBe(200);
    expect(await seen(a.environmentId, "S9")).toEqual([
      true,
      "2027-01-15T07:59:59.123Z",
      "2027-01-15T08:04:59.000Z",
    ]);
    const distinct = (environmentId: string) =>
      admin<{ n: number }[]>`
        select count(distinct (trace_id, span_id))::int as n from span
        where environment_id = ${environmentId} and step_kind is not null`;
    expect((await distinct(a.environmentId))[0]?.n).toBe(3);

    // The same spans in another environment of the project are events of that environment, and the
    // first one is not signalled by them.
    expect(await seen(b.environmentId, "S9")).toEqual([false, null, null]);
    expect(
      (await postTraces(server, b.secret, pipelineBody(...ingestSpans))).status,
    ).toBe(200);
    expect((await distinct(b.environmentId))[0]?.n).toBe(3);
    expect((await seen(b.environmentId, "S10"))[0]).toBe(true);

    // Another tenant sees none of it (RLS, as the app role): not its own context's rows only,
    // and nothing without a context.
    const app = postgres(inject("appUrl"));
    try {
      const visible = async (
        tenantId: string | null,
        projectId: string | null,
      ) =>
        app.begin(async (tx) => {
          if (tenantId !== null) {
            await tx`select set_config('app.tenant_id', ${tenantId}, true)`;
          }
          if (projectId !== null) {
            await tx`select set_config('app.project_id', ${projectId}, true)`;
          }
          const [s] = await tx<
            { n: number }[]
          >`select count(distinct (environment_id, trace_id, span_id))::int as n from span where step_kind is not null`;
          const [c] = await tx<
            { n: number }[]
          >`select count(distinct (c.environment_id, s.trace_id, s.span_id, c.chunk_id))::int as n
            from span_chunk c join span s on s.id = c.span_id`;
          return [s?.n, c?.n];
        });
      const other = await seedTenant(admin, "ingest-events-foreign");
      expect(await visible(other.tenantId, other.projectId)).toEqual([0, 0]);
      expect(await visible(a.tenantId, other.projectId)).toEqual([0, 0]);
      expect(await visible(null, null)).toEqual([0, 0]);
      expect(await visible(a.tenantId, a.projectId)).toEqual([6, 4]);
    } finally {
      await app.end();
    }
  }, 180_000);
});

describe("UC14: traces without a step keep the turns of today (7-2b)", () => {
  /** Posts the spans of one trace as a request. */
  async function send(tenant: Tenant, ...spans: OtlpSpan[]): Promise<void> {
    const res = await postTraces(
      server,
      tenant.secret,
      requestBody("svc", ...spans),
    );
    expect(res.status).toBe(200);
  }
  const cookieOf = (t: Tenant) => seedSession(admin, t);
  /** The turn details of a trace, by turn span (`spanOf(n)`), as the API reads them. */
  async function turnsOfTrace(t: Tenant, n: number) {
    return traceTurns(await cookieOf(t), t, traceOf(n));
  }
  const toolSpans = (turn: TurnDetail) =>
    turn.toolCalls.map((c) => c.id).sort();

  it("the spans of two agents in two steps, with no step or pipeline key, give one turn of the trace that owns every tool call, item and operation", async () => {
    const tenant = await seedTenant(admin, "uc14-agents");
    await send(tenant, ...agentsInSteps(1, false));
    const turns = await turnsOfTrace(tenant, 1);
    // Rule 2: the outermost agent, earliest first; the other agents are no turn of their own.
    expect(turns.every((t) => t.step === null)).toBe(true);
    const turn = {
      toolCalls: turns.flatMap((t) => t.toolCalls),
      outsideTool: {
        operations: turns.flatMap((t) => t.outsideTool.operations),
      },
    };
    expect(turn.toolCalls.map((c) => c.id).sort()).toEqual(
      [spanOf(3), spanOf(7), spanOf(12)].sort(),
    );
    expect(
      turn.toolCalls.flatMap((c) => c.contextItems.map((i) => i.ref)).sort(),
    ).toEqual(["c-1", "c-2", "c-3"]);
    const ops = [
      ...(turn.outsideTool.operations ?? []),
      ...(turn.toolCalls.flatMap((c) => c.activity.operations) ?? []),
    ];
    // The HTTP call under the first tool is the operation of the turn that owns it.
    expect(ops.map((o) => o.span.spanRef)).toContain(
      stableRef(tenant.environmentId, traceOf(1), spanOf(4)),
    );
    const [steps] = await admin<{ n: number }[]>`
      select count(*)::int as n from span
      where environment_id = ${tenant.environmentId} and (step_kind is not null or pipeline_ref is not null)`;
    expect(steps?.n).toBe(0);
  });

  it("a trace with only an LLM call gets its trace-root turn; a trace with only an HTTP call gives an App call with no turn", async () => {
    const tenant = await seedTenant(admin, "uc14-plain");
    await send(
      tenant,
      llmSpan({ trace: 1, span: 1, tokensIn: 7, tokensOut: 8 }),
    );
    await send(tenant, httpSpan({ trace: 2, span: 2 }));
    const turns = await turnsOfTrace(tenant, 1);
    expect(turns.map((t) => [t.tokensIn, t.step])).toEqual([[7, null]]);
    expect(await turnsOfTrace(tenant, 2)).toEqual([]);
  });

  it("a chat CHAIN with a step that has an LLM call keeps its turn, conversation and tokens", async () => {
    const tenant = await seedTenant(admin, "uc14-chain-step");
    await send(
      tenant,
      chainSpan({
        trace: 1,
        span: 1,
        from: 0,
        to: 5000,
        attributes: [attribute("session.id", "chat-1")],
      }),
      stepSpan({
        name: "ocr",
        trace: 1,
        span: 2,
        parent: 1,
        from: 100,
        to: 4000,
      }),
      llmSpan({
        trace: 1,
        span: 3,
        parent: 2,
        from: 200,
        to: 3000,
        tokensIn: 11,
        tokensOut: 12,
      }),
    );
    const turns = await turnsOfTrace(tenant, 1);
    expect(
      turns.map((t) => [t.tokensIn, t.step?.stepName, t.conversation !== null]),
    ).toEqual([[11, "ocr", true]]);
  });

  it("an HTTP call in an agentless step under the tool of a chat agent is of that tool and turn, and names the step", async () => {
    const tenant = await seedTenant(admin, "uc14-tool-step");
    await send(
      tenant,
      agentSpan({
        agent: "chat",
        trace: 1,
        span: 1,
        from: 0,
        to: 5000,
        attributes: [attribute("gen_ai.conversation.id", "conv-1")],
      }),
      toolSpan({
        tool: "upload",
        trace: 1,
        span: 2,
        parent: 1,
        from: 100,
        to: 4000,
      }),
      stepSpan({
        name: "ocr",
        trace: 1,
        span: 3,
        parent: 2,
        from: 200,
        to: 3000,
      }),
      httpSpan({ trace: 1, span: 4, parent: 3, from: 300, to: 400 }),
    );
    const [turn] = await turnsOfTrace(tenant, 1);
    expect(turn?.span.spanRef).toBe(
      stableRef(tenant.environmentId, traceOf(1), spanOf(1)),
    );
    const upload = turn.toolCalls.find((c) => c.id === spanOf(2));
    expect(upload?.activity.operations.map((o) => o.span.spanRef)).toEqual([
      stableRef(tenant.environmentId, traceOf(1), spanOf(4)),
    ]);
  });

  it("an HTTP call under data.write keeps the turn of the agent, or of the trace-root LLM call", async () => {
    const tenant = await seedTenant(admin, "uc14-data-write");
    await send(
      tenant,
      agentSpan({ agent: "writer", trace: 1, span: 1, from: 0, to: 5000 }),
      dataWriteSpan({ trace: 1, span: 2, parent: 1, from: 100, to: 4000 }),
      httpSpan({ trace: 1, span: 3, parent: 2, from: 200, to: 300 }),
    );
    await send(
      tenant,
      llmSpan({
        trace: 2,
        span: 11,
        from: 0,
        to: 5000,
        tokensIn: 1,
        tokensOut: 2,
      }),
      dataWriteSpan({ trace: 2, span: 12, parent: 11, from: 100, to: 4000 }),
      httpSpan({ trace: 2, span: 13, parent: 12, from: 200, to: 300 }),
    );
    const opsOfTurn = (turn: TurnDetail | undefined) =>
      turn?.outsideTool.operations.map((o) => o.span.spanRef);
    const [first] = await turnsOfTrace(tenant, 1);
    const [second] = await turnsOfTrace(tenant, 2);
    expect(first?.span.spanRef).toBe(
      stableRef(tenant.environmentId, traceOf(1), spanOf(1)),
    );
    expect(opsOfTurn(first)).toEqual([
      stableRef(tenant.environmentId, traceOf(1), spanOf(3)),
    ]);
    expect(second?.span.spanRef).toBe(
      stableRef(tenant.environmentId, traceOf(2), spanOf(11)),
    );
    expect(opsOfTurn(second)).toEqual([
      stableRef(tenant.environmentId, traceOf(2), spanOf(13)),
    ]);
  });

  it("an LLM call inside ingest.run with no agent gives the synthesized turn of the trace", async () => {
    const tenant = await seedTenant(admin, "uc14-ingest-llm");
    await send(
      tenant,
      otlpSpan({
        name: "ingest.run",
        trace: 1,
        span: 1,
        from: 0,
        to: 5000,
        attributes: [attribute("ctxflow.ingest.operation", "run")],
      }),
      llmSpan({
        trace: 1,
        span: 2,
        parent: 1,
        from: 100,
        to: 4000,
        tokensIn: 5,
        tokensOut: 6,
      }),
    );
    const turns = await turnsOfTrace(tenant, 1);
    expect(turns.map((t) => [t.tokensIn, t.conversation])).toEqual([[5, null]]);
  });

  it("two sibling agents under a CHAIN with usage, in a step: each turn has its own usage, tools and items, and the CHAIN lends none", async () => {
    const tenant = await seedTenant(admin, "uc14-siblings");
    await send(
      tenant,
      stepSpan({ name: "fan", trace: 1, span: 1, from: 0, to: 9000 }),
      chainSpan({
        trace: 1,
        span: 2,
        parent: 1,
        from: 50,
        to: 8000,
        tokensIn: 100,
        tokensOut: 100,
      }),
      agentSpan({
        agent: "a",
        trace: 1,
        span: 3,
        parent: 2,
        from: 100,
        to: 3000,
      }),
      llmSpan({
        trace: 1,
        span: 4,
        parent: 3,
        from: 200,
        to: 2900,
        tokensIn: 7,
        tokensOut: 1,
      }),
      toolSpan({
        tool: "search",
        trace: 1,
        span: 5,
        parent: 3,
        from: 300,
        to: 400,
        items: { ids: ["c-1"], hashes: ["a".repeat(64)] },
      }),
      agentSpan({
        agent: "b",
        trace: 1,
        span: 6,
        parent: 2,
        from: 3500,
        to: 7500,
      }),
      llmSpan({
        trace: 1,
        span: 7,
        parent: 6,
        from: 3600,
        to: 7400,
        tokensIn: 3,
        tokensOut: 1,
      }),
    );
    const turns = await turnsOfTrace(tenant, 1);
    expect(
      turns.map((t) => [t.span.spanRef, t.tokensIn, t.step?.stepName]),
    ).toEqual([
      [stableRef(tenant.environmentId, traceOf(1), spanOf(3)), 7, "fan"],
      [stableRef(tenant.environmentId, traceOf(1), spanOf(6)), 3, "fan"],
    ]);
    expect(
      turns.map((t) =>
        t.toolCalls.flatMap((c) => c.contextItems.map((i) => i.ref)),
      ),
    ).toEqual([["c-1"], []]);
    expect(toolSpans(turns[0]!)).toEqual([spanOf(5)]);
  });
});
