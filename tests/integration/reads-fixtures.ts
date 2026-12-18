/**
 * Fixtures of the read-API blocks (`reads-*.test.ts`, `mcp-tools.test.ts`): small OTLP scenarios
 * with known counts, and one table of every read procedure of the contract (REST request and MCP
 * arguments) so the access, error and MCP tables run over the same cases.
 */
import type postgres from "postgres";
import { expect } from "vitest";
import { z } from "zod";
import { contract } from "../../shared/contract";
import {
  attribute,
  stringList,
  type Attr,
  type KeyValue,
} from "./pipeline-spans.ts";
import { postTraces, type RunningServer } from "./harness.ts";
import { seedEnvironment } from "./seed.ts";
import { api, type Credential, type World } from "./world.ts";
import { conversationPageSchema } from "../../shared/agent-read";
import { pipelineRunPageSchema } from "../../shared/pipelines";
import { tracePageSchema } from "../../shared/trace-read";

/** An attribute value: a scalar or a list of strings. */
export type Value = Attr | string[];

/** One span of a scenario: `n` names the trace, `k` the span inside it; times are ms after `at`. */
export interface Sp {
  n: number;
  k: number;
  parent?: number;
  name: string;
  /** OTLP kind: 1 internal, 2 server, 3 client. */
  kind?: number;
  /** ISO time the offsets count from. */
  at: string;
  from: number;
  to: number;
  attrs: Record<string, Value>;
  /** OTLP status code: 0 unset, 1 ok, 2 error. */
  status?: number;
  service?: string;
}

/** Trace id of the label `n`. */
export const tid = (n: number): string => n.toString(16).padStart(32, "c");
/** Span id of the label `k` of the trace `n`. */
export const sid = (n: number, k: number): string =>
  (n * 100 + k).toString(16).padStart(16, "e");

const nanos = (at: string, plusMs: number): string =>
  String(BigInt(Date.parse(at) + plusMs) * 1_000_000n);

const keyValue = (key: string, value: Value): KeyValue =>
  Array.isArray(value) ? stringList(key, value) : attribute(key, value);

/** One OTLP request with `spans`, grouped by `service`. */
export function otlp(spans: Sp[]) {
  const services = [...new Set(spans.map((s) => s.service ?? "reads-agent"))];
  return {
    resourceSpans: services.map((service) => ({
      resource: { attributes: [attribute("service.name", service)] },
      scopeSpans: [
        {
          scope: { name: "ctxflow-otel" },
          spans: spans
            .filter((s) => (s.service ?? "reads-agent") === service)
            .map((s) => ({
              traceId: tid(s.n),
              spanId: sid(s.n, s.k),
              parentSpanId: s.parent === undefined ? "" : sid(s.n, s.parent),
              name: s.name,
              kind: s.kind ?? 1,
              startTimeUnixNano: nanos(s.at, s.from),
              endTimeUnixNano: nanos(s.at, s.to),
              attributes: Object.entries(s.attrs).map(([k, v]) =>
                keyValue(k, v),
              ),
              status: { code: s.status ?? 0 },
            })),
        },
      ],
    })),
  };
}

/** Posts the spans to `/v1/traces` with the ingest key `secret`; each trace in its own request. */
export async function ingestSpans(
  server: Pick<RunningServer, "baseUrl">,
  secret: string,
  spans: Sp[],
): Promise<void> {
  const traces = [...new Set(spans.map((s) => s.n))];
  for (const n of traces) {
    const res = await postTraces(
      server,
      secret,
      otlp(spans.filter((s) => s.n === n)),
    );
    expect(res.status).toBe(200);
  }
}

/**
 * Makes the receipt time of every span of the environment its event time. It writes `span` rows
 * outside the ledger: a re-projection (the cancel of an end-user erasure, a span rebuild) rebuilds
 * the rows from the ledger and undoes it, so never use it on data that goes through one. The scenarios are dated
 * in the past and some reads window on the time a span was received (traces, spans, catalog); with
 * both equal, every window below means the same under either reading. The `span` rows are only
 * read by the API; the ledger is not touched.
 */
export async function alignReceived(
  admin: postgres.Sql,
  environmentId: string,
): Promise<void> {
  await admin`update span set received_at = coalesce(started_at, received_at) where environment_id = ${environmentId}`;
}

/** First and second day of the scenarios. */
export const D1 = "2026-11-20";
export const D2 = "2026-11-21";
/** Windows: both days, the first day, the second day, and a day with no data. */
export const RANGE_ALL = {
  from: "2026-11-20T00:00:00.000Z",
  to: "2026-11-22T00:00:00.000Z",
};
export const RANGE_D1 = {
  from: "2026-11-20T00:00:00.000Z",
  to: "2026-11-21T00:00:00.000Z",
};
export const RANGE_D2 = {
  from: "2026-11-21T00:00:00.000Z",
  to: "2026-11-22T00:00:00.000Z",
};
export const RANGE_NONE = {
  from: "2026-12-01T00:00:00.000Z",
  to: "2026-12-02T00:00:00.000Z",
};

/** A query string of the defined values. */
export function query(params: Record<string, string | number | undefined>) {
  const search = new URLSearchParams();
  for (const [k, v] of Object.entries(params)) {
    if (v !== undefined) search.set(k, String(v));
  }
  const text = search.toString();
  return text === "" ? "" : `?${text}`;
}

// ---------------------------------------------------------------------------------------------
// Scenario 1: conversations, retrieval, LLM calls (the "chunks" environment)
// ---------------------------------------------------------------------------------------------

/** What a retrieval returned: item ids, and the `source_id` of each (null: none declared). */
export interface Retrieval {
  ids: string[];
  sources: (string | null)[];
}

interface ChunkTurn {
  n: number;
  at: string;
  conversation: string;
  user?: string;
  model: string;
  tokensIn: number;
  tokensOut: number;
  retrievals: Retrieval[];
}

/** Turn spans of the chunk scenario: the agent turn, one LLM call and its retrieval tool calls. */
function chunkTurnSpans(t: ChunkTurn): Sp[] {
  const base = {
    n: t.n,
    at: t.at,
    service: "chunk-agent",
  };
  return [
    {
      ...base,
      k: 1,
      name: "agent.turn",
      from: 0,
      to: 5000,
      attrs: {
        "ctxflow.agent.operation": "invoke",
        "ctxflow.agent.name": "support",
        "ctxflow.conversation.id": t.conversation,
        ...(t.user === undefined ? {} : { "user.id": t.user }),
      },
    },
    {
      ...base,
      k: 2,
      parent: 1,
      name: "chat",
      from: 100,
      to: 900,
      attrs: {
        "gen_ai.operation.name": "chat",
        "gen_ai.request.model": t.model,
        "gen_ai.usage.input_tokens": t.tokensIn,
        "gen_ai.usage.output_tokens": t.tokensOut,
      },
    },
    ...t.retrievals.map((r, i): Sp => ({
      ...base,
      k: 10 + i,
      parent: 1,
      name: "agent.tool_call",
      from: 1000 + i * 100,
      to: 1050 + i * 100,
      attrs: {
        "ctxflow.tool.name": "search",
        "ctxflow.tool.kind": "retrieval",
        "ctxflow.tool.status": "OK",
        "ctxflow.retrieval.item_ids": r.ids,
        "ctxflow.retrieval.item_metadata": r.sources.map((s) =>
          s === null ? "" : JSON.stringify({ "ctxflow.source_id": s }),
        ),
      },
    })),
  ];
}

/** Start of each turn of the chunk scenario. */
export const CHUNK_TURNS = {
  T1: { n: 1, at: `${D1}T09:00:00.000Z` },
  T2: { n: 2, at: `${D1}T09:10:00.000Z` },
  T3: { n: 3, at: `${D1}T09:20:00.000Z` },
  T4: { n: 4, at: `${D2}T10:00:00.000Z` },
} as const;

/**
 * Four turns: three in conversation `c-alice` (user alice) on day 1 and one in `c-bob` (user bob)
 * on day 2. Items delivered per turn (distinct): T1 a1 a2 b1 (a1 again in a second retrieval),
 * T2 a1 b1, T3 a1 x1 (x1 declares no source), T4 none. Documents: `doc://a` (a1 a2), `doc://b` (b1).
 */
export function chunkScenario(): Sp[] {
  const a = (id: string): [string, string] => [id, "doc://a"];
  const b = (id: string): [string, string] => [id, "doc://b"];
  const r = (...items: ([string, string] | [string, null])[]): Retrieval => ({
    ids: items.map((i) => i[0]),
    sources: items.map((i) => i[1]),
  });
  return [
    ...chunkTurnSpans({
      ...CHUNK_TURNS.T1,
      conversation: "c-alice",
      user: "alice",
      model: "gpt-4o",
      tokensIn: 100,
      tokensOut: 20,
      retrievals: [r(a("a1"), a("a2"), b("b1")), r(a("a1"))],
    }),
    ...chunkTurnSpans({
      ...CHUNK_TURNS.T2,
      conversation: "c-alice",
      user: "alice",
      model: "gpt-4o",
      tokensIn: 50,
      tokensOut: 10,
      retrievals: [r(a("a1"), b("b1"))],
    }),
    ...chunkTurnSpans({
      ...CHUNK_TURNS.T3,
      conversation: "c-alice",
      user: "alice",
      model: "gpt-4o",
      tokensIn: 30,
      tokensOut: 5,
      retrievals: [r(a("a1"), ["x1", null])],
    }),
    ...chunkTurnSpans({
      ...CHUNK_TURNS.T4,
      conversation: "c-bob",
      user: "bob",
      model: "gpt-4o-mini",
      tokensIn: 10,
      tokensOut: 2,
      retrievals: [],
    }),
  ];
}

// ---------------------------------------------------------------------------------------------
// Scenario 2: tool calls with their HTTP and database operations (the "actions" environment)
// ---------------------------------------------------------------------------------------------

interface ToolSpec {
  /** Span label inside the turn (3 and above). */
  k: number;
  tool: string;
  from: number;
  to: number;
  error?: boolean;
  /** Operations under the tool call: an HTTP call, a database call. */
  ops?: ("http-post" | "http-get" | "db-update")[];
}

function toolSpans(
  n: number,
  at: string,
  user: string | undefined,
  conversation: string,
  tools: ToolSpec[],
): Sp[] {
  const base = { n, at, service: "ops-agent" };
  const out: Sp[] = [
    {
      ...base,
      k: 1,
      name: "agent.turn",
      from: 0,
      to: 5000,
      attrs: {
        "ctxflow.agent.operation": "invoke",
        "ctxflow.agent.name": "ops",
        "ctxflow.conversation.id": conversation,
        ...(user === undefined ? {} : { "user.id": user }),
      },
    },
  ];
  for (const t of tools) {
    out.push({
      ...base,
      k: t.k,
      parent: 1,
      name: "agent.tool_call",
      from: t.from,
      to: t.to,
      status: t.error === true ? 2 : 0,
      attrs: {
        "ctxflow.tool.name": t.tool,
        "ctxflow.tool.kind": "tool",
        "ctxflow.tool.status": t.error === true ? "ERROR" : "OK",
      },
    });
    (t.ops ?? []).forEach((op, i) => {
      const common = {
        ...base,
        k: t.k * 10 + i,
        parent: t.k,
        kind: 3,
        from: t.from + 10,
        to: t.from + 40,
      };
      if (op === "db-update") {
        out.push({
          ...common,
          name: "UPDATE client.orders",
          attrs: {
            "db.system.name": "postgresql",
            "db.operation.name": "UPDATE",
            "db.collection.name": "client.orders",
          },
        });
      } else {
        const post = op === "http-post";
        out.push({
          ...common,
          name: post ? "POST" : "GET",
          attrs: {
            "http.request.method": post ? "POST" : "GET",
            "url.template": post ? "/customers/{id}" : "/orders/{id}",
            "server.address": "api.example.com",
            "http.response.status_code": post ? 201 : 200,
          },
        });
      }
    });
  }
  return out;
}

/** Start of each turn of the action scenario. */
export const ACTION_TURNS = {
  A1: { n: 11, at: `${D1}T09:00:00.000Z` },
  A2: { n: 12, at: `${D1}T10:00:00.000Z` },
  A3: { n: 13, at: `${D2}T09:00:00.000Z` },
} as const;

/**
 * Three turns, five tool calls. A1 (conversation `ca`, user alice): `update_order` (HTTP POST and a
 * database UPDATE) at +100 ms, `get_order` (HTTP GET, 100 ms) at +1000, `get_order` failed (500 ms,
 * no operation) at +2000. A2 (`cb`, bob): `get_order` (HTTP GET, 300 ms) at +1000. A3 (`cc`, no
 * user, day 2): `update_order` (HTTP POST) at +1000.
 */
export function actionScenario(): Sp[] {
  return [
    ...toolSpans(ACTION_TURNS.A1.n, ACTION_TURNS.A1.at, "alice", "ca", [
      {
        k: 3,
        tool: "update_order",
        from: 100,
        to: 400,
        ops: ["http-post", "db-update"],
      },
      { k: 4, tool: "get_order", from: 1000, to: 1100, ops: ["http-get"] },
      { k: 5, tool: "get_order", from: 2000, to: 2500, error: true },
    ]),
    ...toolSpans(ACTION_TURNS.A2.n, ACTION_TURNS.A2.at, "bob", "cb", [
      { k: 3, tool: "get_order", from: 1000, to: 1300, ops: ["http-get"] },
    ]),
    ...toolSpans(ACTION_TURNS.A3.n, ACTION_TURNS.A3.at, undefined, "cc", [
      { k: 3, tool: "update_order", from: 1000, to: 1100, ops: ["http-post"] },
    ]),
  ];
}

// ---------------------------------------------------------------------------------------------
// Scenario 3: records read by tools and written by a sync job (the "records" environment)
// ---------------------------------------------------------------------------------------------

/** A `data.write` span of a sync job (its own trace), `at` UTC. */
function recordWrite(
  n: number,
  service: string,
  at: string,
  source: string,
  ids: string[],
  versions: string[],
): Sp {
  return {
    n,
    k: 1,
    service,
    name: "data.write",
    at,
    from: -1000,
    to: 0,
    attrs: {
      "ctxflow.data.operation": "write",
      "ctxflow.data.source": source,
      "ctxflow.data.record_ids": ids,
      "ctxflow.data.record_versions": versions,
    },
  };
}

/** One turn whose tools read records: each `{ source, ids, versions }` is one tool call. */
function recordReadTurn(
  n: number,
  at: string,
  conversation: string,
  reads: {
    source: string;
    ids: string[];
    versions: string[];
    error?: boolean;
  }[],
): Sp[] {
  const base = { n, at, service: "records-agent" };
  return [
    {
      ...base,
      k: 1,
      name: "agent.turn",
      from: 0,
      to: 5000,
      attrs: {
        "ctxflow.agent.operation": "invoke",
        "ctxflow.conversation.id": conversation,
        "user.id": "alice",
      },
    },
    ...reads.map((r, i): Sp => ({
      ...base,
      k: 2 + i,
      parent: 1,
      name: "agent.tool_call",
      from: 100,
      to: 600,
      status: r.error === true ? 2 : 0,
      attrs: {
        "ctxflow.tool.name": `get_${r.source}`,
        "ctxflow.tool.kind": "tool",
        "ctxflow.tool.status": r.error === true ? "ERROR" : "OK",
        "ctxflow.data.kind": "api",
        "ctxflow.data.source": r.source,
        "ctxflow.data.record_ids": r.ids,
        "ctxflow.data.record_versions": r.versions,
      },
    })),
  ];
}

/** Start of each record turn. */
export const RECORD_TURNS = {
  R1: { n: 21, at: `${D1}T09:00:00.000Z` },
  R2: { n: 22, at: `${D1}T09:10:00.000Z` },
  R3: { n: 23, at: `${D2}T10:00:00.000Z` },
} as const;

/**
 * Reads: R1 `crm` c1 c2 (v1); R2 `crm` c1 (v1); R3 (day 2) `crm` c3 (v2) and `kv` k1 (va).
 * Writes: `crm-sync` wrote crm c1 v2 (day 1 12:00) and crm c9 v1 (day 2 08:00); `kv-sync` wrote kv k7
 * v1 (day 2 08:30). Distinct records read: crm 3 (c1 c2 c3), kv 1; written: crm 2 (c1 c9), kv 1.
 */
export function recordScenario(): Sp[] {
  return [
    ...recordReadTurn(RECORD_TURNS.R1.n, RECORD_TURNS.R1.at, "rc-1", [
      { source: "crm", ids: ["c1", "c2"], versions: ["1", "1"] },
    ]),
    ...recordReadTurn(RECORD_TURNS.R2.n, RECORD_TURNS.R2.at, "rc-1", [
      { source: "crm", ids: ["c1"], versions: ["1"] },
    ]),
    ...recordReadTurn(RECORD_TURNS.R3.n, RECORD_TURNS.R3.at, "rc-2", [
      { source: "crm", ids: ["c3"], versions: ["2"] },
      { source: "kv", ids: ["k1"], versions: ["va"] },
    ]),
    recordWrite(31, "crm-sync", `${D1}T12:00:00.000Z`, "crm", ["c1"], ["2"]),
    recordWrite(32, "crm-sync", `${D2}T08:00:00.000Z`, "crm", ["c9"], ["1"]),
    recordWrite(33, "kv-sync", `${D2}T08:30:00.000Z`, "kv", ["k7"], ["1"]),
  ];
}

/** A pipeline run `run-nightly` with two steps, day 1 06:00. */
export function pipelineScenario(): Sp[] {
  const base = { n: 41, at: `${D1}T06:00:00.000Z`, service: "etl" };
  const run = {
    "ctxflow.pipeline.id": "run-nightly",
    "ctxflow.pipeline.name": "nightly",
  };
  return [
    {
      ...base,
      k: 1,
      name: "load",
      from: 0,
      to: 1000,
      attrs: { ...run, "ctxflow.step.name": "load" },
    },
    {
      ...base,
      k: 2,
      name: "transform",
      from: 1100,
      to: 2000,
      attrs: { ...run, "ctxflow.step.name": "transform" },
    },
  ];
}

// ---------------------------------------------------------------------------------------------
// Span versions: a first (wrong) version of some spans, sent before the final one
// ---------------------------------------------------------------------------------------------

/**
 * The first version of the spans `patches` name: the same span ids with other attributes. A read
 * keeps the latest version of each span, so after the final scenario is sent on top, no figure may
 * show anything of these.
 */
export function revision(
  spans: Sp[],
  patches: { n: number; k: number; attrs: Record<string, Value> }[],
): Sp[] {
  return patches.map((p) => {
    const span = spans.find((s) => s.n === p.n && s.k === p.k);
    if (span === undefined) throw new Error(`no span ${p.n}/${p.k}`);
    return { ...span, attrs: { ...span.attrs, ...p.attrs } };
  });
}

/** Sends the first versions, then the final spans: each span exists twice in the ledger. */
export async function ingestVersions(
  server: Pick<RunningServer, "baseUrl">,
  secret: string,
  drafts: Sp[],
  finals: Sp[],
): Promise<void> {
  await ingestSpans(server, secret, drafts);
  await ingestSpans(server, secret, finals);
}

/** Wrong first versions of the LLM call and a retrieval of T1 (tokens, model, items). */
export const chunkDrafts = (): Sp[] =>
  revision(chunkScenario(), [
    {
      n: 1,
      k: 2,
      attrs: {
        "gen_ai.request.model": "gpt-draft",
        "gen_ai.usage.input_tokens": 999,
        "gen_ai.usage.output_tokens": 999,
      },
    },
    {
      n: 1,
      k: 10,
      attrs: {
        "ctxflow.retrieval.item_ids": ["zz1", "zz2", "zz3"],
        "ctxflow.retrieval.item_metadata": [
          JSON.stringify({ "ctxflow.source_id": "doc://zzz" }),
          JSON.stringify({ "ctxflow.source_id": "doc://zzz" }),
          JSON.stringify({ "ctxflow.source_id": "doc://zzz" }),
        ],
      },
    },
  ]);

/** Wrong first versions of two tool calls (names). */
export const actionDrafts = (): Sp[] =>
  revision(actionScenario(), [
    { n: 11, k: 3, attrs: { "ctxflow.tool.name": "draft_tool" } },
    { n: 12, k: 3, attrs: { "ctxflow.tool.name": "draft_tool" } },
  ]);

/** Wrong first versions of a record read of R1 and of two record writes. */
export const recordDrafts = (): Sp[] =>
  revision(recordScenario(), [
    {
      n: 21,
      k: 2,
      attrs: {
        "ctxflow.data.record_ids": ["c1", "c2", "cz"],
        "ctxflow.data.record_versions": ["9", "9", "9"],
      },
    },
    {
      n: 31,
      k: 1,
      attrs: {
        "ctxflow.data.record_ids": ["cX"],
        "ctxflow.data.record_versions": ["9"],
      },
    },
    {
      n: 33,
      k: 1,
      attrs: {
        "ctxflow.data.record_ids": ["kX"],
        "ctxflow.data.record_versions": ["9"],
      },
    },
  ]);

// ---------------------------------------------------------------------------------------------
// Index and source events of the chunk scenario (signals index writes and source reads)
// ---------------------------------------------------------------------------------------------

/** The chunks the index `kb-main` holds: id, document (null: declares none). */
export const INDEX_CHUNKS: [string, string | null][] = [
  ["a1", "doc://a"],
  ["a2", "doc://a"],
  ["a3", "doc://a"],
  ["b1", "doc://b"],
  ["d1", "doc://d"],
  ["x1", null],
];
/** A 64-hex hash of a label, as the observers send them. */
const hex = (label: string): string =>
  Buffer.from(label).toString("hex").padEnd(64, "0").slice(0, 64);

/** The sources the index was built from: document, hash, time of the read. */
export const INDEX_SOURCES: [string, string, string][] = [
  ["doc://a", hex("ha"), "08:00:00"],
  ["doc://b", hex("hb"), "08:10:00"],
  ["doc://d", hex("hd"), "08:20:00"],
];

/**
 * Observer events: one `ingest.parse` per source (08:00, 08:10, 08:20) and one `ingest.upsert` per
 * chunk of `INDEX_CHUNKS` (08:30), all on day 1. Retrieved by the turns: a1 a2 b1 x1. Never
 * retrieved: a3 and d1 (so doc://a has 1 of 3 live chunks never retrieved, doc://d 1 of 1).
 */
export function indexScenario(): Sp[] {
  const hashOf = new Map(INDEX_SOURCES.map(([d, h]) => [d, h]));
  const sources = INDEX_SOURCES.map(([doc, hash, time], i): Sp => ({
    n: 80 + i,
    k: 1,
    service: "kb-git",
    name: "ingest.parse",
    at: `${D1}T${time}.000Z`,
    from: -1000,
    to: 0,
    attrs: {
      "ctxflow.ingest.operation": "parse",
      "ctxflow.source_id": doc,
      "ctxflow.source_hash": hash,
      "ctxflow.source_version": "v1",
    },
  }));
  const chunks = INDEX_CHUNKS.map(([id, doc], i): Sp => ({
    n: 70 + i,
    k: 1,
    service: "kb-main",
    name: "ingest.upsert",
    at: `${D1}T08:30:00.000Z`,
    from: -1000,
    to: 0,
    attrs: {
      "ctxflow.ingest.operation": "upsert",
      ...(doc === null
        ? {}
        : {
            "ctxflow.source_id": doc,
            "ctxflow.source_version": "v1",
            "ctxflow.source_hash": hashOf.get(doc) ?? "",
          }),
      "ctxflow.id_mode": "default",
      "ctxflow.chunks.ids": [id],
      "ctxflow.chunks.text_hashes": [hex(`t-${id}`)],
    },
  }));
  return [...sources, ...chunks];
}

// ---------------------------------------------------------------------------------------------
// Scenario of the end-user erasure
// ---------------------------------------------------------------------------------------------

/**
 * Two users in one environment, dated a few hours before `now` so the spans are received inside a
 * window around now (no SQL touches them: a cancelled erasure rebuilds the user's rows from the
 * ledger): `dave` (trace 61, conversation `c-dave`, tool `t_dave`) and `carol`
 * (trace 62, conversation `c-carol`, tool `t_carol` with an HTTP GET). The HTTP span of carol's
 * trace (label 30) has no user mark: send it before the rest of the trace.
 */
export function erasureScenario(now: number = Date.now()): Sp[] {
  const ago = (hours: number) =>
    new Date(now - hours * 3_600_000).toISOString();
  return [
    ...toolSpans(61, ago(3), "dave", "c-dave", [
      { k: 3, tool: "t_dave", from: 100, to: 400, ops: ["http-get"] },
    ]),
    ...toolSpans(62, ago(2), "carol", "c-carol", [
      { k: 3, tool: "t_carol", from: 100, to: 400, ops: ["http-get"] },
    ]),
  ];
}

// ---------------------------------------------------------------------------------------------
// The procedures of the contract
// ---------------------------------------------------------------------------------------------

const procedureDefinition = z.object({
  route: z.object({ operationId: z.string(), method: z.string() }),
  meta: z.object({ mcp: z.object({ expose: z.boolean() }).optional() }),
});

/** One procedure of the contract: its operation id, HTTP method and `meta.mcp.expose`. */
export interface ContractProcedure {
  operationId: string;
  method: string;
  expose: boolean;
}

/** Every procedure of the contract (walks `shared/contract`), the spec the tables are checked against. */
export function contractProcedures(
  node: unknown = contract,
  found: ContractProcedure[] = [],
): ContractProcedure[] {
  if (typeof node !== "object" || node === null) return found;
  if ("~orpc" in node) {
    const parsed = procedureDefinition.safeParse(node["~orpc"]);
    if (parsed.success) {
      found.push({
        operationId: parsed.data.route.operationId,
        method: parsed.data.route.method,
        expose: parsed.data.meta.mcp?.expose === true,
      });
    }
    return found;
  }
  for (const child of Object.values(node)) contractProcedures(child, found);
  return found;
}

// ---------------------------------------------------------------------------------------------
// Wire shapes the tests read without a schema of the contract
// ---------------------------------------------------------------------------------------------

/** The error envelope of every error under `/api/v1`. */
export const errorEnvelope = z.object({
  defined: z.boolean(),
  code: z.string(),
  status: z.number(),
  message: z.string(),
  data: z.unknown().optional(),
});

/** Parses an API error body; fails the test when it is not the envelope. */
export function envelopeOf(body: unknown): z.infer<typeof errorEnvelope> {
  return errorEnvelope.parse(body);
}

// ---------------------------------------------------------------------------------------------
// The table of read procedures
// ---------------------------------------------------------------------------------------------

/** The ids a read case is built from. Another organization's case reuses the shape with its own ids. */
export interface Ids {
  projectId: string;
  /** Environment of the chunk scenario (conversations, turns, traces, pipelines, omissions). */
  env: string;
  /** Environment of the record scenario. */
  recordEnv: string;
  /** Environment of the action scenario. */
  actionEnv: string;
  conversationRef: string;
  turnRef: string;
  traceRef: string;
  runRef: string;
}

/** One read procedure of the contract with a request that answers 200 over the scenarios. */
export interface ReadCase {
  /** The `operationId` of the contract, and the MCP tool name when `mcp` is true. */
  operationId: string;
  method: "GET" | "POST";
  /** Path under `/api/v1` with `{name}` markers. */
  template: string;
  /** Path parameters, query parameters and body fields in one flat object (the MCP arguments). */
  args: Record<string, string | number>;
  /** `meta.mcp.expose` of the contract. */
  mcp: boolean;
  /** Only an owner or an admin may call it (the others get 403). */
  adminOnly?: boolean;
  /** The case names an environment or a project of the organization (a foreign id answers 404). */
  scoped: boolean;
}

/** Path with the parameters filled in, and the rest of the arguments as the query or the body. */
export function requestOf(c: ReadCase): {
  path: string;
  body: Record<string, string | number> | undefined;
} {
  const used = new Set<string>();
  const path = c.template.replace(/\{(\w+)\}/g, (_m, name: string) => {
    used.add(name);
    return encodeURIComponent(String(c.args[name]));
  });
  const rest = Object.fromEntries(
    Object.entries(c.args).filter(([k]) => !used.has(k)),
  );
  if (c.method === "POST") return { path: `/api/v1${path}`, body: rest };
  return { path: `/api/v1${path}${query(rest)}`, body: undefined };
}

/**
 * Every read procedure of the contract under the active organization (the ones other blocks own
 * excluded: invitation preview, deleted lists and delete impacts, credentials, license, OAuth,
 * demo agent, instance reads). `searchEndUser` is a POST read.
 */
export function readCases(ids: Ids): ReadCase[] {
  const env = (e: string) => ({ environmentId: e });
  const range = RANGE_ALL;
  const get = (
    operationId: string,
    template: string,
    args: Record<string, string | number>,
    mcp: boolean,
    extra: Partial<ReadCase> = {},
  ): ReadCase => ({
    operationId,
    method: "GET",
    template,
    args,
    mcp,
    scoped: true,
    ...extra,
  });
  const E = "/environments/{environmentId}";
  return [
    get(
      "getEnvironmentHealth",
      `${E}/health`,
      { ...env(ids.env), ...range },
      true,
    ),
    get(
      "getEnvironmentMetrics",
      `${E}/metrics`,
      { ...env(ids.env), ...range },
      true,
    ),
    get("getEnvironmentStatus", `${E}/status`, env(ids.env), false),
    get("getEnvironmentCapabilities", `${E}/capabilities`, env(ids.env), false),
    get(
      "listEnvironmentAgents",
      `${E}/agents`,
      { ...env(ids.env), ...range },
      true,
    ),
    get(
      "getProvenance",
      `${E}/provenance`,
      { ...env(ids.env), start: "run", run: ids.runRef },
      true,
    ),
    get("listSpans", `${E}/spans`, { ...env(ids.env), ...range }, true),
    get("verifyEvidenceChain", `${E}/chain/verify`, env(ids.env), false, {
      adminOnly: true,
    }),
    get(
      "listAppCallGroups",
      `${E}/data/app-calls`,
      { ...env(ids.env), ...range },
      true,
    ),
    get(
      "listAppCalls",
      `${E}/data/app-calls/calls`,
      { ...env(ids.env), ...range, protocol: "http" },
      false,
    ),
    get(
      "getDeliveredContext",
      `${E}/data/delivered`,
      { ...env(ids.env), ...range },
      false,
    ),
    get(
      "getIndexHealth",
      `${E}/data/index-health`,
      { ...env(ids.env), ...range },
      true,
    ),
    get(
      "getNeverRetrieved",
      `${E}/data/never-retrieved`,
      { ...env(ids.env), ...range },
      true,
    ),
    get(
      "getRecordDetail",
      `${E}/data/record`,
      { ...env(ids.recordEnv), source: "crm", id: "c1" },
      true,
    ),
    get(
      "getRecordsRead",
      `${E}/data/records`,
      { ...env(ids.recordEnv), ...range },
      true,
    ),
    get(
      "listRecordVersions",
      `${E}/data/record-versions`,
      { ...env(ids.recordEnv), ...range },
      false,
    ),
    get(
      "getSourceFreshness",
      `${E}/data/sources`,
      { ...env(ids.env), ...range },
      true,
    ),
    get(
      "listActionCalls",
      `${E}/actions/calls`,
      { ...env(ids.actionEnv), ...range },
      true,
    ),
    get(
      "listToolStats",
      `${E}/actions/tools`,
      { ...env(ids.actionEnv), ...range },
      true,
    ),
    get(
      "listToolTargets",
      `${E}/actions/tools/targets`,
      { ...env(ids.actionEnv), ...range, toolName: "update_order" },
      false,
    ),
    get(
      "listActionUsers",
      `${E}/actions/users`,
      { ...env(ids.actionEnv), ...range },
      false,
    ),
    get(
      "listConversations",
      `${E}/conversations`,
      { ...env(ids.env), ...range },
      true,
    ),
    get(
      "getConversationIssueCounts",
      `${E}/conversations/issue-counts`,
      { ...env(ids.env), ...range },
      false,
    ),
    get(
      "listConversationTurns",
      `${E}/conversations/{conversationRef}/turns`,
      { ...env(ids.env), conversationRef: ids.conversationRef },
      true,
    ),
    get(
      "listPipelineRuns",
      `${E}/pipelines`,
      { ...env(ids.env), ...range },
      true,
    ),
    get("getPipelineFacets", `${E}/pipelines/facets`, env(ids.env), false),
    get(
      "getPipelineRun",
      `${E}/pipelines/{runRef}`,
      { ...env(ids.env), runRef: ids.runRef },
      true,
    ),
    get(
      "getPipelineRunGraph",
      `${E}/pipelines/{runRef}/graph`,
      { ...env(ids.env), runRef: ids.runRef },
      false,
    ),
    get(
      "listPipelineRunItems",
      `${E}/pipelines/{runRef}/items`,
      { ...env(ids.env), runRef: ids.runRef },
      false,
    ),
    get("listTraces", `${E}/traces`, { ...env(ids.env), ...range }, true),
    get(
      "getTrace",
      `${E}/traces/{traceRef}`,
      { ...env(ids.env), traceRef: ids.traceRef },
      true,
    ),
    get(
      "getTurn",
      `${E}/turns/{turnRef}`,
      { ...env(ids.env), turnRef: ids.turnRef },
      true,
    ),
    get(
      "getTurnNeighbours",
      `${E}/turns/{turnRef}/neighbours`,
      { ...env(ids.env), turnRef: ids.turnRef },
      false,
    ),
    get(
      "getTurnText",
      `${E}/turns/{turnRef}/text`,
      { ...env(ids.env), turnRef: ids.turnRef },
      true,
    ),
    get("listOmissions", `${E}/omissions`, { ...env(ids.env), ...range }, true),
    get(
      "getOmissionSummary",
      `${E}/omissions/summary`,
      { ...env(ids.env), ...range },
      true,
    ),
    {
      operationId: "listProjects",
      method: "GET",
      template: "/projects",
      args: {},
      mcp: true,
      scoped: false,
    },
    get(
      "getProject",
      "/projects/{projectId}",
      { projectId: ids.projectId },
      false,
    ),
    get(
      "listEnvironments",
      "/projects/{projectId}/environments",
      { projectId: ids.projectId },
      true,
    ),
    get(
      "getEnvironmentSettings",
      "/projects/{projectId}/environments/{environmentId}/settings",
      { projectId: ids.projectId, ...env(ids.env) },
      false,
    ),
    get(
      "listCatalogDocuments",
      "/projects/{projectId}/catalog/documents",
      { projectId: ids.projectId },
      true,
    ),
    get(
      "listCatalogChunks",
      "/projects/{projectId}/catalog/chunks",
      { projectId: ids.projectId, source: "doc://a" },
      true,
    ),
    get(
      "listEndUserErasures",
      "/projects/{projectId}/end-users/erasures",
      { projectId: ids.projectId },
      false,
      { adminOnly: true },
    ),
    {
      operationId: "searchEndUser",
      method: "POST",
      template: "/projects/{projectId}/end-users/search",
      args: { projectId: ids.projectId, userId: "alice" },
      mcp: true,
      scoped: true,
      adminOnly: true,
    },
    {
      operationId: "getUsage",
      method: "GET",
      template: "/usage",
      args: {},
      mcp: true,
      scoped: false,
    },
  ];
}

/** GETs `path` as `credential`, expects 200 and returns the body parsed with the contract schema. */
export async function readOk<S extends z.ZodType>(
  server: Pick<RunningServer, "baseUrl">,
  credential: Credential,
  path: string,
  schema: S,
): Promise<z.infer<S>> {
  const res = await api(server, credential, "GET", path);
  expect([path, res.status]).toEqual([path, 200]);
  return schema.parse(res.body);
}

/**
 * Fills organization A of the world with the four scenarios (chunks in its own environment, actions
 * and records in two more, one pipeline run) and finds the refs the read cases need.
 */
export async function seedReadWorld(
  admin: postgres.Sql,
  server: Pick<RunningServer, "baseUrl">,
  world: World,
): Promise<Ids> {
  const chunkEnv = world.A.tenant;
  const actionEnv = await seedEnvironment(admin, chunkEnv, "actions");
  const recordEnv = await seedEnvironment(admin, chunkEnv, "records");
  await ingestVersions(server, chunkEnv.secret, chunkDrafts(), [
    ...chunkScenario(),
    ...pipelineScenario(),
    ...indexScenario(),
  ]);
  await ingestVersions(
    server,
    actionEnv.secret,
    actionDrafts(),
    actionScenario(),
  );
  await ingestVersions(
    server,
    recordEnv.secret,
    recordDrafts(),
    recordScenario(),
  );
  for (const t of [chunkEnv, actionEnv, recordEnv]) {
    await alignReceived(admin, t.environmentId);
  }
  const owner = { cookie: world.A.cookies.owner };
  const base = `/api/v1/environments/${chunkEnv.environmentId}`;
  const conversations = await readOk(
    server,
    owner,
    `${base}/conversations${query(RANGE_ALL)}`,
    conversationPageSchema,
  );
  const alice = conversations.items.find((c) => c.key === "c-alice");
  const traces = await readOk(
    server,
    owner,
    `${base}/traces${query(RANGE_ALL)}`,
    tracePageSchema,
  );
  const trace = traces.items.find((t) => t.traceId === tid(CHUNK_TURNS.T2.n));
  const runs = await readOk(
    server,
    owner,
    `${base}/pipelines${query(RANGE_ALL)}`,
    pipelineRunPageSchema,
  );
  const run = runs.items.find((r) => r.name === "nightly");
  if (alice === undefined || trace === undefined || run === undefined) {
    throw new Error("the read scenarios did not produce their refs");
  }
  return {
    projectId: chunkEnv.projectId,
    env: chunkEnv.environmentId,
    recordEnv: recordEnv.environmentId,
    actionEnv: actionEnv.environmentId,
    conversationRef: alice.ref,
    turnRef: `${tid(CHUNK_TURNS.T2.n)}-${sid(CHUNK_TURNS.T2.n, 1)}`,
    traceRef: trace.traceRef,
    runRef: run.ref,
  };
}
