import { readFileSync } from "node:fs";
import { gunzipSync } from "node:zlib";
import postgres from "postgres";
import { afterAll, beforeAll, describe, expect, inject, it } from "vitest";
import {
  getJson,
  postTraces,
  startServer,
  waitNormalized,
  type RunningServer,
} from "./harness.ts";
import { seedSession, seedTenant, type Tenant } from "./seed.ts";
import type { ConversationSummary, Page } from "../../shared/agent-read";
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
}

type Unavailable = { unavailable: string };

/** Spike figures of M3-M5, M8 and the omissions of one database (see `usage.note`). */
interface Usage {
  metrics: Record<
    string,
    { numerator: number; denominator: number } | Unavailable
  >;
  omissions: Record<string, number | Unavailable>;
  /** Omission counts per conversation key and kind. */
  byConversation: Record<string, Partial<Record<OmissionKind, number>>>;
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
      (select count(*) from context_item where environment_id = ${t.environmentId})::int as items,
      (select count(*) from context_item where environment_id = ${t.environmentId} and declared_c1 is not null)::int as items_with_c1`;
  if (row === undefined) throw new Error("no counts");
  return row;
}

/** Seeds an environment, posts every request of the fixture and waits for the normalizer. */
async function ingestFixture(name: string): Promise<Tenant> {
  const tenant = await seedTenant(admin, name.replace("_", "-"));
  const requests = JSON.parse(
    gunzipSync(readFileSync(fixture(`${name}.otlp.json.gz`))).toString("utf8"),
  ) as unknown[];
  for (const body of requests) {
    const res = await postTraces(server, tenant.secret, body);
    expect(res.status).toBe(200);
  }
  await waitNormalized(admin, tenant);
  return tenant;
}

describe("normalizer parity with the spike views (POST /v1/traces)", () => {
  const tenants = new Map<string, Tenant>();
  beforeAll(async () => {
    for (const name of cases) tenants.set(name, await ingestFixture(name));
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

    it(`${name}: M3-M5, M8 and the omissions match the spike (HTTP API, signed-in user)`, async () => {
      const t = tenantOf();
      const cookie = await seedSession(admin, t);
      const base = `/api/environments/${t.environmentId}`;
      const metrics = await getJson<EnvironmentMetrics>(
        server,
        cookie,
        `${base}/metrics`,
      );
      for (const [id, metric] of Object.entries(usage.metrics)) {
        const got = metrics.metrics.find((m) => m.id === id);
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
        ).items.map((c) => [c.id, c.key]),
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
          const key = keyOf.get(o.conversationId ?? -1);
          if (key === undefined)
            throw new Error("omission without conversation");
          const kinds = (perConversation[key] ??= {});
          kinds[o.kind] = (kinds[o.kind] ?? 0) + 1;
        }
        cursor = page.nextCursor;
      } while (cursor !== null);
      expect(perConversation).toEqual(usage.byConversation);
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
      "tool.name": "search_docs",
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
    attrs: { "tool.name": "search_docs", "ctxflow.action.status": "OK" },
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
      "tool.name": "send_email",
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
    attrs: { "tool.name": "send_email", "ctxflow.action.status": "OK" },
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

/**
 * Same steps as `resetNormalization` (`server/normalize/reset.ts`; the tests cannot import server
 * code): lock the cursor row (creating it if missing), delete the derived rows children first,
 * and zero the cursor with its error state.
 */
async function resetDerived(t: Tenant): Promise<void> {
  const env = t.environmentId;
  await admin.begin(async (tx) => {
    await tx`insert into normalize_cursor (tenant_id, project_id, environment_id)
      values (${t.tenantId}, ${t.projectId}, ${env}) on conflict do nothing`;
    await tx`select last_seq from normalize_cursor where environment_id = ${env} for update`;
    await tx`delete from usage_assessment where environment_id = ${env}`;
    await tx`delete from context_item where environment_id = ${env}`;
    await tx`delete from tool_call where environment_id = ${env}`;
    await tx`delete from turn where environment_id = ${env}`;
    await tx`delete from conversation where environment_id = ${env}`;
    await tx`delete from signal_contribution where environment_id = ${env}`;
    await tx`delete from environment_signal where environment_id = ${env}`;
    await tx`delete from principal where environment_id = ${env}`;
    await tx`delete from agent where environment_id = ${env}`;
    await tx`delete from evidence_link where environment_id = ${env}`;
    await tx`delete from normalize_skipped where environment_id = ${env}`;
    await tx`update normalize_cursor set last_seq = 0, updated_at = now(), attempts = 0,
      last_error = null, failed_at = null, retry_at = null where environment_id = ${env}`;
  });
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
    // cursor is 0 and the scheduled `normalize:sweep` (every minute) rebuilds the environment.
    const incremental = await snapshot(tenant);
    await resetDerived(tenant);
    await waitNormalized(admin, tenant, 150_000);
    expect(await snapshot(tenant)).toEqual(incremental);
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
