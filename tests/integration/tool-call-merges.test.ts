import postgres from "postgres";
import { afterAll, beforeAll, describe, expect, inject, it } from "vitest";
import {
  getJson,
  postTraces,
  startServer,
  type RunningServer,
} from "./harness.ts";
import { seedSession, seedTenant, type Tenant } from "./seed.ts";
import type { TraceDetail } from "../../shared/trace-read";
import type { TurnDetail } from "../../shared/agent-read";
import { stableRef } from "../../server/utils/ref";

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

type Attr = string | number;

interface SpanSpec {
  id: string;
  parent?: string;
  name: string;
  scope: string;
  kind?: number;
  from: number;
  to: number;
  attrs: Record<string, Attr>;
}

const T0 = 1_800_000_000_000n;

function attribute(key: string, value: Attr) {
  return typeof value === "string"
    ? { key, value: { stringValue: value } }
    : { key, value: { intValue: String(value) } };
}

/** One OTLP request with every span of one trace, grouped by instrumentation scope. */
function body(traceId: string, spans: SpanSpec[]) {
  const scopes = [...new Set(spans.map((s) => s.scope))];
  return {
    resourceSpans: [
      {
        resource: { attributes: [attribute("service.name", "merge-agent")] },
        scopeSpans: scopes.map((scope) => ({
          scope: { name: scope },
          spans: spans
            .filter((s) => s.scope === scope)
            .map((s) => ({
              traceId,
              spanId: s.id,
              parentSpanId: s.parent ?? "",
              name: s.name,
              kind: s.kind ?? 1,
              startTimeUnixNano: String(T0 + BigInt(s.from) * 1_000_000n),
              endTimeUnixNano: String(T0 + BigInt(s.to) * 1_000_000n),
              attributes: Object.entries(s.attrs).map(([k, v]) =>
                attribute(k, v),
              ),
              status: { code: 0 },
            })),
        })),
      },
    ],
  };
}

const apiOf = (t: Tenant) => `/api/v1/environments/${t.environmentId}`;

/** Ingests one trace and reads its turn through the API. */
async function turnOf(
  label: string,
  traceId: string,
  spans: SpanSpec[],
): Promise<TurnDetail> {
  const tenant = await seedTenant(admin, label);
  expect(
    (await postTraces(server, tenant.secret, body(traceId, spans))).status,
  ).toBe(200);
  const cookie = await seedSession(admin, tenant);
  const detail = await getJson<TraceDetail>(
    server,
    cookie,
    `${apiOf(tenant)}/traces/${stableRef(tenant.environmentId, traceId)}`,
  );
  expect(detail.links.turns).toHaveLength(1);
  return getJson<TurnDetail>(
    server,
    cookie,
    `${apiOf(tenant)}/turns/${detail.links.turns[0]?.ref}`,
  );
}

const turnSpan = (to: number): SpanSpec => ({
  id: "a000000000000001",
  name: "invoke_agent",
  scope: "agent",
  from: 0,
  to,
  attrs: {
    "session.id": "merge-session",
    "gen_ai.operation.name": "invoke_agent",
    "gen_ai.agent.name": "merge-agent",
  },
});

const docs = (...ids: string[]): Record<string, Attr> =>
  Object.fromEntries(
    ids.map((id, i) => [`retrieval.documents.${i}.document.id`, id]),
  );

/** An OpenInference retriever span and a GenAI `execute_tool` span: two instrumentations of one call. */
function retrievalTwins(
  suffix: string,
  callId: string,
  from: number,
): SpanSpec[] {
  return [
    {
      id: `b0000000000000${suffix}`,
      parent: "a000000000000001",
      name: "retriever",
      scope: "openinference.instrumentation.llama_index",
      from,
      to: from + 800,
      attrs: {
        "openinference.span.kind": "RETRIEVER",
        "gen_ai.tool.call.id": callId,
        ...docs(`chunk-${suffix}`),
      },
    },
    {
      id: `c0000000000000${suffix}`,
      parent: "a000000000000001",
      name: "execute_tool search",
      scope: "genai",
      from: from + 50,
      to: from + 750,
      attrs: {
        "gen_ai.operation.name": "execute_tool",
        "gen_ai.tool.name": "search",
        "gen_ai.tool.call.id": callId,
        ...docs(`chunk-${suffix}`),
      },
    },
  ];
}

describe("one call is one call; two calls are two calls", () => {
  it("pairs OpenInference retriever twins by gen_ai.tool.call.id", async () => {
    const same = await turnOf(
      "merge-oi-same",
      "e1e1e1e1e1e1e1e1e1e1e1e1e1e1e1e1",
      [turnSpan(5_000), ...retrievalTwins("01", "call-1", 100)],
    );
    expect(new Set(same.toolCalls.map((c) => c.callKey))).toEqual(
      new Set(["pair:call-1"]),
    );
    expect(same.toolCalls.map((c) => c.pairId)).toEqual(["call-1", "call-1"]);

    const distinct = await turnOf(
      "merge-oi-diff",
      "e2e2e2e2e2e2e2e2e2e2e2e2e2e2e2e2",
      [
        turnSpan(5_000),
        ...retrievalTwins("01", "call-1", 100),
        ...retrievalTwins("02", "call-2", 1_000),
      ],
    );
    expect(new Set(distinct.toolCalls.map((c) => c.callKey))).toEqual(
      new Set(["pair:call-1", "pair:call-2"]),
    );
  });

  it("keeps a nested tool call with the same name and another id as its own call", async () => {
    const turn = await turnOf(
      "merge-nested",
      "e3e3e3e3e3e3e3e3e3e3e3e3e3e3e3e3",
      [
        turnSpan(5_000),
        {
          id: "d000000000000001",
          parent: "a000000000000001",
          name: "execute_tool ask",
          scope: "genai",
          from: 100,
          to: 4_000,
          attrs: {
            "gen_ai.operation.name": "execute_tool",
            "gen_ai.tool.name": "ask",
            "gen_ai.tool.call.id": "ask-outer",
          },
        },
        {
          id: "d000000000000002",
          parent: "d000000000000001",
          name: "execute_tool ask",
          scope: "genai",
          from: 200,
          to: 3_000,
          attrs: {
            "gen_ai.operation.name": "execute_tool",
            "gen_ai.tool.name": "ask",
            "gen_ai.tool.call.id": "ask-inner",
          },
        },
      ],
    );
    expect(
      turn.toolCalls.map((c) => [c.id, c.pairId, c.callKey]).sort(),
    ).toEqual([
      ["d000000000000001", "ask-outer", "pair:ask-outer"],
      ["d000000000000002", "ask-inner", "pair:ask-inner"],
    ]);
  });
});
