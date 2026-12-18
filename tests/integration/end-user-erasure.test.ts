import { randomUUID } from "node:crypto";
import postgres from "postgres";
import { z } from "zod";
import { afterAll, beforeAll, describe, expect, inject, it } from "vitest";
import {
  conversationPageSchema,
  type ConversationPage,
} from "../../shared/agent-read";
import type { EnvironmentCapabilities } from "../../shared/capabilities";
import {
  chainVerifyResponseSchema,
  type ChainVerifyResponse,
} from "../../shared/chain-verify";
import {
  endUserErasureResultSchema,
  endUserSearchResultSchema,
  pendingErasureListSchema,
  type EndUserErasureResult,
  type EndUserSearchResult,
} from "../../shared/end-user-erasure";
import { exportLineSchema, type ExportLine } from "../../shared/project-export";
import { spanPageSchema, tracePageSchema } from "../../shared/trace-read";
import {
  WINDOW,
  getRaw,
  postTraces,
  sendJson,
  runTaskUntil,
  startServer,
  type RunningServer,
} from "./harness.ts";
import { seedSession, seedTenant, type Tenant } from "./seed.ts";
import {
  allCredentials,
  api,
  seedWorld,
  snapshotTenant,
  type Credential,
  type World,
} from "./world.ts";

let admin: postgres.Sql;
let server: RunningServer;

const sleep = (ms: number) => new Promise((r) => setTimeout(r, ms));

beforeAll(async () => {
  admin = postgres(inject("adminUrl"));
  server = await startServer();
});

let world: World;

beforeAll(async () => {
  world = await seedWorld(admin, server);
});

afterAll(async () => {
  server?.process.kill("SIGTERM");
  await admin.end();
});

const suffix = randomUUID().slice(0, 8);
/** Unique ids, so the scan of every table for the user cannot hit another test's data. */
const USER_A = `erase-user-a-${suffix}`;
const USER_B = `erase-user-b-${suffix}`;
const SECRET_TEXT_A = `private text of ${USER_A}`;
/** Named only by `enduser.id`, on the root span. */
const USER_E = `erase-user-e-${suffix}`;
/** Named only by `user.id` on a child span (the root span names nobody). */
const USER_N = `erase-user-n-${suffix}`;

const NOW_NS = BigInt(Date.now()) * 1_000_000n;
const traceId = (n: number) =>
  `${n.toString(16).padStart(2, "0")}${"ee".repeat(15)}`;
const spanId = (n: number, i: number) =>
  `${n.toString(16).padStart(2, "0")}${i.toString(16).padStart(14, "0")}`;

type Attr = { key: string; value: { stringValue: string } };
const str = (key: string, value: string): Attr => ({
  key,
  value: { stringValue: value },
});

/**
 * One request: the agent turn of `user` (OpenInference, with its input text) and, when
 * `thirdParty`, a span of another service in the same trace that carries no `user.id`.
 */
function turnRequest(
  n: number,
  user: string,
  session: string,
  thirdParty: boolean,
) {
  const start = (NOW_NS - BigInt(n) * 1_000_000_000n).toString();
  const end = (NOW_NS - BigInt(n) * 1_000_000_000n + 500_000_000n).toString();
  const resource = (service: string, spans: unknown[]) => ({
    resource: { attributes: [str("service.name", service)] },
    scopeSpans: [{ scope: { name: "it.erasure" }, spans }],
  });
  const root = {
    traceId: traceId(n),
    spanId: spanId(n, 1),
    name: "agent",
    kind: 1,
    startTimeUnixNano: start,
    endTimeUnixNano: end,
    status: { code: 1 },
    attributes: [
      str("openinference.span.kind", "AGENT"),
      str("user.id", user),
      str("session.id", session),
      str("input.value", `private text of ${user}`),
    ],
  };
  const vendor = {
    traceId: traceId(n),
    spanId: spanId(n, 2),
    parentSpanId: spanId(n, 1),
    name: "vendor.call",
    kind: 3,
    startTimeUnixNano: start,
    endTimeUnixNano: end,
    status: { code: 1 },
    attributes: [str("peer.service", "vendor")],
  };
  return {
    resourceSpans: [
      resource("agent-service", [root]),
      ...(thirdParty ? [resource("vendor-service", [vendor])] : []),
    ],
  };
}

/** One trace of generic spans: `i` is the span number, `parent` the number of its parent span. */
function spansRequest(
  n: number,
  spans: { i: number; parent?: number; attrs: Attr[] }[],
) {
  const start = (NOW_NS - BigInt(n) * 1_000_000_000n).toString();
  const end = (NOW_NS - BigInt(n) * 1_000_000_000n + 500_000_000n).toString();
  return {
    resourceSpans: [
      {
        resource: { attributes: [str("service.name", "generic-service")] },
        scopeSpans: [
          {
            scope: { name: "it.erasure" },
            spans: spans.map((s) => ({
              traceId: traceId(n),
              spanId: spanId(n, s.i),
              ...(s.parent === undefined
                ? {}
                : { parentSpanId: spanId(n, s.parent) }),
              name: s.parent === undefined ? "agent" : "child",
              kind: 1,
              startTimeUnixNano: start,
              endTimeUnixNano: end,
              status: { code: 1 },
              attributes: s.attrs,
            })),
          },
        ],
      },
    ],
  };
}

async function ingest(t: Tenant, bodies: unknown[]): Promise<void> {
  for (const body of bodies) {
    expect((await postTraces(server, t.secret, body)).status).toBe(200);
  }
}

const base = (t: Tenant) => `/api/v1/projects/${t.projectId}/end-users`;
async function post<T>(
  cookie: string,
  t: Tenant,
  path: string,
  userId: string,
): Promise<{ status: number; body: T }> {
  const res = await sendJson(server, cookie, "POST", `${base(t)}/${path}`, {
    userId,
  });
  return { status: res.status, body: (await res.json()) as T };
}

async function conversations(cookie: string, t: Tenant): Promise<string[]> {
  const res = await getRaw(
    server,
    cookie,
    `/api/v1/environments/${t.environmentId}/conversations?${WINDOW}&limit=100`,
  );
  expect(res.status).toBe(200);
  return ((await res.json()) as ConversationPage).items.map(
    (c) => c.principalRef ?? "",
  );
}

interface TraceList {
  items: { traceId: string }[];
  indexing: { state: string };
}

/** Trace ids the traces read API lists (the span rows catch up on read: polls until ready). */
async function listedTraces(cookie: string, t: Tenant): Promise<string[]> {
  const deadline = Date.now() + 60_000;
  for (;;) {
    const res = await getRaw(
      server,
      cookie,
      `/api/v1/environments/${t.environmentId}/traces?limit=100`,
    );
    expect(res.status).toBe(200);
    const page = (await res.json()) as TraceList;
    if (page.indexing.state === "ready") {
      return page.items.map((i) => i.traceId);
    }
    if (Date.now() > deadline) throw new Error("trace span rows not ready");
    await sleep(500);
  }
}

/** Rows that mention `needle` in any table of the database (whole-row text match). */
async function tablesMentioning(needle: string): Promise<string[]> {
  const tables = await admin<{ table_name: string }[]>`
    select table_name from information_schema.tables
    where table_schema = 'public' and table_type = 'BASE TABLE' order by 1`;
  const hits: string[] = [];
  for (const { table_name } of tables) {
    const [row] = await admin<{ n: number }[]>`
      select count(*)::int as n from ${admin(table_name)} x where x::text like ${`%${needle}%`}`;
    if ((row?.n ?? 0) > 0) hits.push(table_name);
  }
  return hits;
}

/** The signals agent turns to item content hash of an environment (capabilities API), in a form that can be compared across tenants. */
async function signalsOf(cookie: string, t: Tenant): Promise<object[]> {
  const res = await getRaw(
    server,
    cookie,
    `/api/v1/environments/${t.environmentId}/capabilities`,
  );
  expect(res.status).toBe(200);
  return ((await res.json()) as EnvironmentCapabilities).signals
    .filter((s) =>
      [
        "agent-turns",
        "identity",
        "tools",
        "retrieval-ids",
        "item-metadata",
        "item-hash",
      ].includes(s.signal),
    )
    .map(({ signal, present, firstSeen, lastSeen }) => ({
      signal,
      present,
      firstSeen,
      lastSeen,
    }));
}

const count = async (query: Promise<{ n: number }[]>): Promise<number> =>
  (await query)[0]?.n ?? -1;

describe("end-user erasure by user.id", () => {
  it("hides at once, cancels, then erases after the grace period and keeps the chain verifiable", async () => {
    const t = await seedTenant(admin, "erase");
    const cookie = await seedSession(admin, t);
    // A: two traces in one conversation, the first with a third-party span; B: one trace.
    await ingest(t, [
      turnRequest(1, USER_A, "conv-a", true),
      turnRequest(2, USER_A, "conv-a", false),
      turnRequest(3, USER_B, "conv-b", false),
    ]);
    const traceA = [traceId(1), traceId(2)];
    expect(await conversations(cookie, t)).toEqual(
      expect.arrayContaining([USER_A, USER_B]),
    );
    expect(await listedTraces(cookie, t)).toEqual(
      expect.arrayContaining([...traceA, traceId(3)]),
    );

    // Search: counts per environment, by trace (the third-party span counts).
    const found = await post<EndUserSearchResult>(cookie, t, "search", USER_A);
    expect(found.status).toBe(200);
    expect(found.body.pending).toBeNull();
    expect(found.body.rows).toEqual([
      { environment: "prod", traces: 2, spans: 3, conversations: 1, turns: 2 },
    ]);
    const nobody = await post<EndUserSearchResult>(
      cookie,
      t,
      "search",
      "nobody",
    );
    expect(nobody.body.rows).toEqual([]);

    // Erase: A disappears from the read APIs, B stays.
    const erased = await post<EndUserErasureResult>(cookie, t, "erase", USER_A);
    expect(erased.status).toBe(200);
    expect(erased.body.status).toBe("pending");
    // eraseAt is the server's requested_at + 7 days; one trace row per hidden trace of the request.
    const [requestRow] = await admin<{ id: string; requested_at: Date }[]>`
      select id, requested_at from end_user_erasure
      where tenant_id = ${t.tenantId} and user_ref = ${USER_A}`;
    expect(Date.parse(erased.body.eraseAt ?? "")).toBe(
      (requestRow?.requested_at.getTime() ?? 0) + 7 * 86_400_000,
    );
    expect(
      await count(
        admin`select count(*)::int as n from end_user_erasure_trace where erasure_id = ${requestRow?.id ?? ""} and trace_id = any(${traceA})`,
      ),
    ).toBe(2);
    // The request is listed with the same eraseAt (read back).
    const listed = pendingErasureListSchema.parse(
      (await api(server, { cookie }, "GET", `${base(t)}/erasures`)).body,
    );
    expect(listed.erasures).toEqual([
      expect.objectContaining({
        userId: USER_A,
        eraseAt: erased.body.eraseAt,
      }),
    ]);
    expect(Date.parse(erased.body.eraseAt ?? "")).toBeGreaterThan(
      Date.now() + 6 * 86_400_000,
    );
    // B is untouched and visible at once: only the spans of the traces of A are gone.
    expect(
      await count(
        admin`select count(distinct trace_id)::int as n from span where environment_id = ${t.environmentId} and trace_id = ${traceId(3)}`,
      ),
    ).toBe(1);
    expect(
      await count(
        admin`select count(distinct trace_id)::int as n from span where environment_id = ${t.environmentId} and end_user_ref = ${USER_B}`,
      ),
    ).toBe(1);
    expect(await conversations(cookie, t)).toContain(USER_B);
    expect(
      await count(
        admin`select count(distinct trace_id)::int as n from span where environment_id = ${t.environmentId} and trace_id = any(${traceA})`,
      ),
    ).toBe(0);
    expect(
      await count(
        admin`select count(*)::int as n from span where environment_id = ${t.environmentId} and conversation_key = 'conv-a'`,
      ),
    ).toBe(0);
    // The signals equal a fresh computation over what is left: a control environment that only
    // ever saw B's trace (the same spans, so the same coverage, counts and times).
    const control = await seedTenant(admin, "erase-control");
    await ingest(control, [turnRequest(3, USER_B, "conv-b", false)]);
    const expectedSignals = await signalsOf(
      await seedSession(admin, control),
      control,
    );
    expect(expectedSignals.length).toBeGreaterThan(0);
    expect(await signalsOf(cookie, t)).toEqual(expectedSignals);
    expect(
      await count(
        admin`select count(*)::int as n from span where environment_id = ${t.environmentId} and end_user_ref = ${USER_A}`,
      ),
    ).toBe(0);
    const hiddenConversations = await conversations(cookie, t);
    expect(hiddenConversations).toContain(USER_B);
    expect(hiddenConversations).not.toContain(USER_A);
    const hiddenTraces = await listedTraces(cookie, t);
    expect(hiddenTraces).toContain(traceId(3));
    for (const id of traceA) expect(hiddenTraces).not.toContain(id);
    // Nothing is erased yet: the ledger payloads and the text are still there.
    expect(
      await count(
        admin`select count(*)::int as n from evidence_event where environment_id = ${t.environmentId} and trace_id = any(${traceA}) and redacted_at is null`,
      ),
    ).toBe(3);
    expect(
      await count(
        admin`select count(*)::int as n from span_text where environment_id = ${t.environmentId} and value = ${SECRET_TEXT_A}`,
      ),
    ).toBeGreaterThan(0);
    // The search shows the pending request; a second request is a 409.
    const pending = await post<EndUserSearchResult>(
      cookie,
      t,
      "search",
      USER_A,
    );
    expect(pending.body.pending?.userId).toBe(USER_A);
    const beforeConflict = await snapshotTenant(admin, t.tenantId);
    expect((await post<unknown>(cookie, t, "erase", USER_A)).status).toBe(409);
    expect(await snapshotTenant(admin, t.tenantId)).toEqual(beforeConflict);
    // New spans of an erased trace stay hidden while it is pending.
    await ingest(t, [turnRequest(1, USER_A, "conv-a", false)]);
    expect(
      await count(
        admin`select count(distinct trace_id)::int as n from span where environment_id = ${t.environmentId} and trace_id = ${traceId(1)}`,
      ),
    ).toBe(0);
    expect(await listedTraces(cookie, t)).not.toContain(traceId(1));
    // A new trace of A that arrives while the request is pending is hidden at once: its trace joins
    // the request in the append transaction (no wait for the sweep).
    await ingest(t, [turnRequest(4, USER_A, "conv-a", false)]);
    expect(
      await count(
        admin`select count(*)::int as n from end_user_erasure_trace where tenant_id = ${t.tenantId} and trace_id = ${traceId(4)}`,
      ),
    ).toBe(1);
    expect(
      await count(
        admin`select count(distinct trace_id)::int as n from span where environment_id = ${t.environmentId} and trace_id = ${traceId(4)}`,
      ),
    ).toBe(0);
    expect(await listedTraces(cookie, t)).not.toContain(traceId(4));

    // Cancel: A comes back.
    const cancelled = await post<EndUserErasureResult>(
      cookie,
      t,
      "erase/cancel",
      USER_A,
    );
    expect(cancelled.status).toBe(200);
    expect(cancelled.body.status).toBe("cancelled");
    expect(await conversations(cookie, t)).toEqual(
      expect.arrayContaining([USER_A, USER_B]),
    );
    expect(await listedTraces(cookie, t)).toEqual(
      expect.arrayContaining([...traceA, traceId(3), traceId(4)]),
    );
    expect(
      (await post<unknown>(cookie, t, "erase/cancel", USER_A)).status,
    ).toBe(404);
    // The cancel is audited, with no user data (as the request is).
    const cancelRows = await admin<
      {
        scope: string;
        project_id: string | null;
        environment_id: string | null;
        requested_by: string | null;
        row_counts: Record<string, number>;
      }[]
    >`select scope, project_id, environment_id, requested_by, row_counts from purge_audit
      where tenant_id = ${t.tenantId} and event = 'cancelled'`;
    expect(cancelRows).toHaveLength(1);
    expect(cancelRows[0]).toMatchObject({
      scope: "end_user",
      project_id: t.projectId,
      environment_id: null,
      row_counts: {},
    });
    expect(cancelRows[0]?.requested_by).toMatch(/^usr-/);
    expect(JSON.stringify(cancelRows[0])).not.toContain(USER_A);

    // Erase again and let the grace period pass (the test moves the clock; the 7 days are in the database).
    expect((await post<unknown>(cookie, t, "erase", USER_A)).status).toBe(200);
    // SQL on purpose: `requested_at` is the server clock and the app role cannot write it, so the
    // test moves it back to pass the 7-day grace period (the API cannot do it).
    await admin`update end_user_erasure set requested_at = now() - interval '8 days'
      where tenant_id = ${t.tenantId} and status = 'pending'`;
    // Too late to cancel once the grace period is over.
    expect(
      (await post<unknown>(cookie, t, "erase/cancel", USER_A)).status,
    ).toBe(409);
    await runTaskUntil(server, "purge:sweep", async () => {
      const [row] = await admin<{ n: number }[]>`
        select count(*)::int as n from end_user_erasure
        where tenant_id = ${t.tenantId} and status = 'done'`;
      return row?.n === 1;
    });

    // No table links to A any more; the tombstones keep the chain rows.
    expect(await tablesMentioning(USER_A)).toEqual([]);
    expect(await tablesMentioning(SECRET_TEXT_A)).toEqual([]);
    const tombstones = await admin<
      {
        trace_id: string | null;
        span_id: string | null;
        event_time: Date | null;
        payload: unknown;
        hash: string;
        content_hash: string;
      }[]
    >`select trace_id, span_id, event_time, payload, hash, content_hash from evidence_event
      where environment_id = ${t.environmentId} and redacted_at is not null`;
    expect(tombstones).toHaveLength(5);
    for (const row of tombstones) {
      expect(row.trace_id).toBeNull();
      expect(row.span_id).toBeNull();
      expect(row.event_time).toBeNull();
      expect(row.payload).toEqual({ redacted: true });
      expect(row.hash).not.toBe("");
      expect(row.content_hash).not.toBe("");
    }
    expect(
      await count(
        admin`select count(*)::int as n from span_text where environment_id = ${t.environmentId} and trace_id = any(${traceA})`,
      ),
    ).toBe(0);
    expect(
      await count(
        admin`select count(*)::int as n from span where environment_id = ${t.environmentId} and trace_id = any(${traceA})`,
      ),
    ).toBe(0);
    expect(
      await count(
        admin`select count(*)::int as n from end_user_erasure_trace where tenant_id = ${t.tenantId}`,
      ),
    ).toBe(0);
    // B is intact.
    expect(await conversations(cookie, t)).toContain(USER_B);
    expect(await conversations(cookie, t)).not.toContain(USER_A);
    expect(await listedTraces(cookie, t)).toEqual([traceId(3)]);
    expect(
      await count(
        admin`select count(*)::int as n from span_text where environment_id = ${t.environmentId} and value = ${`private text of ${USER_B}`}`,
      ),
    ).toBeGreaterThan(0);
    expect(
      await count(
        admin`select count(*)::int as n from evidence_event where environment_id = ${t.environmentId} and trace_id = ${traceId(3)} and redacted_at is null`,
      ),
    ).toBe(1);
    // The audit row holds counts and no user.
    const [audit] = await admin<
      { row_counts: Record<string, number>; complete: boolean }[]
    >`
      select row_counts, complete from purge_audit
      where tenant_id = ${t.tenantId} and scope = 'end_user' and event = 'purged'`;
    expect(audit?.complete).toBe(true);
    expect(audit?.row_counts).toMatchObject({ traces: 3, spans: 5 });

    // The chain verifies end to end through the tombstones.
    const verify = await getRaw(
      server,
      cookie,
      `/api/v1/environments/${t.environmentId}/chain/verify`,
    );
    expect(verify.status).toBe(200);
    expect(chainVerifyResponseSchema.parse(await verify.json()).ok).toBe(true);

    // The export still parses and carries the tombstones as tombstones.
    const exported = await getRaw(
      server,
      cookie,
      `/api/v1/projects/${t.projectId}/export`,
    );
    expect(exported.status).toBe(200);
    const lines = (await exported.text())
      .split("\n")
      .filter((l) => l !== "")
      .map((l) => exportLineSchema.parse(JSON.parse(l)));
    const redacted = lines.flatMap((l) =>
      l.type === "event" && l.redacted_at !== null ? [l] : [],
    );
    expect(redacted).toHaveLength(5);
    for (const l of redacted) {
      expect(l.trace_id).toBeNull();
      expect(l.payload).toEqual({ redacted: true });
    }
    expect(JSON.stringify(lines)).not.toContain(USER_A);
  }, 400_000);
});

describe("end-user erasure finds a user wherever the span names it", () => {
  it("erases a user named only by enduser.id and one named only on a child span", async () => {
    const t = await seedTenant(admin, "erase-keys");
    const cookie = await seedSession(admin, t);
    await ingest(t, [
      // E: `enduser.id` only (no OpenInference `user.id`).
      spansRequest(11, [
        { i: 1, attrs: [str("openinference.span.kind", "AGENT")] },
        {
          i: 2,
          parent: 1,
          attrs: [
            str("enduser.id", USER_E),
            str("input.value", `text ${USER_E}`),
          ],
        },
      ]),
      // N: `user.id` only on a child span, not on the root.
      spansRequest(12, [
        { i: 1, attrs: [str("openinference.span.kind", "AGENT")] },
        { i: 2, parent: 1, attrs: [str("user.id", USER_N)] },
      ]),
      // Other: stays.
      spansRequest(13, [
        {
          i: 1,
          attrs: [
            str("openinference.span.kind", "AGENT"),
            str("user.id", USER_B),
          ],
        },
      ]),
    ]);
    for (const [user, n] of [
      [USER_E, 11],
      [USER_N, 12],
    ] as const) {
      const found = await post<EndUserSearchResult>(cookie, t, "search", user);
      expect(found.body.rows).toEqual([
        expect.objectContaining({ environment: "prod", traces: 1, spans: 2 }),
      ]);
      const erased = await post<EndUserErasureResult>(cookie, t, "erase", user);
      expect(erased.status).toBe(200);
      expect(await listedTraces(cookie, t)).not.toContain(traceId(n));
      expect(
        await count(
          admin`select count(distinct trace_id)::int as n from span where environment_id = ${t.environmentId} and trace_id = ${traceId(n)}`,
        ),
      ).toBe(0);
    }
    // B's trace is untouched.
    expect(await listedTraces(cookie, t)).toContain(traceId(13));
    expect(
      await count(
        admin`select count(distinct trace_id)::int as n from span where environment_id = ${t.environmentId} and trace_id = ${traceId(13)}`,
      ),
    ).toBe(1);

    // SQL on purpose: the grace period is the database clock; the test moves `requested_at` back.
    await admin`update end_user_erasure set requested_at = now() - interval '8 days'
      where tenant_id = ${t.tenantId} and status = 'pending'`;
    await runTaskUntil(server, "purge:sweep", async () => {
      const [row] = await admin<{ n: number }[]>`
        select count(*)::int as n from end_user_erasure
        where tenant_id = ${t.tenantId} and status = 'done'`;
      return row?.n === 2;
    });
    expect(await tablesMentioning(USER_E)).toEqual([]);
    expect(await tablesMentioning(USER_N)).toEqual([]);
    expect(
      await count(
        admin`select count(*)::int as n from evidence_event where environment_id = ${t.environmentId} and redacted_at is not null`,
      ),
    ).toBe(4);
    expect(
      await count(
        admin`select count(*)::int as n from end_user_trace where tenant_id = ${t.tenantId}`,
      ),
    ).toBe(1);
    expect(await listedTraces(cookie, t)).toEqual([traceId(13)]);
  }, 400_000);
});

describe("end-user erasure preview counts turns like the conversation pages", () => {
  it("counts an agent under a tool under an agent as no turn of its own, and one conversation per trace", async () => {
    const t = await seedTenant(admin, "erase-nested");
    const cookie = await seedSession(admin, t);
    const user = `erase-user-nest-${suffix}`;
    // agent -> tool -> sub-agent in one trace, and a plain agent in a second trace.
    await ingest(t, [
      spansRequest(31, [
        {
          i: 1,
          attrs: [
            str("openinference.span.kind", "AGENT"),
            str("user.id", user),
            str("session.id", "conv-nest"),
          ],
        },
        {
          i: 2,
          parent: 1,
          attrs: [
            str("openinference.span.kind", "TOOL"),
            str("tool.name", "delegate"),
          ],
        },
        {
          i: 3,
          parent: 2,
          attrs: [
            str("openinference.span.kind", "AGENT"),
            str("session.id", "conv-nest"),
          ],
        },
      ]),
      spansRequest(32, [
        {
          i: 1,
          attrs: [
            str("openinference.span.kind", "AGENT"),
            str("user.id", user),
            str("session.id", "conv-nest"),
          ],
        },
      ]),
    ]);
    const found = await post<EndUserSearchResult>(cookie, t, "search", user);
    const [row] = found.body.rows;
    // What the conversation API shows for the conversation of the user.
    const list = (await (
      await getRaw(
        server,
        cookie,
        `/api/v1/environments/${t.environmentId}/conversations?${WINDOW}&limit=100`,
      )
    ).json()) as { items: { ref: string }[] };
    expect(list.items).toHaveLength(1);
    const turns = (await (
      await getRaw(
        server,
        cookie,
        `/api/v1/environments/${t.environmentId}/conversations/${list.items[0]?.ref}/turns`,
      )
    ).json()) as { items: unknown[] };
    expect(row).toMatchObject({
      traces: 2,
      conversations: list.items.length,
      turns: turns.items.length,
    });
    // The sub-agent under the tool is no turn: one turn per trace.
    expect(turns.items).toHaveLength(2);
  });
});

describe("end-user erasure and the label of a shared conversation", () => {
  it("shows a remaining user, never the erased one, and brings the label back on cancel", async () => {
    const t = await seedTenant(admin, "erase-shared");
    const cookie = await seedSession(admin, t);
    const alice = `erase-alice-${suffix}`;
    const carol = `erase-carol-${suffix}`;
    // Same session, two users; alice is ingested last, so her principal is the label.
    await ingest(t, [
      turnRequest(31, carol, "sess-shared", false),
      turnRequest(32, alice, "sess-shared", false),
    ]);
    expect(await conversations(cookie, t)).toEqual([alice]);

    expect((await post<unknown>(cookie, t, "erase", alice)).status).toBe(200);
    expect(await conversations(cookie, t)).toEqual([carol]);
    expect(
      await count(
        admin`select count(*)::int as n from span where environment_id = ${t.environmentId} and end_user_ref = ${alice}`,
      ),
    ).toBe(0);
    // The user filter does not list the erased id either.
    const filtered = await getRaw(
      server,
      cookie,
      `/api/v1/environments/${t.environmentId}/conversations?${WINDOW}&user=${alice}`,
    );
    expect(((await filtered.json()) as ConversationPage).items).toEqual([]);

    expect((await post<unknown>(cookie, t, "erase/cancel", alice)).status).toBe(
      200,
    );
    expect(await conversations(cookie, t)).toEqual([alice]);
  }, 120_000);
});

describe("end-user erasure permissions and privileges", () => {
  it("keeps the app role from writing the erasure table and the ledger", async () => {
    const t = await seedTenant(admin, "erase-priv");
    const app = postgres(inject("appUrl"));
    const asApp = (fn: (tx: postgres.TransactionSql) => Promise<unknown>) =>
      app.begin(async (tx) => {
        await tx`select set_config('app.tenant_id', ${t.tenantId}, true), set_config('app.project_id', ${t.projectId}, true)`;
        return fn(tx);
      });
    try {
      await expect(
        asApp(
          (tx) =>
            tx`insert into end_user_erasure (id, tenant_id, project_id, user_ref, requested_at)
              values (${randomUUID()}, ${t.tenantId}, ${t.projectId}, 'x', now() - interval '30 days')`,
        ),
      ).rejects.toThrow(/permission denied/);
      await expect(
        asApp(
          (tx) =>
            tx`update end_user_erasure set requested_at = now() - interval '30 days'`,
        ),
      ).rejects.toThrow(/permission denied/);
      await expect(
        asApp(
          (
            tx,
          ) => tx`insert into end_user_erasure_trace (erasure_id, tenant_id, project_id, environment_id, trace_id)
          values ('x', ${t.tenantId}, ${t.projectId}, ${t.environmentId}, 'y')`,
        ),
      ).rejects.toThrow(/permission denied/);
      await expect(
        asApp(
          (tx) =>
            tx`update evidence_event set payload = '{"redacted": true}'::jsonb`,
        ),
      ).rejects.toThrow(/permission denied/);
      // The lookup is insert and read only for the app role.
      await expect(
        asApp((tx) => tx`update end_user_trace set first_seq = 0`),
      ).rejects.toThrow(/permission denied/);
      await expect(
        asApp((tx) => tx`delete from end_user_trace`),
      ).rejects.toThrow(/permission denied/);
      // The definer functions refuse a tenant other than the transaction's.
      await expect(
        asApp(
          (tx) =>
            tx`select * from ctxflow_erasure_request(${"other-tenant"}, ${t.projectId}, 'x', 'x')`,
        ),
      ).rejects.toThrow(/not the tenant or project/);
      // The audit names who asks: a user that is not a member of the organization is refused.
      await expect(
        asApp(
          (tx) =>
            tx`select * from ctxflow_erasure_request(${t.tenantId}, ${t.projectId}, 'x', 'not-a-member')`,
        ),
      ).rejects.toThrow(/not a member/);
    } finally {
      await app.end();
    }
  });
});

const wSuffix = randomUUID().slice(0, 8);
const W_NOW_NS = BigInt(Date.now()) * 1_000_000n;
const DAY_MS = 86_400_000;

const wStr = (key: string, value: string) => ({
  key,
  value: { stringValue: value },
});

/** A 32-hex trace id from a small number, unique per test file run through `wSuffix`. */
const wTraceId = (n: number): string =>
  `${n.toString(16).padStart(4, "0")}${wSuffix.padEnd(8, "0")}${"ab".repeat(10)}`;
const wSpanId = (n: number, i: number): string =>
  `${n.toString(16).padStart(4, "0")}${i.toString(16).padStart(12, "0")}`;

interface SpanSpec {
  i: number;
  parent?: number;
  attrs: ReturnType<typeof wStr>[];
}

/** One OTLP request with the spans `specs` of trace number `n` (all in one resource). */
function request(n: number, specs: SpanSpec[]) {
  const start = (W_NOW_NS - BigInt(n) * 1_000_000_000n).toString();
  const end = (W_NOW_NS - BigInt(n) * 1_000_000_000n + 500_000_000n).toString();
  return {
    resourceSpans: [
      {
        resource: { attributes: [wStr("service.name", "erase-lifecycle")] },
        scopeSpans: [
          {
            scope: { name: "it.erasure.lifecycle" },
            spans: specs.map((s) => ({
              traceId: wTraceId(n),
              spanId: wSpanId(n, s.i),
              ...(s.parent === undefined
                ? {}
                : { parentSpanId: wSpanId(n, s.parent) }),
              name: s.parent === undefined ? "agent" : "child",
              kind: 1,
              startTimeUnixNano: start,
              endTimeUnixNano: end,
              status: { code: 1 },
              attributes: s.attrs,
            })),
          },
        ],
      },
    ],
  };
}

/** The attributes of an agent root span of `user` in conversation `conv`, with a text. */
const agentAttrs = (user: string, conv: string) => [
  wStr("openinference.span.kind", "AGENT"),
  wStr("user.id", user),
  wStr("session.id", conv),
  wStr("input.value", `private text of ${user}`),
];

async function wIngest(secret: string, ...bodies: unknown[]): Promise<void> {
  for (const body of bodies) {
    expect((await postTraces(server, secret, body)).status).toBe(200);
  }
}

const A = () => world.A;
const owner = (): Credential => ({ cookie: A().cookies.owner });
const endUsers = (projectId: string): string =>
  `/api/v1/projects/${projectId}/end-users`;
const envBase = (): string =>
  `/api/v1/environments/${A().tenant.environmentId}`;

/** Calls an erasure route of project A as the owner and returns status and body. */
async function call(
  path: "search" | "erase" | "erase/cancel",
  userId: string,
): Promise<{ status: number; body: unknown }> {
  const res = await api(
    server,
    owner(),
    "POST",
    `${endUsers(A().tenant.projectId)}/${path}`,
    { userId },
  );
  return { status: res.status, body: res.body };
}

/** Trace ids of the traces read, once the read model has caught up. */
async function wListedTraces(): Promise<string[]> {
  const deadline = Date.now() + 60_000;
  for (;;) {
    const res = await api(
      server,
      owner(),
      "GET",
      `${envBase()}/traces?limit=100`,
    );
    expect(res.status, JSON.stringify(res.body)).toBe(200);
    const page = tracePageSchema.parse(res.body);
    if (page.indexing.state === "ready") {
      return page.items.map((i) => i.traceId);
    }
    if (Date.now() > deadline) throw new Error("trace read not ready");
    await sleep(500);
  }
}

/** Trace ids that the spans read lists. */
async function listedSpanTraces(): Promise<string[]> {
  const res = await api(server, owner(), "GET", `${envBase()}/spans?limit=100`);
  expect(res.status, JSON.stringify(res.body)).toBe(200);
  return spanPageSchema.parse(res.body).items.map((i) => i.traceId);
}

async function conversationPrincipals(): Promise<string[]> {
  const res = await api(
    server,
    owner(),
    "GET",
    `${envBase()}/conversations?${WINDOW}&limit=100`,
  );
  expect(res.status).toBe(200);
  return conversationPageSchema
    .parse(res.body)
    .items.map((c) => c.principalRef ?? "");
}

async function n(query: Promise<{ n: number }[]>): Promise<number> {
  return (await query)[0]?.n ?? -1;
}

const envId = (): string => A().tenant.environmentId;
const spanRows = (trace: string) =>
  n(
    admin`select count(*)::int as n from span where environment_id = ${envId()} and trace_id = ${trace}`,
  );
const ledgerRows = (trace: string) =>
  n(
    admin`select count(*)::int as n from evidence_event where environment_id = ${envId()} and trace_id = ${trace}`,
  );
const textRows = (trace: string) =>
  n(
    admin`select count(*)::int as n from span_text where environment_id = ${envId()} and trace_id = ${trace}`,
  );

async function exportLines(credential: Credential): Promise<ExportLine[]> {
  // `api` would parse the NDJSON as one JSON document, so the export is read as text.
  const res = await fetch(
    `${server.baseUrl}/api/v1/projects/${A().tenant.projectId}/export`,
    {
      headers:
        "cookie" in credential
          ? { cookie: credential.cookie }
          : { authorization: `Bearer ${credential.bearer}` },
    },
  );
  expect(res.status).toBe(200);
  return (await res.text())
    .split("\n")
    .filter((l) => l !== "")
    .map((l) => exportLineSchema.parse(JSON.parse(l)));
}

const sweepResultSchema = z.object({
  result: z.object({
    erasures: z.object({
      due: z.number(),
      steps: z.number(),
      rows: z.number(),
      finished: z.number(),
      failed: z.number(),
    }),
  }),
});

/** Runs the `purge:sweep` task now (test-build route) and returns the counts of its erasure pass. */
async function runPurgeSweep(): Promise<
  z.infer<typeof sweepResultSchema>["result"]["erasures"]
> {
  const res = await fetch(`${server.baseUrl}/api/_test/tasks/purge:sweep`, {
    method: "POST",
    headers: { origin: server.baseUrl },
  });
  expect(res.status).toBe(200);
  return sweepResultSchema.parse(await res.json()).result.erasures;
}

interface ErasureRow {
  status: string;
  user_ref: string | null;
  requested_by: string | null;
  requested_at: Date;
  cancelled_by: string | null;
  cancelled_at: Date | null;
  done_at: Date | null;
  counts: Record<string, number | boolean>;
}
const pendingRows = (userId: string) =>
  admin<ErasureRow[]>`
    select status, user_ref, requested_by, requested_at, cancelled_by, cancelled_at, done_at, counts
    from end_user_erasure where tenant_id = ${A().tenant.tenantId} and user_ref = ${userId}`;

interface LedgerRow {
  seq: string;
  hash: string;
  prev_hash: string | null;
  content_hash: string;
}

describe("end-user erasure lifecycle: search, erase, list, late spans, cancel, sweep", () => {
  const USER = `lc-user-${wSuffix}`;
  const OTHER = `lc-other-${wSuffix}`;
  const T = 1; // the user's trace: a child span arrives first, then the root that names the user
  const T_OTHER = 2;
  const PRIVATE = `private text of ${USER}`;
  const erasuresPath = (): string =>
    `${endUsers(A().tenant.projectId)}/erasures`;

  it("walks the life of an erasure and checks response, database and read back at every step", async () => {
    const ingestKey = A().ingestKey;
    const tenantId = A().tenant.tenantId;
    // Precondition: the child span arrives BEFORE the span that names the user.
    await wIngest(
      ingestKey,
      request(T, [
        { i: 2, parent: 1, attrs: [wStr("peer.service", "vendor")] },
      ]),
      request(T, [{ i: 1, attrs: agentAttrs(USER, "lc-conv") }]),
      request(T_OTHER, [{ i: 1, attrs: agentAttrs(OTHER, "lc-conv-other") }]),
    );
    expect(await wListedTraces()).toEqual(
      expect.arrayContaining([wTraceId(T), wTraceId(T_OTHER)]),
    );

    // E1 search: the traces the erasure would take, with the user's own counts.
    const found = await call("search", USER);
    expect(found.status).toBe(200);
    expect(endUserSearchResultSchema.parse(found.body)).toMatchObject({
      userId: USER,
      rows: [
        {
          environment: "prod",
          traces: 1,
          spans: 2,
          conversations: 1,
          turns: 1,
        },
      ],
      pending: null,
    });

    // Reference: the ledger and text of the trace, and the other user's rows.
    const ledgerBefore = await admin<
      LedgerRow[]
    >`select seq::text, hash, prev_hash, content_hash from evidence_event
      where environment_id = ${envId()} and trace_id = ${wTraceId(T)} order by seq`;
    expect(ledgerBefore).toHaveLength(2);
    const textBefore = await textRows(wTraceId(T));
    expect(textBefore).toBeGreaterThan(0);
    const otherSpans = await spanRows(wTraceId(T_OTHER));
    const lookupBefore = await n(
      admin`select count(*)::int as n from end_user_trace where tenant_id = ${tenantId}`,
    );
    const auditBefore = await n(
      admin`select count(*)::int as n from purge_audit where tenant_id = ${tenantId} and scope = 'end_user'`,
    );

    // E2 erase. Response.
    const erased = await call("erase", USER);
    expect(erased.status).toBe(200);
    const result = endUserErasureResultSchema.parse(erased.body);
    expect(result).toMatchObject({
      userId: USER,
      status: "pending",
      environments: 1,
    });
    // Side effects: the request row, with eraseAt = requested_at + 7 days.
    const [row] = await pendingRows(USER);
    expect(row).toMatchObject({
      status: "pending",
      user_ref: USER,
      requested_by: A().userIds.owner,
      cancelled_by: null,
      cancelled_at: null,
      done_at: null,
      counts: { traces: 1, spans: 2 },
    });
    expect(Date.parse(result.eraseAt ?? "")).toBe(
      (row?.requested_at.getTime() ?? 0) + 7 * DAY_MS,
    );
    expect(
      await n(
        admin`select count(*)::int as n from end_user_erasure_trace
          where tenant_id = ${tenantId} and environment_id = ${envId()} and trace_id = ${wTraceId(T)}`,
      ),
    ).toBe(1);
    const [requestedAudit] = await admin<
      {
        requested_by: string | null;
        row_counts: unknown;
        complete: boolean;
        purged_at: Date | null;
      }[]
    >`select requested_by, row_counts, complete, purged_at from purge_audit
      where tenant_id = ${tenantId} and scope = 'end_user' and event = 'requested'
      order by requested_at desc limit 1`;
    expect(requestedAudit).toMatchObject({
      requested_by: A().userIds.owner,
      row_counts: { traces: 1, spans: 2 },
      complete: false,
      purged_at: null,
    });
    expect(JSON.stringify(requestedAudit)).not.toContain(USER);
    expect(
      await n(
        admin`select count(*)::int as n from purge_audit where tenant_id = ${tenantId} and scope = 'end_user'`,
      ),
    ).toBe(auditBefore + 1);
    // Only span rows go; the ledger, text and lookup stay; the other user's trace stays.
    expect(await spanRows(wTraceId(T))).toBe(0);
    expect(
      await admin<LedgerRow[]>`
        select seq::text, hash, prev_hash, content_hash from evidence_event
        where environment_id = ${envId()} and trace_id = ${wTraceId(T)} order by seq`,
    ).toEqual(ledgerBefore);
    expect(await textRows(wTraceId(T))).toBe(textBefore);
    expect(
      await n(
        admin`select count(*)::int as n from end_user_trace where tenant_id = ${tenantId}`,
      ),
    ).toBe(lookupBefore);
    expect(await spanRows(wTraceId(T_OTHER))).toBe(otherSpans);

    // Read back (E4, E1, and the reads): the whole trace is hidden at once.
    const list = pendingErasureListSchema.parse(
      (await api(server, owner(), "GET", erasuresPath())).body,
    );
    expect(list.erasures.find((e) => e.userId === USER)).toEqual({
      userId: USER,
      requestedBy: "it",
      requestedAt: row?.requested_at.toISOString(),
      eraseAt: result.eraseAt,
    });
    const pending = endUserSearchResultSchema.parse(
      (await call("search", USER)).body,
    );
    expect(pending.pending).toEqual({ userId: USER, eraseAt: result.eraseAt });
    expect(pending.rows).toEqual([
      { environment: "prod", traces: 1, spans: 0, conversations: 0, turns: 0 },
    ]);
    expect(pending.shared).toMatchObject({
      users: [],
      usersMore: 0,
      unresolvedTurns: 0,
    });
    expect(await wListedTraces()).not.toContain(wTraceId(T));
    expect(await wListedTraces()).toContain(wTraceId(T_OTHER));
    expect(await listedSpanTraces()).not.toContain(wTraceId(T));
    expect(await conversationPrincipals()).not.toContain(USER);
    expect(await conversationPrincipals()).toContain(OTHER);

    // E2 errors: a second request is a 409 CONFLICT and changes nothing.
    const beforeConflict = await snapshotTenant(admin, tenantId);
    const again = await api(
      server,
      owner(),
      "POST",
      `${endUsers(A().tenant.projectId)}/erase`,
      { userId: USER },
    );
    expect(again.status).toBe(409);
    expect(again.body).toMatchObject({
      defined: true,
      code: "CONFLICT",
      status: 409,
    });
    expect(await snapshotTenant(admin, tenantId)).toEqual(beforeConflict);

    // E5 late spans: a new span of the pending trace, and a new trace of the user.
    const ledgerCount = await ledgerRows(wTraceId(T));
    await wIngest(
      ingestKey,
      request(T, [
        { i: 3, parent: 1, attrs: [wStr("input.value", "late text")] },
      ]),
    );
    await wIngest(
      ingestKey,
      request(3, [{ i: 1, attrs: agentAttrs(USER, "lc-conv") }]),
    );
    expect(await ledgerRows(wTraceId(T))).toBe(ledgerCount + 1);
    expect(await ledgerRows(wTraceId(3))).toBe(1);
    expect(await spanRows(wTraceId(T))).toBe(0);
    expect(await spanRows(wTraceId(3))).toBe(0);
    expect(await textRows(wTraceId(T))).toBeGreaterThan(textBefore);
    expect(
      await n(
        admin`select count(*)::int as n from end_user_erasure_trace where tenant_id = ${tenantId} and trace_id = any(${[wTraceId(T), wTraceId(3)]})`,
      ),
    ).toBe(2);
    const late = endUserSearchResultSchema.parse(
      (await call("search", USER)).body,
    );
    expect(late.rows).toEqual([
      { environment: "prod", traces: 2, spans: 0, conversations: 0, turns: 0 },
    ]);
    expect(await wListedTraces()).not.toContain(wTraceId(3));
    expect(await listedSpanTraces()).not.toContain(wTraceId(T));

    // The export shows the ledger rows of both traces as tombstones and leaves their text out.
    const pendingLines = await exportLines(owner());
    const pendingSeqs = new Set(
      (
        await admin<{ seq: string }[]>`select seq::text from evidence_event
          where environment_id = ${envId()} and trace_id = any(${[wTraceId(T), wTraceId(3)]})`
      ).map((r) => r.seq),
    );
    expect(pendingSeqs.size).toBe(4);
    const events = pendingLines.flatMap((l) =>
      l.type === "event" &&
      l.environment_id === envId() &&
      pendingSeqs.has(String(l.seq))
        ? [l]
        : [],
    );
    expect(events).toHaveLength(4);
    for (const e of events) {
      expect(e).toMatchObject({
        trace_id: null,
        span_id: null,
        event_time: null,
        payload: { redacted: true },
      });
      // While pending, redacted_at is the time of the request.
      expect(Date.parse(e.redacted_at ?? "")).toBe(row?.requested_at.getTime());
    }
    expect(
      pendingLines.some((l) => l.type === "text" && l.value?.includes(PRIVATE)),
    ).toBe(false);
    expect(
      pendingLines.some(
        (l) =>
          l.type === "text" && l.value?.includes(`private text of ${OTHER}`),
      ),
    ).toBe(true);

    // E3 cancel. Response.
    const cancelled = await call("erase/cancel", USER);
    expect(cancelled.status).toBe(200);
    expect(endUserErasureResultSchema.parse(cancelled.body)).toEqual({
      userId: USER,
      status: "cancelled",
      environments: 1,
      eraseAt: null,
    });
    // Side effects.
    const [cancelRow] = await admin<ErasureRow[]>`
      select status, user_ref, requested_by, requested_at, cancelled_by, cancelled_at, done_at, counts
      from end_user_erasure where id = (
        select id from end_user_erasure where tenant_id = ${tenantId} and status = 'cancelled' order by cancelled_at desc limit 1)`;
    expect(cancelRow).toMatchObject({
      status: "cancelled",
      user_ref: null,
      cancelled_by: A().userIds.owner,
    });
    expect(cancelRow?.cancelled_at).toBeInstanceOf(Date);
    expect(
      await n(
        admin`select count(*)::int as n from end_user_erasure_trace where tenant_id = ${tenantId} and trace_id = any(${[wTraceId(T), wTraceId(3)]})`,
      ),
    ).toBe(0);
    const [cancelAudit] = await admin<
      { requested_by: string | null; row_counts: unknown }[]
    >`
      select requested_by, row_counts from purge_audit
      where tenant_id = ${tenantId} and scope = 'end_user' and event = 'cancelled'
      order by requested_at desc limit 1`;
    expect(cancelAudit).toMatchObject({
      requested_by: A().userIds.owner,
      row_counts: {},
    });
    expect(JSON.stringify(cancelAudit)).not.toContain(USER);
    // The spans of both traces are projected again from the ledger (3 spans in T, 1 in the new trace).
    expect(await spanRows(wTraceId(T))).toBe(3);
    expect(await spanRows(wTraceId(3))).toBe(1);
    expect(await textRows(wTraceId(T))).toBeGreaterThan(textBefore);
    // Read back.
    const afterCancel = pendingErasureListSchema.parse(
      (await api(server, owner(), "GET", erasuresPath())).body,
    );
    expect(afterCancel.erasures.map((e) => e.userId)).not.toContain(USER);
    const searched = endUserSearchResultSchema.parse(
      (await call("search", USER)).body,
    );
    expect(searched.pending).toBeNull();
    expect(searched.rows).toEqual([
      { environment: "prod", traces: 2, spans: 4, conversations: 1, turns: 2 },
    ]);
    expect(await wListedTraces()).toEqual(
      expect.arrayContaining([wTraceId(T), wTraceId(3), wTraceId(T_OTHER)]),
    );
    expect(await conversationPrincipals()).toContain(USER);
    // E3 error: nothing is pending any more.
    const beforeNotFound = await snapshotTenant(admin, tenantId);
    const gone = await api(
      server,
      owner(),
      "POST",
      `${endUsers(A().tenant.projectId)}/erase/cancel`,
      { userId: USER },
    );
    expect(gone.status).toBe(404);
    expect(gone.body).toMatchObject({
      defined: true,
      code: "NOT_FOUND",
      status: 404,
    });
    expect(await snapshotTenant(admin, tenantId)).toEqual(beforeNotFound);

    // Erase again, let the grace period pass: cancelling is now a 409 and changes nothing.
    expect((await call("erase", USER)).status).toBe(200);
    // SQL on purpose: `requested_at` is the server clock and the app role cannot write it, so the
    // test moves it back to pass the 7-day grace period (the API has no way to do it).
    await admin`update end_user_erasure set requested_at = now() - interval '8 days'
      where tenant_id = ${tenantId} and status = 'pending' and user_ref = ${USER}`;
    const [secondRequest] = await admin<{ id: string; requested_at: Date }[]>`
      select id, requested_at from end_user_erasure
      where tenant_id = ${tenantId} and status = 'pending' and user_ref = ${USER}`;
    const beforeLate = await snapshotTenant(admin, tenantId);
    const tooLate = await api(
      server,
      owner(),
      "POST",
      `${endUsers(A().tenant.projectId)}/erase/cancel`,
      { userId: USER },
    );
    expect(tooLate.status).toBe(409);
    expect(tooLate.body).toMatchObject({
      defined: true,
      code: "CONFLICT",
      status: 409,
    });
    expect(await snapshotTenant(admin, tenantId)).toEqual(beforeLate);

    // E6 sweep: tombstones, text gone, spans gone, audit, request closed.
    const spanEvents = await n(
      admin`select count(*)::int as n from evidence_event where environment_id = ${envId()} and kind = 'span' and trace_id = any(${[wTraceId(T), wTraceId(3)]})`,
    );
    const textCount = await n(
      admin`select count(*)::int as n from span_text where environment_id = ${envId()} and trace_id = any(${[wTraceId(T), wTraceId(3)]})`,
    );
    const headBefore = await admin<{ seq: string; hash: string }[]>`
      select seq::text, hash from evidence_chain_head where environment_id = ${envId()}`;
    const preSweep = await admin<
      {
        seq: string;
        hash: string;
        prev_hash: string | null;
        content_hash: string;
        received_at: Date;
      }[]
    >`select seq::text, hash, prev_hash, content_hash, received_at from evidence_event
      where environment_id = ${envId()} and seq::text = any(${[...pendingSeqs]}) order by seq`;
    expect(preSweep).toHaveLength(4);
    const lookupOther = await n(
      admin`select count(*)::int as n from end_user_trace where tenant_id = ${tenantId} and user_ref = ${OTHER}`,
    );
    expect(lookupOther).toBeGreaterThan(0);
    const sweepStart = Date.now() - 2000;
    // The test route runs the task twice and answers with the result of the last run, so the
    // counts of the run that did the work are not observable: assert the shape and `failed`;
    // the counts are asserted from the database below.
    const swept = await runPurgeSweep();
    expect(swept.failed).toBe(0);
    await runTaskUntil(
      server,
      "purge:sweep",
      async () =>
        (await n(
          admin`select count(*)::int as n from end_user_erasure where tenant_id = ${tenantId} and status = 'done'`,
        )) === 1,
    );
    const [done] = await admin<ErasureRow[]>`
      select status, user_ref, requested_by, requested_at, cancelled_by, cancelled_at, done_at, counts
      from end_user_erasure where tenant_id = ${tenantId} and status = 'done'`;
    expect(done).toMatchObject({
      status: "done",
      user_ref: null,
      counts: { traces: 2, spans: spanEvents, text: textCount },
    });
    expect(done?.done_at).toBeInstanceOf(Date);
    const [purged] = await admin<
      {
        requested_by: string | null;
        requested_at: Date;
        row_counts: unknown;
        complete: boolean;
        purged_at: Date | null;
      }[]
    >`
      select requested_by, requested_at, row_counts, complete, purged_at from purge_audit
      where tenant_id = ${tenantId} and scope = 'end_user' and event = 'purged'`;
    expect(purged).toMatchObject({
      requested_by: A().userIds.owner,
      row_counts: { traces: 2, spans: spanEvents, text: textCount },
      complete: true,
    });
    expect(purged?.purged_at).toBeInstanceOf(Date);
    // The audit copies the time of the request, not the time of the sweep.
    expect(purged?.requested_at).toEqual(secondRequest?.requested_at);
    expect(
      await n(
        admin`select count(*)::int as n from end_user_erasure_trace where tenant_id = ${tenantId}`,
      ),
    ).toBe(0);
    expect(
      await n(
        admin`select count(*)::int as n from end_user_trace where tenant_id = ${tenantId} and user_ref = ${OTHER}`,
      ),
    ).toBe(lookupOther);
    for (const trace of [wTraceId(T), wTraceId(3)]) {
      expect(await spanRows(trace)).toBe(0);
      expect(await textRows(trace)).toBe(0);
    }
    const tombstones = await admin<
      {
        seq: string;
        hash: string;
        prev_hash: string | null;
        content_hash: string;
        received_at: Date;
        trace_id: string | null;
        span_id: string | null;
        event_time: Date | null;
        payload: unknown;
        redacted_at: Date | null;
        kind: string;
      }[]
    >`select seq::text, hash, prev_hash, content_hash, received_at, trace_id, span_id, event_time,
        payload, redacted_at, kind from evidence_event
      where environment_id = ${envId()} and redacted_at is not null and seq::text = any(${[...pendingSeqs]})
      order by seq`;
    expect(tombstones).toHaveLength(4);
    // Every tombstone, the late span included: identity fields gone, chain fields unchanged,
    // redacted_at is the time of the erase (between the start of the sweep and the closing of the request).
    for (const [i, t] of tombstones.entries()) {
      expect(t).toMatchObject({
        trace_id: null,
        span_id: null,
        event_time: null,
        payload: { redacted: true },
        kind: "span",
      });
      expect(t.seq).toBe(preSweep[i]?.seq);
      expect(t.hash).toBe(preSweep[i]?.hash);
      expect(t.prev_hash).toBe(preSweep[i]?.prev_hash);
      expect(t.content_hash).toBe(preSweep[i]?.content_hash);
      expect(t.received_at).toEqual(preSweep[i]?.received_at);
      expect(t.redacted_at?.getTime()).toBeGreaterThanOrEqual(sweepStart);
      expect(t.redacted_at?.getTime()).toBeLessThanOrEqual(
        done?.done_at?.getTime() ?? 0,
      );
    }
    expect(
      await admin<{ seq: string; hash: string }[]>`
        select seq::text, hash from evidence_chain_head where environment_id = ${envId()}`,
    ).toEqual(headBefore);
    expect(await spanRows(wTraceId(T_OTHER))).toBe(otherSpans);
    expect(await ledgerRows(wTraceId(T_OTHER))).toBe(1);
    expect(
      await n(
        admin`select count(*)::int as n from end_user_trace where tenant_id = ${tenantId} and user_ref = ${USER}`,
      ),
    ).toBe(0);
    // Read back: nothing left for the user, the list is empty, the chain verifies, the export keeps tombstones.
    const empty = endUserSearchResultSchema.parse(
      (await call("search", USER)).body,
    );
    expect(empty).toMatchObject({ rows: [], pending: null });
    expect(
      pendingErasureListSchema
        .parse(
          (
            await api(
              server,
              owner(),
              "GET",
              `${endUsers(A().tenant.projectId)}/erasures`,
            )
          ).body,
        )
        .erasures.map((e) => e.userId),
    ).not.toContain(USER);
    const verify = await api(
      server,
      owner(),
      "GET",
      `${envBase()}/chain/verify`,
    );
    expect(verify.status).toBe(200);
    const verified: ChainVerifyResponse = chainVerifyResponseSchema.parse(
      verify.body,
    );
    expect(verified.ok).toBe(true);
    const finalLines = await exportLines(owner());
    const finalTombstones = finalLines.flatMap((l) =>
      l.type === "event" &&
      l.redacted_at !== null &&
      pendingSeqs.has(String(l.seq))
        ? [l]
        : [],
    );
    expect(finalTombstones).toHaveLength(4);
    // After the erase, the export carries the time of the erase.
    expect(finalTombstones.map((l) => Date.parse(l.redacted_at ?? ""))).toEqual(
      tombstones.map((t) => t.redacted_at?.getTime()),
    );
    expect(JSON.stringify(finalLines)).not.toContain(USER);
    expect(await wListedTraces()).not.toContain(wTraceId(T));
    expect(await wListedTraces()).toContain(wTraceId(T_OTHER));
  }, 400_000);

  it("hides every span of the trace at once, also those that arrived before the span that names the user, on the lists and on the detail reads", async () => {
    const user = `r1-user-${wSuffix}`;
    const N = 10;
    const private_ = `private text of ${user}`;
    await wIngest(
      A().ingestKey,
      // The spans without user arrive first, in two requests; the naming span comes last.
      request(N, [{ i: 3, parent: 2, attrs: [wStr("peer.service", "db")] }]),
      request(N, [
        { i: 2, parent: 1, attrs: [wStr("peer.service", "vendor")] },
      ]),
      request(N, [{ i: 1, attrs: agentAttrs(user, "r1-conv") }]),
    );
    expect(await spanRows(wTraceId(N))).toBe(3);
    expect(await listedSpanTraces()).toContain(wTraceId(N));
    const found = endUserSearchResultSchema.parse(
      (await call("search", user)).body,
    );
    expect(found.rows).toMatchObject([{ traces: 1, spans: 3 }]);

    // The detail reads of the contract (traces/{traceRef}, turns/{turnRef} and its neighbours and text).
    const traces = await api(
      server,
      owner(),
      "GET",
      `${envBase()}/traces?limit=100`,
    );
    const traceRef = tracePageSchema
      .parse(traces.body)
      .items.find((i) => i.traceId === wTraceId(N))?.traceRef;
    expect(traceRef).toBeDefined();
    const turnRef = `${wTraceId(N)}-${wSpanId(N, 1)}`;
    const details = [
      `${envBase()}/traces/${traceRef}`,
      `${envBase()}/turns/${turnRef}`,
      `${envBase()}/turns/${turnRef}/neighbours`,
      `${envBase()}/turns/${turnRef}/text`,
    ];
    const readDetails = async () =>
      Promise.all(
        details.map(async (path) => ({
          path,
          res: await api(server, owner(), "GET", path),
        })),
      );
    // Positive control: the reads answer 200 before the erasure, and the text read shows the text.
    for (const { path, res } of await readDetails()) {
      expect([path, res.status]).toEqual([path, 200]);
    }
    expect(
      JSON.stringify(
        (await api(server, owner(), "GET", details[3] ?? "")).body,
      ),
    ).toContain(private_);

    expect((await call("erase", user)).status).toBe(200);
    expect(await spanRows(wTraceId(N))).toBe(0);
    expect(await wListedTraces()).not.toContain(wTraceId(N));
    expect(await listedSpanTraces()).not.toContain(wTraceId(N));
    expect(await conversationPrincipals()).not.toContain(user);
    expect(await ledgerRows(wTraceId(N))).toBe(3);
    for (const { path, res } of await readDetails()) {
      expect([path, res.status]).toEqual([path, 404]);
      expect(res.body).toMatchObject({
        defined: true,
        code: "NOT_FOUND",
        status: 404,
      });
      // The text of the user does not leak while the erasure is pending.
      expect(JSON.stringify(res.body)).not.toContain(private_);
    }

    expect((await call("erase/cancel", user)).status).toBe(200);
    expect(await spanRows(wTraceId(N))).toBe(3);
    expect(await wListedTraces()).toContain(wTraceId(N));
    expect(await listedSpanTraces()).toContain(wTraceId(N));
    for (const { path, res } of await readDetails()) {
      expect([path, res.status]).toEqual([path, 200]);
    }
  }, 120_000);
});

const validationBodySchema = z.object({
  data: z.object({
    issues: z.array(
      z.object({ path: z.array(z.union([z.string(), z.number()])) }),
    ),
  }),
});

const ghost = `no-such-user-${wSuffix}`;

describe("end-user erasure: roles, other organization and invalid input", () => {
  const routes = [
    { name: "search", method: "POST", path: "search", body: { userId: ghost } },
    { name: "erase", method: "POST", path: "erase", body: { userId: ghost } },
    {
      name: "cancel",
      method: "POST",
      path: "erase/cancel",
      body: { userId: ghost },
    },
    { name: "erasures", method: "GET", path: "erasures", body: undefined },
  ] as const;

  /** What an allowed caller gets for an unknown user: search and list are 200, erase and cancel find nothing (404). */
  const allowed = {
    search: 200,
    erase: 404,
    cancel: 404,
    erasures: 200,
  } as const;
  const forbidden = {
    search: 403,
    erase: 403,
    cancel: 403,
    erasures: 403,
  } as const;
  const roleRows: {
    name: string;
    credential: () => Credential;
    expected: Record<(typeof routes)[number]["name"], number>;
  }[] = [
    {
      name: "cookie:owner",
      credential: () => ({ cookie: A().cookies.owner }),
      expected: allowed,
    },
    {
      name: "cookie:admin",
      credential: () => ({ cookie: A().cookies.admin }),
      expected: allowed,
    },
    {
      name: "cookie:member",
      credential: () => ({ cookie: A().cookies.member }),
      expected: forbidden,
    },
    {
      name: "cookie:viewer",
      credential: () => ({ cookie: A().cookies.viewer }),
      expected: forbidden,
    },
    {
      name: "service-key:viewer",
      credential: () => ({ bearer: A().serviceKeys.viewer.secret }),
      expected: forbidden,
    },
    {
      name: "service-key:member",
      credential: () => ({ bearer: A().serviceKeys.member.secret }),
      expected: forbidden,
    },
    // A service key passes the permission, then erase and cancel need a signed-in user (403).
    {
      name: "service-key:admin",
      credential: () => ({ bearer: A().serviceKeys.admin.secret }),
      expected: { search: 200, erase: 403, cancel: 403, erasures: 200 },
    },
    // A personal token acts as the user that owns it (here the owner), with that user's role.
    {
      name: "personal-token:owner",
      credential: () => ({ bearer: A().personalToken.secret }),
      expected: allowed,
    },
    {
      name: "ingest-key",
      credential: () => ({ bearer: A().ingestKey }),
      expected: { search: 401, erase: 401, cancel: 401, erasures: 401 },
    },
  ];
  const codeOf: Record<number, string> = {
    401: "UNAUTHORIZED",
    403: "FORBIDDEN",
    404: "NOT_FOUND",
  };

  it.each(roleRows.flatMap((r) => routes.map((route) => ({ ...r, route }))))(
    "$name on $route.name answers the status of its role and changes nothing",
    async ({ credential, route, expected }) => {
      const before = await snapshotTenant(admin, A().tenant.tenantId);
      const otherBefore = await snapshotTenant(admin, world.B.tenant.tenantId);
      const res = await api(
        server,
        credential(),
        route.method,
        `${endUsers(A().tenant.projectId)}/${route.path}`,
        route.body,
      );
      const status = expected[route.name];
      expect(res.status).toBe(status);
      if (status === 200) {
        if (route.name === "search") {
          expect(endUserSearchResultSchema.parse(res.body)).toMatchObject({
            rows: [],
            pending: null,
          });
        } else {
          expect(pendingErasureListSchema.parse(res.body).erasures).toEqual(
            expect.any(Array),
          );
        }
      } else {
        expect(res.body).toMatchObject({
          defined: true,
          code: codeOf[status],
          status,
        });
      }
      expect(await snapshotTenant(admin, A().tenant.tenantId)).toEqual(before);
      expect(await snapshotTenant(admin, world.B.tenant.tenantId)).toEqual(
        otherBefore,
      );
    },
  );

  const erasers: { name: string; credential: () => Credential }[] = [
    { name: "cookie:owner", credential: () => ({ cookie: A().cookies.owner }) },
    { name: "cookie:admin", credential: () => ({ cookie: A().cookies.admin }) },
    {
      name: "personal-token:owner",
      credential: () => ({ bearer: A().personalToken.secret }),
    },
    {
      name: "service-key:admin",
      credential: () => ({ bearer: A().serviceKeys.admin.secret }),
    },
  ];

  it.each(erasers.flatMap((c) => routes.map((route) => ({ ...c, route }))))(
    "$name on $route.name of another organization's project answers 404 (403 for a service key on erase and cancel) and changes neither organization",
    async ({ name, credential, route }) => {
      const before = await snapshotTenant(admin, A().tenant.tenantId);
      const otherBefore = await snapshotTenant(admin, world.B.tenant.tenantId);
      const res = await api(
        server,
        credential(),
        route.method,
        `${endUsers(world.B.tenant.projectId)}/${route.path}`,
        route.body,
      );
      // A service key is refused by the signed-in-user rule before the project is looked up.
      const refused =
        name === "service-key:admin" &&
        (route.name === "erase" || route.name === "cancel");
      expect(res.status).toBe(refused ? 403 : 404);
      expect(res.body).toMatchObject({
        defined: true,
        code: refused ? "FORBIDDEN" : "NOT_FOUND",
        status: refused ? 403 : 404,
      });
      expect(await snapshotTenant(admin, A().tenant.tenantId)).toEqual(before);
      expect(await snapshotTenant(admin, world.B.tenant.tenantId)).toEqual(
        otherBefore,
      );
    },
  );

  const invalid: { name: string; body: unknown }[] = [
    { name: "missing userId", body: {} },
    { name: "empty userId", body: { userId: "" } },
    { name: "userId of the wrong type", body: { userId: 42 } },
    { name: "userId of 1025 characters", body: { userId: "x".repeat(1025) } },
  ];
  it.each(
    invalid.flatMap((i) =>
      routes.slice(0, 3).map((route) => ({ ...i, route })),
    ),
  )(
    "$route.name with $name answers 400 VALIDATION and changes nothing",
    async ({ route, body }) => {
      const before = await snapshotTenant(admin, A().tenant.tenantId);
      const res = await api(
        server,
        owner(),
        "POST",
        `${endUsers(A().tenant.projectId)}/${route.path}`,
        body,
      );
      expect(res.status).toBe(400);
      expect(res.body).toMatchObject({
        defined: true,
        code: "VALIDATION",
        status: 400,
      });
      const issues = validationBodySchema.parse(res.body).data.issues;
      expect(issues.some((i) => i.path.includes("userId"))).toBe(true);
      expect(await snapshotTenant(admin, A().tenant.tenantId)).toEqual(before);
    },
  );

  it("search accepts a userId of exactly 1024 characters (E1 bounds 1..1024)", async () => {
    const res = await call("search", "y".repeat(1024));
    expect(res.status).toBe(200);
    expect(endUserSearchResultSchema.parse(res.body).rows).toEqual([]);
  });

  it("every management credential list of the world is covered by the role table", () => {
    const names = new Set(roleRows.map((r) => r.name));
    for (const c of allCredentials(A())) {
      expect(names.has(c.name), c.name).toBe(true);
    }
  });
});
