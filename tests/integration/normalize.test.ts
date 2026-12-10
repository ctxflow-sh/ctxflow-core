import { readFileSync } from "node:fs";
import { gunzipSync } from "node:zlib";
import postgres from "postgres";
import { afterAll, beforeAll, describe, expect, inject, it } from "vitest";
import {
  getJson,
  getRaw,
  ingestFixture,
  isNormalized,
  postTraces,
  resetDerived,
  runTaskUntil,
  startServer,
  waitNormalized,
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
  requestBody,
  spanOf,
  stepSpan,
  toolSpan,
  type OtlpSpan,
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
  TurnSummary,
} from "../../shared/agent-read";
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

interface FixtureSpan {
  traceId: string;
  name: string;
}

/** Spans of an OTLP fixture (the requests of `<name>.otlp.json.gz`). */
function fixtureSpans(name: string): FixtureSpan[] {
  const requests = JSON.parse(
    gunzipSync(readFileSync(fixture(`${name}.otlp.json.gz`))).toString("utf8"),
  ) as {
    resourceSpans: { scopeSpans: { spans: FixtureSpan[] }[] }[];
  }[];
  return requests.flatMap((r) =>
    r.resourceSpans.flatMap((rs) => rs.scopeSpans.flatMap((ss) => ss.spans)),
  );
}

/**
 * Traces with server-side activity but no `agent.turn` span (an MCP call that arrived without
 * the agent's trace context). The spike views count only `agent.turn` spans; the normalizer
 * synthesizes one turn on the root of such a trace (dedup rule 2).
 */
function tracesWithoutTurnSpan(spans: FixtureSpan[]): number {
  const withTurn = new Set(
    spans.filter((s) => s.name === "agent.turn").map((s) => s.traceId),
  );
  return new Set(
    spans
      .filter(
        (s) =>
          !withTurn.has(s.traceId) &&
          (s.name.startsWith("mcp.tool ") || s.name === "retrieval"),
      )
      .map((s) => s.traceId),
  ).size;
}

/** Canonical counts of one environment. */
async function counts(t: Tenant) {
  const [row] = await admin<
    {
      conversations: number;
      turns: number;
      synthesized_turns: number;
      tool_calls: number;
      client: number;
      server: number;
      items: number;
      items_with_c1: number;
    }[]
  >`
    select
      (select count(*) from conversation where environment_id = ${t.environmentId})::int as conversations,
      (select count(*) from turn where environment_id = ${t.environmentId} and method <> 'trace-root')::int as turns,
      (select count(*) from turn where environment_id = ${t.environmentId} and method = 'trace-root')::int as synthesized_turns,
      (select count(*) from tool_call where environment_id = ${t.environmentId})::int as tool_calls,
      (select count(*) from tool_call where environment_id = ${t.environmentId} and side = 'client')::int as client,
      (select count(*) from tool_call where environment_id = ${t.environmentId} and side = 'server')::int as server,
      (select count(*) from context_item where environment_id = ${t.environmentId} and kind = 'chunk')::int as items,
      (select count(*) from context_item where environment_id = ${t.environmentId} and kind = 'chunk' and declared_c1 is not null)::int as items_with_c1`;
  if (row === undefined) throw new Error("no counts");
  return row;
}

describe("normalizer parity with the spike views (POST /v1/traces)", () => {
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
      // ... and the normalizer adds one synthesized turn per trace that has no turn span.
      expect(got.synthesized_turns).toBe(
        tracesWithoutTurnSpan(fixtureSpans(name)),
      );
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

/** Two documents as `retrieval.documents.*` keys. */
const documents = {
  "retrieval.documents.0.document.id": "chunk-a",
  "retrieval.documents.0.document.score": 0.9,
  "retrieval.documents.1.document.id": "chunk-b",
  "retrieval.documents.1.document.score": 0.7,
};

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

/** The same calls seen by an OpenInference instrumentation (AGENT, TOOL, RETRIEVER with documents). */
const openInferenceSpans: SpanSpec[] = [
  {
    id: "0e00000000000001",
    name: "agent",
    kind: 1,
    from: 20,
    to: 9_980,
    attrs: {
      ...IDENTITY,
      "openinference.span.kind": "AGENT",
      "llm.token_count.prompt": 100,
      "llm.token_count.completion": 20,
    },
  },
  {
    id: "0e00000000000002",
    parent: "0e00000000000001",
    name: "search_docs",
    kind: 1,
    from: 1_050,
    to: 3_950,
    attrs: { "openinference.span.kind": "TOOL", "tool.name": "search_docs" },
  },
  {
    id: "0e00000000000003",
    parent: "0e00000000000002",
    name: "retrieve",
    kind: 1,
    from: 1_250,
    to: 3_750,
    attrs: {
      "openinference.span.kind": "RETRIEVER",
      "retrieval.documents.0.document.id": "chunk-a",
      "retrieval.documents.0.document.score": 0.9,
      "retrieval.documents.1.document.id": "chunk-b",
      "retrieval.documents.1.document.score": 0.7,
    },
  },
  {
    id: "0e00000000000004",
    parent: "0e00000000000001",
    name: "send_email",
    kind: 1,
    from: 5_050,
    to: 6_950,
    attrs: { "openinference.span.kind": "TOOL", "tool.name": "send_email" },
  },
];

/** Canonical rows by natural key, without ids or timestamps: comparable across two builds. */
async function snapshot(t: Tenant) {
  const turns = await admin`
    select trace_id, root_span_id, seq, tokens_in, tokens_out, status, closed, method, adapter, evidence_ids
    from turn where environment_id = ${t.environmentId} order by trace_id, root_span_id`;
  const toolCalls = await admin`
    select t.trace_id, c.span_ref, c.tool_name, c.side, c.kind, c.status, c.pair_id, c.method, c.adapter, c.evidence_ids
    from tool_call c join turn t on t.id = c.turn_id
    where c.environment_id = ${t.environmentId} order by c.span_ref`;
  const items = await admin`
    select c.span_ref, i.rank, i.kind, i.item_ref, i.score, i.evidence_ids
    from context_item i join tool_call c on c.id = i.tool_call_id
    where i.environment_id = ${t.environmentId} order by c.span_ref, i.rank`;
  return JSON.parse(JSON.stringify({ turns, toolCalls, items })) as unknown;
}

/** Context items of the environment with the side of their tool call. */
async function itemsOf(t: Tenant) {
  return admin<
    { tool_name: string; side: string; rank: number; item_ref: string }[]
  >`
    select c.tool_name, c.side, i.rank, i.item_ref from context_item i
    join tool_call c on c.id = i.tool_call_id
    where i.environment_id = ${t.environmentId} order by c.side, i.rank`;
}

describe("two dialects on the same turn (POST /v1/traces)", () => {
  it("gives one turn, one tool call per side and call, items once; incremental equals rebuild", async () => {
    const tenant = await seedTenant(admin, "dedup");
    for (const body of [
      instrumentation("ctxflow-otel", ctxflowSpans),
      instrumentation(
        "openinference.instrumentation.langchain",
        openInferenceSpans,
      ),
    ]) {
      expect((await postTraces(server, tenant.secret, body)).status).toBe(200);
    }
    await waitNormalized(admin, tenant);

    const turns = await admin<
      { root_span_id: string; tokens_in: string; tokens_out: string }[]
    >`select root_span_id, tokens_in, tokens_out from turn where environment_id = ${tenant.environmentId}`;
    expect(turns).toEqual([
      { root_span_id: "c000000000000001", tokens_in: "100", tokens_out: "20" },
    ]);

    // One client and one server row per real call, paired by `pair_id`.
    const calls = await admin<{ tool_name: string; side: string }[]>`
      select tool_name, side from tool_call
      where environment_id = ${tenant.environmentId} order by tool_name, side`;
    expect(calls).toEqual([
      { tool_name: "search_docs", side: "client" },
      { tool_name: "search_docs", side: "server" },
      { tool_name: "send_email", side: "client" },
      { tool_name: "send_email", side: "server" },
    ]);
    const pairs = await admin<{ tool_name: string; sides: number }[]>`
      select tool_name, count(distinct side)::int as sides from tool_call
      where environment_id = ${tenant.environmentId} group by tool_name, pair_id order by tool_name`;
    expect(pairs).toEqual([
      { tool_name: "search_docs", sides: 2 },
      { tool_name: "send_email", sides: 2 },
    ]);

    // A client/server pair is one real call, so each chunk lives once, on the server side.
    expect(await itemsOf(tenant)).toEqual([
      {
        tool_name: "search_docs",
        side: "server",
        rank: 0,
        item_ref: "chunk-a",
      },
      {
        tool_name: "search_docs",
        side: "server",
        rank: 1,
        item_ref: "chunk-b",
      },
    ]);

    // Rebuild from the ledger gives the same rows as the incremental run: after the reset the
    // cursor is 0 and `normalize:sweep` rebuilds the environment.
    const incremental = await snapshot(tenant);

    // 5-5: the refs are the ids of the links. Read them over the API, check them against the SQL
    // rule of the refs, and keep them over the rebuild.
    const cookie = await seedSession(admin, tenant);
    const base = `/api/environments/${tenant.environmentId}`;
    const refsOf = async () => {
      const [conversation] = (
        await getJson<Page<ConversationSummary>>(
          server,
          cookie,
          `${base}/conversations`,
        )
      ).items;
      if (conversation === undefined) throw new Error("no conversation");
      const [turn] = (
        await getJson<Page<TurnSummary>>(
          server,
          cookie,
          `${base}/conversations/${conversation.ref}/turns`,
        )
      ).items;
      if (turn === undefined) throw new Error("no turn");
      return { conversation, turn };
    };
    const before = await refsOf();
    const [migrated] = await admin<{ conversation: string; turn: string }[]>`
      select c.conversation_key as conversation, t.trace_id || '-' || t.root_span_id as turn
      from conversation c join turn t on t.conversation_id = c.id
      where c.environment_id = ${tenant.environmentId}`;
    // A conversation ref is its key as base64url; a turn ref is `<trace>-<turn span>`.
    expect(before.conversation.ref).toBe(
      Buffer.from(migrated?.conversation ?? "", "utf8").toString("base64url"),
    );
    expect(before.turn.ref).toBe(migrated?.turn);

    await resetDerived(admin, tenant);
    await runTaskUntil(server, "normalize:sweep", () =>
      isNormalized(admin, tenant),
    );
    expect(await snapshot(tenant)).toEqual(incremental);

    const after = await refsOf();
    expect(after.conversation.id).toBe(before.conversation.id);
    expect(after.conversation.ref).toBe(before.conversation.ref);
    expect(after.turn.ref).toBe(before.turn.ref);
    expect(
      (await getRaw(server, cookie, `${base}/turns/${before.turn.ref}`)).status,
    ).toBe(200);
    expect(
      (
        await getRaw(
          server,
          cookie,
          `${base}/conversations/${before.conversation.ref}/turns`,
        )
      ).status,
    ).toBe(200);
  }, 180_000);

  it("merges a tool that wraps a retriever (OpenInference) with the ctxflow call whose documents are on the server span", async () => {
    // ctxflow: documents on the server `mcp.tool` span; OpenInference: TOOL containing a RETRIEVER.
    const serverDocs = ctxflowSpans
      .filter((s) => s.id !== "c000000000000006")
      .map((s) =>
        s.id === "c000000000000003"
          ? { ...s, attrs: { ...s.attrs, ...documents } }
          : s,
      );
    const tenant = await seedTenant(admin, "dedup-kind");
    for (const body of [
      instrumentation("ctxflow-otel", serverDocs),
      instrumentation(
        "openinference.instrumentation.langchain",
        openInferenceSpans,
      ),
    ]) {
      expect((await postTraces(server, tenant.secret, body)).status).toBe(200);
    }
    await waitNormalized(admin, tenant);
    const calls = await admin<
      { tool_name: string; side: string; kind: string }[]
    >`select tool_name, side, kind from tool_call
      where environment_id = ${tenant.environmentId} order by tool_name, side`;
    // The client call is `retrieval` (the OpenInference RETRIEVER inside its TOOL). The server
    // call stays `tool`: its documents are keys on the `mcp.tool` span itself, and only a
    // retrieval span or RETRIEVER makes a call `retrieval`.
    expect(calls).toEqual([
      { tool_name: "search_docs", side: "client", kind: "retrieval" },
      { tool_name: "search_docs", side: "server", kind: "tool" },
      { tool_name: "send_email", side: "client", kind: "tool" },
      { tool_name: "send_email", side: "server", kind: "tool" },
    ]);
    // The pair is one call: its items live once, on the server side.
    expect(await itemsOf(tenant)).toEqual([
      {
        tool_name: "search_docs",
        side: "server",
        rank: 0,
        item_ref: "chunk-a",
      },
      {
        tool_name: "search_docs",
        side: "server",
        rank: 1,
        item_ref: "chunk-b",
      },
    ]);
  });

  it("takes the side of an ancestor written by two dialects the same way in any arrival order", async () => {
    // One span (c..03) is `mcp.tool` for ctxflow (server) and a TOOL for OpenInference (client);
    // the retrieval under it names no side and must follow the one winning side, not the order.
    const ctxflow = ctxflowSpans.filter((s) =>
      ["c000000000000001", "c000000000000003", "c000000000000006"].includes(
        s.id,
      ),
    );
    const sameSpanTool: SpanSpec[] = [
      {
        id: "c000000000000003",
        parent: "c000000000000001",
        name: "search_docs",
        kind: 1,
        from: 1_200,
        to: 3_800,
        attrs: {
          "openinference.span.kind": "TOOL",
          "tool.name": "search_docs",
        },
      },
    ];
    const bodies = [
      instrumentation("ctxflow-otel", ctxflow),
      instrumentation("openinference.instrumentation.langchain", sameSpanTool),
    ];
    const results: unknown[] = [];
    for (const order of [bodies, [...bodies].reverse()]) {
      const tenant = await seedTenant(admin, "dedup-order");
      for (const body of order) {
        expect((await postTraces(server, tenant.secret, body)).status).toBe(
          200,
        );
      }
      await waitNormalized(admin, tenant);
      const calls = await admin<
        { tool_name: string; side: string; kind: string }[]
      >`select tool_name, side, kind from tool_call
        where environment_id = ${tenant.environmentId} order by tool_name, side`;
      results.push({ calls, items: await itemsOf(tenant) });
    }
    expect(results[1]).toEqual(results[0]);
    expect(results[0]).toEqual({
      calls: [{ tool_name: "search_docs", side: "server", kind: "retrieval" }],
      items: [
        {
          tool_name: "search_docs",
          side: "server",
          rank: 0,
          item_ref: "chunk-a",
        },
        {
          tool_name: "search_docs",
          side: "server",
          rank: 1,
          item_ref: "chunk-b",
        },
      ],
    });
  });
});

/** One observer span (`index.change` or `source.version`), a root span of the worker's own trace. */
interface ObserverSpan {
  name: string;
  id: string;
  attrs: Record<string, Attr>;
}
function observerBody(spans: ObserverSpan[]) {
  return {
    resourceSpans: [
      {
        resource: {
          attributes: [attribute("service.name", "ctxflow-edge-worker")],
        },
        scopeSpans: [
          {
            scope: { name: "ctxflow.edge.observe" },
            spans: spans.map((s, i) => ({
              traceId: `0b5e${String(i).padStart(2, "0")}`.padEnd(32, "0"),
              spanId: s.id,
              parentSpanId: "",
              name: s.name,
              kind: 1,
              startTimeUnixNano: String(T0 + BigInt(i) * 1_000_000n),
              endTimeUnixNano: String(T0 + BigInt(i) * 1_000_000n),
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

const INDEX_ATTRS = {
  "ctxflow.observe.index": "spike",
  "ctxflow.observe.level": "N2",
  "ctxflow.observe.observed_at": "2027-01-15T08:00:00.123456Z",
  "ctxflow.observe.since": "2027-01-15T07:59:00.000000Z",
  "ctxflow.observe.poll_interval_s": 60,
  "ctxflow.observe.config_version": "spike@1+0123456789abcdef",
};
const observerSpans: ObserverSpan[] = [
  {
    name: "index.change",
    id: "e000000000000001",
    attrs: {
      ...INDEX_ATTRS,
      "ctxflow.observe.chunk_id": "chunk-1",
      "ctxflow.observe.op": "insert",
      "ctxflow.observe.version": "v1",
      "ctxflow.observe.text_hash": "ab".repeat(32),
      "ctxflow.observe.event_id": "ev-index-1",
      "ctxflow.observe.resync": true,
      "ctxflow.source_id": "doc-1",
      "ctxflow.source_version": "v1",
    },
  },
  {
    name: "index.change",
    id: "e000000000000002",
    attrs: {
      ...INDEX_ATTRS,
      "ctxflow.observe.chunk_id": "chunk-1",
      "ctxflow.observe.op": "delete",
      "ctxflow.observe.version": "v1",
      "ctxflow.observe.event_id": "ev-index-2",
    },
  },
  {
    name: "source.version",
    id: "e000000000000003",
    attrs: {
      "ctxflow.observe.source": "corpus",
      "ctxflow.source_id": "doc-1",
      "ctxflow.observe.op": "update",
      "ctxflow.observe.version": "v2",
      "ctxflow.observe.level": "N1",
      "ctxflow.observe.observed_at": "2027-01-15T08:00:00.000000Z",
      "ctxflow.observe.poll_interval_s": 30,
      "ctxflow.observe.etag": "etag-2",
      "ctxflow.observe.last_modified": "2027-01-15T07:30:00.000000Z",
      "ctxflow.observe.size": 2048,
      "ctxflow.observe.event_id": "ev-source-1",
    },
  },
];
/** Malformed: no `chunk_id` (it must be flagged and written nowhere, the chain goes on). */
const malformedSpan: ObserverSpan = {
  name: "index.change",
  id: "e000000000000004",
  attrs: {
    ...INDEX_ATTRS,
    "ctxflow.observe.op": "insert",
    "ctxflow.observe.event_id": "ev-index-bad",
  },
};

describe("observer events: index.change and source.version (POST /v1/traces)", () => {
  it("writes index_event and source_event once, shows S9 and S10 and isolates tenants", async () => {
    const a = await seedTenant(admin, "observe");
    const b = await seedEnvironment(admin, a, "observe-other");
    const cookie = await seedSession(admin, a);

    expect(
      (await postTraces(server, a.secret, observerBody(observerSpans))).status,
    ).toBe(200);
    expect(
      (await postTraces(server, a.secret, observerBody([malformedSpan])))
        .status,
    ).toBe(200);
    await waitNormalized(admin, a);

    const indexRows = () => admin<
      Record<string, string | number | boolean | null>[]
    >`select event_id, index_name, chunk_id, op, version, text_hash, level, resync,
        poll_interval_s, config_version, source_id, source_version, evidence_ids::text[] as evidence,
        since is not null as has_since,
        to_char(observed_at at time zone 'UTC', 'HH24:MI:SS.US') as observed_time
      from index_event where environment_id = ${a.environmentId} order by event_id`;
    const sourceRows = () => admin<
      Record<string, string | number | boolean | null>[]
    >`select event_id, source_name, source_id, op, version, level, etag, size::int as size,
        poll_interval_s, last_modified is not null as has_last_modified, evidence_ids::text[] as evidence
      from source_event where environment_id = ${a.environmentId} order by event_id`;

    const index = await indexRows();
    expect(index.map((r) => [r["event_id"], r["op"]])).toEqual([
      ["ev-index-1", "insert"],
      ["ev-index-2", "delete"],
    ]);
    expect(index[0]).toMatchObject({
      index_name: "spike",
      chunk_id: "chunk-1",
      version: "v1",
      text_hash: "ab".repeat(32),
      level: "N2",
      resync: true,
      poll_interval_s: 60,
      config_version: "spike@1+0123456789abcdef",
      source_id: "doc-1",
      source_version: "v1",
      has_since: true,
      observed_time: "08:00:00.123456",
    });
    // A delete keeps the last version seen.
    expect(index[1]).toMatchObject({
      resync: false,
      text_hash: null,
      version: "v1",
    });
    const source = await sourceRows();
    expect(source).toHaveLength(1);
    expect(source[0]).toMatchObject({
      source_name: "corpus",
      source_id: "doc-1",
      op: "update",
      version: "v2",
      level: "N1",
      etag: "etag-2",
      size: 2048,
      poll_interval_s: 30,
      has_last_modified: true,
    });
    // Each row cites the ledger span it came from.
    expect(index[0]?.["evidence"]).toHaveLength(1);
    expect(source[0]?.["evidence"]).toHaveLength(1);

    // The edge re-sends a poll by design: the same event ids add no row, and keep the evidence.
    const before = [index, source];
    expect(
      (await postTraces(server, a.secret, observerBody(observerSpans))).status,
    ).toBe(200);
    await waitNormalized(admin, a);
    expect([await indexRows(), await sourceRows()]).toEqual(before);

    // The same event ids in another environment of the project are rows of that environment.
    expect(
      (await postTraces(server, b.secret, observerBody(observerSpans))).status,
    ).toBe(200);
    await waitNormalized(admin, b);
    const perEnvironment = await admin<{ environment_id: string; n: number }[]>`
      select environment_id, count(*)::int as n from index_event
      where project_id = ${a.projectId} group by environment_id order by environment_id`;
    expect(perEnvironment.map((r) => r.n)).toEqual([2, 2]);

    // S9 and S10 are present in the capabilities, with first and last seen.
    const capabilities = await getJson<EnvironmentCapabilities>(
      server,
      cookie,
      `/api/environments/${a.environmentId}/capabilities`,
    );
    for (const id of ["S9", "S10"]) {
      const signal = capabilities.signals.find((s) => s.signal === id);
      expect(signal?.present, id).toBe(true);
      expect(signal?.firstSeen, id).not.toBeNull();
      expect(signal?.lastSeen, id).not.toBeNull();
    }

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
          const [i] = await tx<
            { n: number }[]
          >`select count(*)::int as n from index_event`;
          const [s] = await tx<
            { n: number }[]
          >`select count(*)::int as n from source_event`;
          return [i?.n, s?.n];
        });
      const other = await seedTenant(admin, "observe-foreign");
      expect(await visible(other.tenantId, other.projectId)).toEqual([0, 0]);
      expect(await visible(a.tenantId, other.projectId)).toEqual([0, 0]);
      expect(await visible(null, null)).toEqual([0, 0]);
      expect(await visible(a.tenantId, a.projectId)).toEqual([4, 2]);
    } finally {
      await app.end();
    }
  }, 180_000);
});

describe("UC14: traces without a step keep the turns of today (7-2b)", () => {
  /** Posts the spans of one trace as a request and waits for the normalizer. */
  async function send(tenant: Tenant, ...spans: OtlpSpan[]): Promise<void> {
    const res = await postTraces(
      server,
      tenant.secret,
      requestBody("svc", ...spans),
    );
    expect(res.status).toBe(200);
    await waitNormalized(admin, tenant);
  }

  it("the spans of two agents in two steps, with no step or pipeline key, give one turn of the trace that owns every tool call, item and operation", async () => {
    const tenant = await seedTenant(admin, "uc14-agents");
    await send(tenant, ...agentsInSteps(1, false));
    const turns = await admin<
      { root_span_id: string; step_span_ref: string | null }[]
    >`select root_span_id, step_span_ref from turn where environment_id = ${tenant.environmentId}`;
    // Rule 2: the outermost agent, earliest first; the other agents are no turn of their own.
    expect(turns).toEqual([{ root_span_id: spanOf(2), step_span_ref: null }]);
    const tools = await admin<{ span_ref: string; root: string }[]>`
      select c.span_ref, t.root_span_id as root from tool_call c join turn t on t.id = c.turn_id
      where c.environment_id = ${tenant.environmentId} order by c.span_ref`;
    expect(tools.map((t) => [t.span_ref, t.root])).toEqual([
      [spanOf(3), spanOf(2)],
      [spanOf(7), spanOf(2)],
      [spanOf(12), spanOf(2)],
    ]);
    const items = await admin<{ item_ref: string; root: string }[]>`
      select i.item_ref, t.root_span_id as root from context_item i join tool_call c on c.id = i.tool_call_id join turn t on t.id = c.turn_id
      where i.environment_id = ${tenant.environmentId} order by i.item_ref`;
    expect(items.map((i) => [i.item_ref, i.root])).toEqual([
      ["c-1", spanOf(2)],
      ["c-2", spanOf(2)],
      ["c-3", spanOf(2)],
    ]);
    const ops = await admin<
      { span_ref: string; step_span_ref: string | null; root: string | null }[]
    >`select o.span_ref, o.step_span_ref, t.root_span_id as root
      from call_operation o left join turn t on t.id = o.turn_id
      where o.environment_id = ${tenant.environmentId} order by o.span_ref`;
    expect(ops).toEqual([
      { span_ref: spanOf(4), step_span_ref: null, root: spanOf(2) },
      { span_ref: spanOf(9), step_span_ref: null, root: spanOf(2) },
    ]);
    const [steps] = await admin<{ n: number }[]>`
      select (select count(*) from step where environment_id = ${tenant.environmentId})::int
           + (select count(*) from pipeline where environment_id = ${tenant.environmentId})::int as n`;
    expect(steps?.n).toBe(0);
  });

  it("a trace with only an LLM call gets its trace-root turn; a trace with only an HTTP call gives an App call with no turn", async () => {
    const tenant = await seedTenant(admin, "uc14-plain");
    await send(
      tenant,
      llmSpan({
        trace: 1,
        span: 1,
        tokensIn: 7,
        tokensOut: 8,
      }),
    );
    await send(tenant, httpSpan({ trace: 2, span: 2 }));
    const turns = await admin<
      {
        root_span_id: string;
        method: string;
        step_span_ref: string | null;
        tokens_in: number | null;
      }[]
    >`select root_span_id, method, step_span_ref, tokens_in::int from turn where environment_id = ${tenant.environmentId}`;
    expect(turns).toEqual([
      {
        root_span_id: spanOf(1),
        method: "trace-root",
        step_span_ref: null,
        tokens_in: 7,
      },
    ]);
    const ops = await admin<
      {
        span_ref: string;
        turn_id: number | null;
        step_span_ref: string | null;
      }[]
    >`select span_ref, turn_id, step_span_ref from call_operation where environment_id = ${tenant.environmentId}`;
    expect(ops).toEqual([
      { span_ref: spanOf(2), turn_id: null, step_span_ref: null },
    ]);
  });

  interface TurnRow {
    root_span_id: string;
    method: string;
    step_span_ref: string | null;
    tokens_in: number | null;
    conversation: boolean;
  }
  const turnsOf = (tenant: Tenant) => admin<TurnRow[]>`
    select root_span_id, method, step_span_ref, tokens_in::int, conversation_id is not null as conversation
    from turn where environment_id = ${tenant.environmentId} order by root_span_id`;
  interface OpRow {
    span_ref: string;
    tool: string | null;
    root: string | null;
    step_span_ref: string | null;
  }
  const opsOf = (tenant: Tenant) => admin<OpRow[]>`
    select o.span_ref, c.span_ref as tool, t.root_span_id as root, o.step_span_ref
    from call_operation o
    left join tool_call c on c.id = o.tool_call_id
    left join turn t on t.id = o.turn_id
    where o.environment_id = ${tenant.environmentId} order by o.span_ref`;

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
    expect(await turnsOf(tenant)).toEqual([
      {
        root_span_id: spanOf(1),
        method: expect.any(String),
        step_span_ref: null,
        tokens_in: 11,
        conversation: true,
      },
    ]);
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
    expect(await opsOf(tenant)).toEqual([
      {
        span_ref: spanOf(4),
        tool: spanOf(2),
        root: spanOf(1),
        step_span_ref: spanOf(3),
      },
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
    expect(await opsOf(tenant)).toEqual([
      {
        span_ref: spanOf(3),
        tool: null,
        root: spanOf(1),
        step_span_ref: spanOf(2),
      },
      {
        span_ref: spanOf(13),
        tool: null,
        root: spanOf(11),
        step_span_ref: spanOf(12),
      },
    ]);
  });

  it("an LLM call inside ingest.run with no agent gives the synthesized turn of the trace", async () => {
    const tenant = await seedTenant(admin, "uc14-ingest-llm");
    await send(
      tenant,
      otlpSpan({ name: "ingest.run", trace: 1, span: 1, from: 0, to: 5000 }),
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
    expect(await turnsOf(tenant)).toEqual([
      {
        root_span_id: spanOf(1),
        method: "trace-root",
        step_span_ref: null,
        tokens_in: 5,
        conversation: false,
      },
    ]);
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
    const turns = await turnsOf(tenant);
    expect(
      turns.map((t) => [t.root_span_id, t.tokens_in, t.step_span_ref]),
    ).toEqual([
      [spanOf(3), 7, spanOf(1)],
      [spanOf(6), 3, spanOf(1)],
    ]);
    const items = await admin<{ root: string; item_ref: string }[]>`
      select t.root_span_id as root, i.item_ref from context_item i join tool_call c on c.id = i.tool_call_id join turn t on t.id = c.turn_id
      where i.environment_id = ${tenant.environmentId}`;
    expect(items).toEqual([{ root: spanOf(3), item_ref: "c-1" }]);
  });
});
