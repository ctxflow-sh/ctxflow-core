import { randomUUID } from "node:crypto";
import postgres from "postgres";
import { afterAll, beforeAll, describe, expect, inject, it } from "vitest";
import type { ActionUsersPage } from "../../shared/actions";
import type {
  EndUserErasureResult,
  EndUserSearchResult,
} from "../../shared/end-user-erasure";
import {
  WINDOW,
  getRaw,
  postTraces,
  sendJson,
  startServer,
  type RunningServer,
} from "./harness.ts";
import { seedSession, seedTenant, type Tenant } from "./seed.ts";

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

const suffix = randomUUID().slice(0, 8);
const KEY = "ctxflow.end_user.id";
const NOW_NS = BigInt(Date.now()) * 1_000_000n;
const traceId = (n: number) =>
  `${n.toString(16).padStart(2, "0")}${"dd".repeat(15)}`;
const spanId = (n: number, i: number) =>
  `${n.toString(16).padStart(2, "0")}${i.toString(16).padStart(14, "0")}`;
const str = (key: string, value: string) => ({
  key,
  value: { stringValue: value },
});

/** One turn: an agent root and a tool call; each carries the end-user mark only when asked. */
function turn(
  n: number,
  user: string,
  marks: { root: boolean; tool: boolean },
) {
  const start = (NOW_NS - BigInt(n) * 1_000_000_000n).toString();
  const end = (NOW_NS - BigInt(n) * 1_000_000_000n + 500_000_000n).toString();
  const span = (
    i: number,
    name: string,
    attrs: unknown[],
    parent?: number,
  ) => ({
    traceId: traceId(n),
    spanId: spanId(n, i),
    ...(parent === undefined ? {} : { parentSpanId: spanId(n, parent) }),
    name,
    kind: 1,
    startTimeUnixNano: start,
    endTimeUnixNano: end,
    status: { code: 1 },
    attributes: attrs,
  });
  return {
    resourceSpans: [
      {
        resource: { attributes: [str("service.name", "sdk-keys-agent")] },
        scopeSpans: [
          {
            scope: { name: "it.sdk-keys" },
            spans: [
              span(1, "agent.turn", [
                str("ctxflow.agent.operation", "invoke"),
                str("ctxflow.conversation.id", `conv-${user}`),
                ...(marks.root ? [str(KEY, user)] : []),
              ]),
              span(
                2,
                "agent.tool_call",
                [
                  str("ctxflow.tool.name", "lookup"),
                  str("ctxflow.tool.kind", "tool"),
                  str("ctxflow.tool.status", "OK"),
                  ...(marks.tool ? [str(KEY, user)] : []),
                ],
                1,
              ),
            ],
          },
        ],
      },
    ],
  };
}

const users = {
  both: { id: `sdk-both-${suffix}`, n: 31, marks: { root: true, tool: true } },
  parent: {
    id: `sdk-parent-${suffix}`,
    n: 32,
    marks: { root: true, tool: false },
  },
  child: {
    id: `sdk-child-${suffix}`,
    n: 33,
    marks: { root: false, tool: true },
  },
};
const OTHER = `sdk-other-${suffix}`;

async function post<T>(
  cookie: string,
  t: Tenant,
  path: string,
  userId: string,
) {
  const res = await sendJson(
    server,
    cookie,
    "POST",
    `/api/v1/projects/${t.projectId}/end-users/${path}`,
    { userId },
  );
  return { status: res.status, body: (await res.json()) as T };
}

async function get<T>(cookie: string, url: string): Promise<T> {
  const res = await getRaw(server, cookie, url);
  expect(res.status).toBe(200);
  return (await res.json()) as T;
}

describe("end-user erasure of users sent as ctxflow.end_user.id", () => {
  it("finds, erases and cancels them whichever span holds the mark, and every view follows", async () => {
    const t = await seedTenant(admin, "sdk-keys");
    const cookie = await seedSession(admin, t);
    for (const u of Object.values(users)) {
      expect(
        (await postTraces(server, t.secret, turn(u.n, u.id, u.marks))).status,
      ).toBe(200);
    }
    expect(
      (
        await postTraces(
          server,
          t.secret,
          turn(34, OTHER, { root: true, tool: true }),
        )
      ).status,
    ).toBe(200);
    const env = `/api/v1/environments/${t.environmentId}`;
    const actionUsers = async () =>
      (
        await get<ActionUsersPage>(
          cookie,
          `${env}/actions/users?${WINDOW}&limit=100`,
        )
      ).items.map((i) => i.userRef);

    for (const u of Object.values(users)) {
      const found = await post<EndUserSearchResult>(cookie, t, "search", u.id);
      expect(found.body.rows).toEqual([
        expect.objectContaining({ traces: 1, conversations: 1 }),
      ]);
    }
    // Tools per user agrees with the erasure lookup.
    await expect
      .poll(actionUsers, { timeout: 60_000 })
      .toEqual(expect.arrayContaining(Object.values(users).map((u) => u.id)));

    // Cancel brings back what an erase hid.
    const first = users.both;
    expect(
      (await post<EndUserErasureResult>(cookie, t, "erase", first.id)).status,
    ).toBe(200);
    expect(await actionUsers()).not.toContain(first.id);
    expect(
      (await post<EndUserErasureResult>(cookie, t, "erase/cancel", first.id))
        .status,
    ).toBe(200);
    await expect.poll(actionUsers, { timeout: 60_000 }).toContain(first.id);

    for (const u of Object.values(users)) {
      const erased = await post<EndUserErasureResult>(cookie, t, "erase", u.id);
      expect(erased.status).toBe(200);
    }
    // Every view hides the erased users and keeps the other one.
    const traces = await get<{ items: { traceId: string }[] }>(
      cookie,
      `${env}/traces?limit=100`,
    );
    expect(traces.items.map((i) => i.traceId)).toEqual([traceId(34)]);
    const convs = await get<{ items: { principalRef: string | null }[] }>(
      cookie,
      `${env}/conversations?${WINDOW}&limit=100`,
    );
    expect(convs.items.map((c) => c.principalRef)).toEqual([OTHER]);
    expect(await actionUsers()).toEqual([OTHER]);
    const exported = await (
      await getRaw(server, cookie, `/api/v1/projects/${t.projectId}/export`)
    ).text();
    for (const u of Object.values(users)) expect(exported).not.toContain(u.id);
    expect(exported).toContain(OTHER);
  }, 240_000);
});
