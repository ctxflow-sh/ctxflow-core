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
import type { ActionCallPage, ActionUsersPage } from "../../shared/actions";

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
    const users = await getJson<ActionUsersPage>(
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
    const all = await getJson<ActionCallPage>(
      server,
      cookieA,
      `${base(a)}/calls?${WINDOW}&limit=100`,
    );
    expect(all.items).toHaveLength(total);
    expect(total).toBe(5);

    // Keyset pagination of users.
    const first = await getJson<ActionUsersPage>(
      server,
      cookieA,
      `${base(a)}/users?${WINDOW}&limit=1`,
    );
    expect(first.items.map((u) => u.userRef)).toEqual(["alice"]);
    expect(first.nextCursor).not.toBeNull();
    const second = await getJson<ActionUsersPage>(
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
    const aliceCalls = await getJson<ActionCallPage>(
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

    const pageOne = await getJson<ActionCallPage>(
      server,
      cookieA,
      `${base(a)}/calls?${WINDOW}&user=alice&limit=2`,
    );
    const pageTwo = await getJson<ActionCallPage>(
      server,
      cookieA,
      `${base(a)}/calls?${WINDOW}&user=alice&limit=2&cursor=${encodeURIComponent(pageOne.nextCursor ?? "")}`,
    );
    expect([...pageOne.items, ...pageTwo.items]).toEqual(aliceCalls.items);
    expect(pageTwo.nextCursor).toBeNull();

    const none = await getJson<ActionCallPage>(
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
    const ranged = await getJson<ActionUsersPage>(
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
    const own = await getJson<ActionUsersPage>(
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
    const users = await getJson<ActionUsersPage>(
      server,
      cookieA,
      `${base(a)}/users?${WINDOW}`,
    );
    expect(users.items.map((u) => u.userRef)).not.toContain("carol");
    const other = await getJson<ActionUsersPage>(
      server,
      cookieA,
      `${base(staging)}/users?${WINDOW}`,
    );
    expect(other.items.map((u) => [u.userRef, u.calls])).toEqual([
      ["carol", 1],
    ]);
    expect(other.unattributed?.calls).toBe(0);
  });

  it("says unavailable, not 0, when identity is missing (S2), and still lists calls", async () => {
    const users = await getJson<ActionUsersPage>(
      server,
      cookieA,
      `${base(anonymous)}/users?${WINDOW}`,
    );
    expect(users.items).toEqual([]);
    expect(users.unattributed).toBeNull();
    expect(users.unavailable).toContain("Identity");
    expect(users.unavailable).toContain("session.id");
    for (const q of ["user=x", "unattributed=true"]) {
      const calls = await getJson<ActionCallPage>(
        server,
        cookieA,
        `${base(anonymous)}/calls?${WINDOW}&${q}`,
      );
      expect(calls.unavailable).toContain("Identity");
    }
    // Without a user filter the calls only need S3.
    const all = await getJson<ActionCallPage>(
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
