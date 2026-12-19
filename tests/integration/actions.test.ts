import postgres from "postgres";
import { afterAll, beforeAll, describe, expect, inject, it } from "vitest";
import {
  WINDOW,
  getJson,
  postTraces,
  startServer,
  type RunningServer,
} from "./harness.ts";
import {
  seedEnvironment,
  seedSession,
  seedTenant,
  type Tenant,
} from "./seed.ts";
import * as fx from "./reads-fixtures.ts";
import { api, seedWorld, snapshotTenant, type World } from "./world.ts";
import type { z } from "zod";
import {
  zAnalyticsActionCallPageBody,
  zAnalyticsActionUsersPageBody,
  zAnalyticsConversationPageBody,
  zAnalyticsToolStatsPageBody,
  zAnalyticsToolTargetsPageBody,
  zAnalyticsTurnDetailBody,
} from "../../app/src/generated/api/zod.gen";
import type {
  AnalyticsActionCallPageBody,
  AnalyticsActionUsersPageBody,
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

type Attr = string | number;

interface Span {
  id: string;
  parent?: string;
  name: string;
  /** OTLP kind: 1 internal, 2 server, 3 client. */
  kind: number;
  from: number;
  to: number;
  attrs: Record<string, Attr>;
}

const T0 = 1_800_000_000_000n;
const HOUR = 3_600_000n;

function attribute(key: string, value: Attr) {
  return typeof value === "string"
    ? { key, value: { stringValue: value } }
    : { key, value: { intValue: String(value) } };
}

/** One OTLP request: the spans of one instrumentation `scope` of the trace `traceId`. */
function request(
  traceId: string,
  scope: string,
  startMs: bigint,
  spans: Span[],
) {
  return {
    resourceSpans: [
      {
        resource: { attributes: [attribute("service.name", "act-agent")] },
        scopeSpans: [
          {
            scope: { name: scope },
            spans: spans.map((s) => ({
              traceId,
              spanId: s.id,
              parentSpanId: s.parent ?? "",
              name: s.name,
              kind: s.kind,
              startTimeUnixNano: String(
                (startMs + BigInt(s.from)) * 1_000_000n,
              ),
              endTimeUnixNano: String((startMs + BigInt(s.to)) * 1_000_000n),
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

interface Call {
  tool: string;
  status: "OK" | "ERROR";
}

/** A ctxflow turn whose calls are remote pairs (client `agent.tool_call` + server `mcp.tool`). */
function remoteTurn(
  n: number,
  hour: number,
  identity: Record<string, string>,
  calls: Call[],
) {
  const p = (i: number) =>
    `${n.toString(16).padStart(2, "0")}${i.toString(16).padStart(14, "0")}`;
  const spans: Span[] = [
    {
      id: p(1),
      name: "agent.turn",
      kind: 1,
      from: 0,
      to: 9_000,
      attrs: { ...identity, "ctxflow.agent.operation": "invoke" },
    },
  ];
  calls.forEach((c, i) => {
    const base = 100 + i * 10;
    spans.push(
      {
        id: p(base),
        parent: p(1),
        name: "agent.tool_call",
        kind: 1,
        from: 1_000 * (i + 1),
        to: 1_000 * (i + 1) + 800,
        attrs: {
          ...identity,
          "ctxflow.tool.name": c.tool,
          "ctxflow.tool.kind": "tool",
          "ctxflow.tool.status": c.status,
        },
      },
      {
        id: p(base + 1),
        parent: p(base),
        name: `mcp.tool ${c.tool}`,
        kind: 2,
        from: 1_000 * (i + 1) + 100,
        to: 1_000 * (i + 1) + 700,
        attrs: {
          "ctxflow.tool.name": c.tool,
          "ctxflow.tool.kind": "tool",
          "ctxflow.action.status": c.status,
        },
      },
    );
  });
  return request(
    `${n.toString(16).padStart(2, "0")}${"ab".repeat(15)}`,
    "ctxflow-otel",
    T0 + BigInt(hour) * HOUR,
    spans,
  );
}

/** An OpenInference turn with one in-process tool span (a local call). */
function localTurn(n: number, hour: number, userId: string, session: string) {
  const p = (i: number) =>
    `${n.toString(16).padStart(2, "0")}${i.toString(16).padStart(14, "0")}`;
  return request(
    `${n.toString(16).padStart(2, "0")}${"cd".repeat(15)}`,
    "openinference.instrumentation.langchain",
    T0 + BigInt(hour) * HOUR,
    [
      {
        id: p(1),
        name: "agent",
        kind: 1,
        from: 0,
        to: 9_000,
        attrs: {
          "openinference.span.kind": "AGENT",
          "user.id": userId,
          "session.id": session,
        },
      },
      {
        id: p(2),
        parent: p(1),
        name: "lookup",
        kind: 1,
        from: 1_000,
        to: 2_000,
        attrs: {
          "openinference.span.kind": "TOOL",
          "ctxflow.tool.name": "lookup",
          "ctxflow.tool.kind": "tool",
        },
      },
    ],
  );
}

const alice = { "user.id": "alice", "session.id": "conv-alice" };
const bob = { "user.id": "bob", "session.id": "conv-bob" };
/** No `user.id`: the turn names no user, so its calls are unattributed. */
const nobody = { "session.id": "conv-nobody" };

async function ingest(t: Tenant, bodies: unknown[]): Promise<void> {
  for (const body of bodies) {
    expect((await postTraces(server, t.secret, body)).status).toBe(200);
  }
  // Windows read the arrival of a span: make it the event time, as for spans that arrive as they end.
  await admin`update span set received_at = coalesce(started_at, received_at) where environment_id = ${t.environmentId}`;
}

/** GET as `cookie`; the status and the JSON body (no throw on a non-2xx). */
async function get(cookie: string, path: string) {
  const res = await fetch(`${server.baseUrl}${path}`, { headers: { cookie } });
  return { status: res.status, body: (await res.json()) as unknown };
}

describe("actions per end user (HTTP API, signed-in user)", () => {
  let a: Tenant;
  let b: Tenant;
  let cookieA: string;
  let cookieB: string;
  let staging: Tenant;
  let anonymous: Tenant;
  const base = (t: Tenant) => `/api/v1/environments/${t.environmentId}/actions`;

  beforeAll(async () => {
    a = await seedTenant(admin, "act-a");
    b = await seedTenant(admin, "act-b");
    await ingest(a, [
      // alice: 2 remote calls (1 failed) at hour 0, 1 local call at hour 3
      remoteTurn(1, 0, alice, [
        { tool: "search_docs", status: "OK" },
        { tool: "send_email", status: "ERROR" },
      ]),
      localTurn(4, 3, "alice", "conv-alice-2"),
      // bob: 1 remote call at hour 1
      remoteTurn(2, 1, bob, [{ tool: "search_docs", status: "OK" }]),
      // no user: 1 remote call at hour 2
      remoteTurn(3, 2, nobody, [{ tool: "search_docs", status: "OK" }]),
    ]);
    // Another service name: agents are named by their service, so tenant B has an agent A lacks.
    const ofB = (body: unknown): unknown =>
      JSON.parse(
        JSON.stringify(body).replaceAll('"act-agent"', '"act-agent-b"'),
      );
    await ingest(b, [
      ofB(
        remoteTurn(5, 0, { "user.id": "mallory", "session.id": "m" }, [
          { tool: "x", status: "OK" },
        ]),
      ),
    ]);
    // Same tenant and project, other environments: one with another user, one with no identity.
    staging = await seedEnvironment(admin, a, "staging");
    anonymous = await seedEnvironment(admin, a, "anon");
    await ingest(staging, [
      remoteTurn(6, 0, { "user.id": "carol", "session.id": "conv-carol" }, [
        { tool: "search_docs", status: "OK" },
      ]),
    ]);
    await ingest(anonymous, [
      remoteTurn(7, 0, {}, [{ tool: "search_docs", status: "OK" }]),
    ]);
    cookieA = await seedSession(admin, a);
    cookieB = await seedSession(admin, b);
  }, 240_000);

  it("counts per user match the seeded data, with the unattributed bucket", async () => {
    const users = await getJson<AnalyticsActionUsersPageBody>(
      server,
      cookieA,
      `${base(a)}/users?${WINDOW}`,
    );
    expect(users.unavailable).toBeNull();
    expect(users.items).toEqual([
      expect.objectContaining({
        userRef: "alice",
        calls: 3,
        failures: 1,
        remoteCalls: 2,
        localCalls: 1,
      }),
      expect.objectContaining({
        userRef: "bob",
        calls: 1,
        failures: 0,
        remoteCalls: 1,
        localCalls: 0,
      }),
    ]);
    expect(users.unattributed).toEqual(
      expect.objectContaining({
        calls: 1,
        failures: 0,
        remoteCalls: 1,
        localCalls: 0,
      }),
    );
    // The whole-slice summary on the first page: totals, users and calls per tool.
    expect(users.summary).toEqual({
      totals: expect.objectContaining({
        calls: 5,
        failures: 1,
        remoteCalls: 4,
        localCalls: 1,
      }),
      users: 2,
      byTool: expect.any(Array),
    });
    expect(users.summary?.byTool.reduce((n, t) => n + t.calls, 0)).toBe(5);
    expect(users.summary?.byTool.reduce((n, t) => n + t.failures, 0)).toBe(1);
    // Nothing is dropped: users + unattributed = every logical call of the environment.
    const total =
      users.items.reduce((n, u) => n + u.calls, 0) +
      (users.unattributed?.calls ?? 0);
    const all = await getJson<AnalyticsActionCallPageBody>(
      server,
      cookieA,
      `${base(a)}/calls?${WINDOW}&limit=100`,
    );
    expect(all.items).toHaveLength(total);
    expect(total).toBe(5);

    // Keyset pagination of users.
    const first = await getJson<AnalyticsActionUsersPageBody>(
      server,
      cookieA,
      `${base(a)}/users?${WINDOW}&limit=1`,
    );
    expect(first.items.map((u) => u.userRef)).toEqual(["alice"]);
    expect(first.nextCursor).not.toBeNull();
    const second = await getJson<AnalyticsActionUsersPageBody>(
      server,
      cookieA,
      `${base(a)}/users?${WINDOW}&limit=1&cursor=${encodeURIComponent(first.nextCursor ?? "")}`,
    );
    expect(second.items.map((u) => u.userRef)).toEqual(["bob"]);
    // Only the first page carries the summary.
    expect(first.summary).not.toBeNull();
    expect(second.summary).toBeNull();
    expect(second.nextCursor).toBeNull();
    expect(second.unattributed?.calls).toBe(1);
  });

  it("lists the calls of a user, of the unattributed bucket and in time range", async () => {
    const aliceCalls = await getJson<AnalyticsActionCallPageBody>(
      server,
      cookieA,
      `${base(a)}/calls?${WINDOW}&user=alice`,
    );
    // Newest first: the local call (hour 3, status ok: it finished with no status set), then the two pairs of hour 0 (one per tool).
    expect(
      aliceCalls.items.map((c) => [c.toolName, c.status, c.remote, c.userRef]),
    ).toEqual([
      ["lookup", "ok", false, "alice"],
      ["send_email", "error", true, "alice"],
      ["search_docs", "ok", true, "alice"],
    ]);
    const [first] = aliceCalls.items;
    expect(first?.sides).toEqual(["client"]);
    expect(first?.conversationRef).not.toBeNull();
    expect(aliceCalls.items[2]?.sides).toEqual(["client", "server"]);

    const pageOne = await getJson<AnalyticsActionCallPageBody>(
      server,
      cookieA,
      `${base(a)}/calls?${WINDOW}&user=alice&limit=2`,
    );
    const pageTwo = await getJson<AnalyticsActionCallPageBody>(
      server,
      cookieA,
      `${base(a)}/calls?${WINDOW}&user=alice&limit=2&cursor=${encodeURIComponent(pageOne.nextCursor ?? "")}`,
    );
    expect([...pageOne.items, ...pageTwo.items]).toEqual(aliceCalls.items);
    expect(pageTwo.nextCursor).toBeNull();

    const none = await getJson<AnalyticsActionCallPageBody>(
      server,
      cookieA,
      `${base(a)}/calls?${WINDOW}&unattributed=true`,
    );
    expect(none.items.map((c) => [c.toolName, c.userRef])).toEqual([
      ["search_docs", null],
    ]);

    // `from` is inclusive and `to` exclusive on the arrival of the span: hours 1 and 2 only.
    const from = new Date(Number(T0 + HOUR)).toISOString();
    const to = new Date(Number(T0 + 3n * HOUR)).toISOString();
    const ranged = await getJson<AnalyticsActionUsersPageBody>(
      server,
      cookieA,
      `${base(a)}/users?from=${from}&to=${to}`,
    );
    expect(ranged.items.map((u) => [u.userRef, u.calls])).toEqual([["bob", 1]]);
    expect(ranged.unattributed?.calls).toBe(1);

    expect(
      (
        await get(
          cookieA,
          `${base(a)}/calls?${WINDOW}&user=alice&unattributed=true`,
        )
      ).status,
    ).toBe(400);
  });

  it("keeps tenants apart: another tenant's environment and agent are 404, own data is visible", async () => {
    // B sees only its own data.
    const own = await getJson<AnalyticsActionUsersPageBody>(
      server,
      cookieB,
      `${base(b)}/users?${WINDOW}`,
    );
    expect(own.items.map((u) => [u.userRef, u.calls])).toEqual([
      ["mallory", 1],
    ]);
    // The other tenant's environment id gives the same 404 as one that does not exist.
    for (const path of ["users", "calls"]) {
      expect((await get(cookieB, `${base(a)}/${path}?${WINDOW}`)).status).toBe(
        404,
      );
      expect((await get(cookieA, `${base(b)}/${path}?${WINDOW}`)).status).toBe(
        404,
      );
    }
    // An agent of another tenant is a 404, not an empty page.
    const [agentOfB] = await admin<
      { id: string }[]
    >`select coalesce(agent_name, agent_key) as id from span where environment_id = ${b.environmentId} and turn_kind = 'agent' and coalesce(agent_name, agent_key) is not null limit 1`;
    expect(agentOfB).toBeDefined();
    const agentParam = encodeURIComponent(agentOfB?.id ?? "");
    expect(
      (await get(cookieA, `${base(a)}/users?${WINDOW}&agent=${agentParam}`))
        .status,
    ).toBe(404);
    expect(
      (await get(cookieA, `${base(a)}/calls?${WINDOW}&agent=${agentParam}`))
        .status,
    ).toBe(404);
  });

  it("rejects a cursor with an impossible date as 400", async () => {
    const cursor = Buffer.from(
      JSON.stringify(["2026-99-99 99:99:99+00", 1]),
    ).toString("base64url");
    expect(
      (await get(cookieA, `${base(a)}/calls?${WINDOW}&cursor=${cursor}`))
        .status,
    ).toBe(400);
  });

  it("keeps environments of one tenant apart", async () => {
    const users = await getJson<AnalyticsActionUsersPageBody>(
      server,
      cookieA,
      `${base(a)}/users?${WINDOW}`,
    );
    expect(users.items.map((u) => u.userRef)).not.toContain("carol");
    const other = await getJson<AnalyticsActionUsersPageBody>(
      server,
      cookieA,
      `${base(staging)}/users?${WINDOW}`,
    );
    expect(other.items.map((u) => [u.userRef, u.calls])).toEqual([
      ["carol", 1],
    ]);
    expect(other.unattributed?.calls).toBe(0);
  });

  it("says unavailable, not 0, when identity is missing, and still lists calls", async () => {
    const users = await getJson<AnalyticsActionUsersPageBody>(
      server,
      cookieA,
      `${base(anonymous)}/users?${WINDOW}`,
    );
    expect(users.items).toEqual([]);
    expect(users.unattributed).toBeNull();
    expect(users.unavailable).toContain("Identity");
    expect(users.unavailable).toContain("session.id");
    for (const q of ["user=x", "unattributed=true"]) {
      const calls = await getJson<AnalyticsActionCallPageBody>(
        server,
        cookieA,
        `${base(anonymous)}/calls?${WINDOW}&${q}`,
      );
      expect(calls.unavailable).toContain("Identity");
    }
    // Without a user filter the calls only need tools.
    const all = await getJson<AnalyticsActionCallPageBody>(
      server,
      cookieA,
      `${base(anonymous)}/calls?${WINDOW}`,
    );
    expect(all.unavailable).toBeNull();
    expect(all.items.map((c) => [c.toolName, c.userRef])).toEqual([
      ["search_docs", null],
    ]);
  });

  it("filters conversations by date in both modes", async () => {
    type Conversations = { items: { key: string }[] };
    const url = (q: string) =>
      `/api/v1/environments/${a.environmentId}/conversations?${q}`;
    const keys = async (q: string) =>
      (await getJson<Conversations>(server, cookieA, url(q))).items.map(
        (c) => c.key,
      );
    const at = (ms: bigint) => new Date(Number(T0 + ms)).toISOString();
    // Turns last 9 s: a range that starts 5 s in only overlaps the first conversation.
    const range = `from=${at(5_000n)}&to=${at(HOUR)}`;
    expect(await keys(range)).toEqual([]);
    expect(await keys(`${range}&dateMode=started`)).toEqual([]);
    expect(await keys(`${range}&dateMode=active`)).toEqual(["conv-alice"]);
    // Started in hours 1 and 2.
    expect(await keys(`from=${at(HOUR)}&to=${at(3n * HOUR)}`)).toEqual([
      "conv-nobody",
      "conv-bob",
    ]);
    // A filter keeps the keyset: pages of one add up to the whole filtered list.
    const first = await getJson<Conversations & { nextCursor: string | null }>(
      server,
      cookieA,
      url(`${WINDOW}&user=alice&limit=1`),
    );
    expect(first.items).toHaveLength(1);
    expect(first.nextCursor).not.toBeNull();
  });
});

// ---------------------------------------------------------------------------------------------
// Read-API block: the tool and action reads over the shared read scenarios (`reads-fixtures.ts`).
// Errors and access of these routes are in `reads-access.test.ts`.
// ---------------------------------------------------------------------------------------------

describe("action reads over the read scenarios (HTTP, viewer)", () => {
  let world: World;
  let actionEnv: Tenant;
  let emptyEnv: Tenant;

  beforeAll(async () => {
    world = await seedWorld(admin, server);
    actionEnv = await seedEnvironment(admin, world.A.tenant, "actions");
    emptyEnv = await seedEnvironment(admin, world.A.tenant, "empty");
    // two tool calls exist twice: a first version named `draft_tool`, then the final one
    await fx.ingestVersions(
      server,
      actionEnv.secret,
      fx.actionDrafts(),
      fx.actionScenario(),
    );
    await fx.alignReceived(admin, actionEnv.environmentId);
  }, 300_000);

  const viewer = () => ({ cookie: world.A.cookies.viewer });
  const env = (t: Tenant) => `/api/v1/environments/${t.environmentId}`;
  const turnRef = (n: number) => `${fx.tid(n)}-${fx.sid(n, 1)}`;
  const read = <S extends z.ZodType>(path: string, schema: S) =>
    fx.readOk(server, viewer(), path, schema);
  const callsUrl = (
    t: Tenant,
    extra: Record<string, string | number | undefined>,
  ) => `${env(t)}/actions/calls${fx.query(extra)}`;

  /** The five calls, newest first: tool, status, user, conversation key, turn, event time, access. */
  const CALLS = [
    ["update_order", "ok", null, "cc", 13, "2026-11-21T09:00:01.000Z", "write"],
    ["get_order", "ok", "bob", "cb", 12, "2026-11-20T10:00:01.000Z", "read"],
    [
      "get_order",
      "error",
      "alice",
      "ca",
      11,
      "2026-11-20T09:00:02.000Z",
      "unknown",
    ],
    ["get_order", "ok", "alice", "ca", 11, "2026-11-20T09:00:01.000Z", "read"],
    [
      "update_order",
      "ok",
      "alice",
      "ca",
      11,
      "2026-11-20T09:00:00.100Z",
      "write",
    ],
  ] as const;

  describe("calls (GET .../actions/calls)", () => {
    it("lists the tool calls newest first, on the latest version of each span", async () => {
      const before = await snapshotTenant(admin, world.A.tenant.tenantId);
      const page = await read(
        callsUrl(actionEnv, fx.RANGE_ALL),
        zAnalyticsActionCallPageBody,
      );
      expect(page.unavailable).toBeNull();
      expect(page.nextCursor).toBeNull();
      expect(
        page.items.map((c) => [
          c.toolName,
          c.status,
          c.userRef,
          c.conversationKey,
          c.turnRef,
          c.occurredAt,
          c.access,
        ]),
      ).toEqual(
        CALLS.map(([t, s, u, k, n, at, a]) => [t, s, u, k, turnRef(n), at, a]),
      );
      expect(page.items.every((c) => !c.remote && c.agentId === "ops")).toBe(
        true,
      );
      expect(await snapshotTenant(admin, world.A.tenant.tenantId)).toEqual(
        before,
      );
    });

    it("gives each call the id the turn page names it with, and the conversation ref of the conversations list", async () => {
      const page = await read(
        callsUrl(actionEnv, fx.RANGE_ALL),
        zAnalyticsActionCallPageBody,
      );
      const conversations = await read(
        `${env(actionEnv)}/conversations${fx.query(fx.RANGE_ALL)}`,
        zAnalyticsConversationPageBody,
      );
      const refOf = new Map(conversations.items.map((c) => [c.key, c.ref]));
      for (const call of page.items) {
        const turn = await read(
          `${env(actionEnv)}/turns/${call.turnRef}`,
          zAnalyticsTurnDetailBody,
        );
        const view = turn.toolCalls.find((t) => t.spanRef === call.id);
        expect([call.id, view?.toolName]).toEqual([call.id, call.toolName]);
        expect(call.span.spanRef).toBe(call.id);
        expect(call.conversationRef).toBe(
          refOf.get(call.conversationKey ?? ""),
        );
      }
    });

    it("filters by user, by unattributed and by window", async () => {
      const tools = async (
        extra: Record<string, string | number | undefined>,
      ) =>
        (
          await read(callsUrl(actionEnv, extra), zAnalyticsActionCallPageBody)
        ).items.map((c) => c.toolName);
      expect(await tools({ ...fx.RANGE_ALL, user: "alice" })).toEqual([
        "get_order",
        "get_order",
        "update_order",
      ]);
      expect(await tools({ ...fx.RANGE_ALL, user: "bob" })).toEqual([
        "get_order",
      ]);
      expect(await tools({ ...fx.RANGE_ALL, unattributed: "true" })).toEqual([
        "update_order",
      ]);
      expect(await tools(fx.RANGE_D1)).toEqual(CALLS.slice(1).map(([t]) => t));
      expect(await tools(fx.RANGE_D2)).toEqual(["update_order"]);
      expect(await tools(fx.RANGE_NONE)).toEqual([]);
      expect(await tools({ ...fx.RANGE_ALL, user: "nobody" })).toEqual([]);
    });

    it("pages with a cursor: the pages joined are the whole list, in order", async () => {
      const whole = await read(
        callsUrl(actionEnv, fx.RANGE_ALL),
        zAnalyticsActionCallPageBody,
      );
      const seen: string[] = [];
      let cursor: string | undefined;
      let pages = 0;
      do {
        const page = await read(
          callsUrl(actionEnv, { ...fx.RANGE_ALL, limit: 2, cursor }),
          zAnalyticsActionCallPageBody,
        );
        seen.push(...page.items.map((c) => c.id));
        cursor = page.nextCursor ?? undefined;
        pages += 1;
      } while (cursor !== undefined && pages < 10);
      expect(pages).toBe(3);
      expect(seen).toEqual(whole.items.map((c) => c.id));
    });

    it("rejects `user` together with `unattributed` (contract: they are exclusive)", async () => {
      const before = await snapshotTenant(admin, world.A.tenant.tenantId);
      const res = await api(
        server,
        viewer(),
        "GET",
        callsUrl(actionEnv, {
          ...fx.RANGE_ALL,
          user: "alice",
          unattributed: "true",
        }),
      );
      expect(res.status).toBe(400);
      expect(fx.envelopeOf(res.body).code).toBe("VALIDATION");
      expect(await snapshotTenant(admin, world.A.tenant.tenantId)).toEqual(
        before,
      );
    });

    it("is empty for an environment with no calls", async () => {
      const empty = await read(
        callsUrl(emptyEnv, fx.RANGE_ALL),
        zAnalyticsActionCallPageBody,
      );
      expect(empty.items).toEqual([]);
    });
  });

  describe("tools (GET .../actions/tools)", () => {
    const url = (
      t: Tenant,
      extra: Record<string, string | number | undefined>,
    ) => `${env(t)}/actions/tools${fx.query(extra)}`;

    it("counts the calls per tool: reads, writes, unknown, failures, median duration and destinations", async () => {
      const before = await snapshotTenant(admin, world.A.tenant.tenantId);
      const page = await read(
        url(actionEnv, fx.RANGE_ALL),
        zAnalyticsToolStatsPageBody,
      );
      expect(page.unavailable).toBeNull();
      expect(page.toolCount).toBe(2);
      expect(page.nextOffset).toBeNull();
      expect(page.window).toMatchObject(fx.RANGE_ALL);
      const [get, upd] = page.items;
      expect(get).toMatchObject({
        toolName: "get_order",
        calls: 3,
        failures: 1,
        reads: 2,
        writes: 0,
        unknown: 1,
        targetCount: 1,
      });
      expect(get?.duration.medianMs).toBe(300);
      expect(get?.targets).toMatchObject([
        {
          protocol: "http",
          method: "GET",
          host: "api.example.com",
          target: "/orders/{id}",
          calls: 2,
          access: "read",
        },
      ]);
      expect(upd).toMatchObject({
        toolName: "update_order",
        calls: 2,
        failures: 0,
        reads: 0,
        writes: 2,
        unknown: 0,
        targetCount: 2,
      });
      expect(upd?.targets.map((t) => [t.protocol, t.target, t.calls])).toEqual([
        ["http", "/customers/{id}", 2],
        ["db", "client.orders", 1],
      ]);
      expect(await snapshotTenant(admin, world.A.tenant.tenantId)).toEqual(
        before,
      );
    });

    it("filters by window and by agent", async () => {
      const d2 = await read(
        url(actionEnv, fx.RANGE_D2),
        zAnalyticsToolStatsPageBody,
      );
      expect(d2.items.map((i) => [i.toolName, i.calls])).toEqual([
        ["update_order", 1],
      ]);
      const none = await read(
        url(actionEnv, fx.RANGE_NONE),
        zAnalyticsToolStatsPageBody,
      );
      expect(none.items).toEqual([]);
      const agent = await read(
        url(actionEnv, { ...fx.RANGE_ALL, agent: "ops" }),
        zAnalyticsToolStatsPageBody,
      );
      expect(agent.toolCount).toBe(2);
    });

    it("is empty for an environment with no calls", async () => {
      const empty = await read(
        url(emptyEnv, fx.RANGE_ALL),
        zAnalyticsToolStatsPageBody,
      );
      expect(empty.items).toEqual([]);
    });
  });

  describe("tool targets (GET .../actions/tools/targets)", () => {
    const url = (extra: Record<string, string | number | undefined>) =>
      `${env(actionEnv)}/actions/tools/targets${fx.query({ ...fx.RANGE_ALL, toolName: "update_order", ...extra })}`;

    it("lists the destinations of one tool, most calls first, a page at a time from offset", async () => {
      const all = await read(url({}), zAnalyticsToolTargetsPageBody);
      expect(all.targetCount).toBe(2);
      expect(all.nextOffset).toBeNull();
      expect(
        all.items.map((t) => [
          t.protocol,
          t.method,
          t.target,
          t.calls,
          t.access,
        ]),
      ).toEqual([
        ["http", "POST", "/customers/{id}", 2, "write"],
        ["db", "UPDATE", "client.orders", 1, "write"],
      ]);
      const first = await read(
        url({ limit: 1 }),
        zAnalyticsToolTargetsPageBody,
      );
      expect(first.items.map((t) => t.target)).toEqual(["/customers/{id}"]);
      expect(first.nextOffset).toBe(1);
      const second = await read(
        url({ limit: 1, offset: 1 }),
        zAnalyticsToolTargetsPageBody,
      );
      expect(second.items.map((t) => t.target)).toEqual(["client.orders"]);
      expect(second.nextOffset).toBeNull();
    });
  });

  describe("users (GET .../actions/users)", () => {
    it("counts calls, failures and remote or local per user, the unattributed bucket and the whole-slice summary", async () => {
      const page = await read(
        `${env(actionEnv)}/actions/users${fx.query(fx.RANGE_ALL)}`,
        zAnalyticsActionUsersPageBody,
      );
      const zero = { remoteCalls: 0 };
      expect(page.items).toMatchObject([
        { userRef: "alice", calls: 3, failures: 1, ...zero, localCalls: 3 },
        { userRef: "bob", calls: 1, failures: 0, ...zero, localCalls: 1 },
      ]);
      expect(page.unattributed).toMatchObject({
        calls: 1,
        failures: 0,
        remoteCalls: 0,
        localCalls: 1,
      });
      expect(page.summary).toMatchObject({
        totals: { calls: 5, failures: 1, remoteCalls: 0, localCalls: 5 },
        users: 2,
        byTool: [
          { toolName: "get_order", calls: 3, failures: 1 },
          { toolName: "update_order", calls: 2, failures: 0 },
        ],
      });
      expect(page.summary?.totals.lastCallAt).toMatch(/^2026-11-21T09:00:/);
      expect(page.nextCursor).toBeNull();
      expect(page.unavailable).toBeNull();
    });
  });
});
