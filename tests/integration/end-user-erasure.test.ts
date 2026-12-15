import { randomUUID } from "node:crypto";
import postgres from "postgres";
import { afterAll, beforeAll, describe, expect, inject, it } from "vitest";
import type { ConversationPage } from "../../shared/agent-read";
import type { EnvironmentCapabilities } from "../../shared/capabilities";
import type { ChainVerifyResponse } from "../../shared/chain-verify";
import type {
  EndUserErasureResult,
  EndUserSearchResult,
} from "../../shared/end-user-erasure";
import { exportLineSchema } from "../../shared/project-export";
import {
  WINDOW,
  getRaw,
  postTraces,
  sendJson,
  runTaskUntil,
  startServer,
  type RunningServer,
} from "./harness.ts";
import { AUTH_SECRET, seedSession, seedTenant, type Tenant } from "./seed.ts";

let admin: postgres.Sql;
let server: RunningServer;

const sleep = (ms: number) => new Promise((r) => setTimeout(r, ms));

beforeAll(async () => {
  admin = postgres(inject("adminUrl"));
  server = await startServer();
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

/** The signals S1-S6 of an environment (capabilities API), in a form that can be compared across tenants. */
async function signalsOf(cookie: string, t: Tenant): Promise<object[]> {
  const res = await getRaw(
    server,
    cookie,
    `/api/v1/environments/${t.environmentId}/capabilities`,
  );
  expect(res.status).toBe(200);
  return ((await res.json()) as EnvironmentCapabilities).signals
    .filter((s) => ["S1", "S2", "S3", "S4", "S5", "S6"].includes(s.signal))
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
    expect((await post<unknown>(cookie, t, "erase", USER_A)).status).toBe(409);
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
    expect(((await verify.json()) as ChainVerifyResponse).ok).toBe(true);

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
  it("answers 403 to member and viewer on search, erase and cancel", async () => {
    const t = await seedTenant(admin, "erase-roles");
    for (const role of ["member", "viewer"] as const) {
      const cookie = await seedSession(admin, t, AUTH_SECRET, role);
      for (const path of ["search", "erase", "erase/cancel"]) {
        const res = await post<unknown>(cookie, t, path, USER_A);
        expect([role, path, res.status]).toEqual([role, path, 403]);
      }
    }
  });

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
