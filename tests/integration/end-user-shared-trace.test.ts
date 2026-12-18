import { randomUUID } from "node:crypto";
import postgres from "postgres";
import { afterAll, beforeAll, describe, expect, inject, it } from "vitest";
import {
  postTraces,
  sendJson,
  startServer,
  type RunningServer,
} from "./harness.ts";
import { seedEnvironment, seedSession, seedTenant } from "./seed.ts";
import type { ErasureSearchBody } from "../../app/src/generated/api/types.gen";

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
const FRANK = `u-frank-${suffix}`;
const GINA = `u-gina-${suffix}`;
const SOLO = `u-solo-${suffix}`;
const NOW_MS = Date.now();
const str = (key: string, value: string) => ({
  key,
  value: { stringValue: value },
});
const ns = (ms: number) => (BigInt(NOW_MS + ms) * 1_000_000n).toString();

interface S {
  id: string;
  parent?: string;
  from: number;
  to: number;
  attrs: ReturnType<typeof str>[];
}
const agent = (user: string, conv: string) => [
  str("openinference.span.kind", "AGENT"),
  str("user.id", user),
  str("session.id", conv),
];

/** One trace of one service from a list of spans (offsets in ms). */
function trace(traceId: string, spans: S[]) {
  return {
    resourceSpans: [
      {
        resource: { attributes: [str("service.name", "batch-api")] },
        scopeSpans: [
          {
            scope: { name: "it.shared" },
            spans: spans.map((s) => ({
              traceId,
              spanId: s.id,
              ...(s.parent ? { parentSpanId: s.parent } : {}),
              name: s.parent ? "child" : "POST /batch/answer",
              kind: 1,
              startTimeUnixNano: ns(s.from),
              endTimeUnixNano: ns(s.to),
              status: { code: 1 },
              attributes: s.attrs,
            })),
          },
        ],
      },
    ],
  };
}

async function search(
  cookie: string,
  projectId: string,
  userId: string,
): Promise<ErasureSearchBody> {
  const res = await sendJson(
    server,
    cookie,
    "POST",
    `/api/v1/projects/${projectId}/end-users/search`,
    { userId },
  );
  expect(res.status).toBe(200);
  return (await res.json()) as ErasureSearchBody;
}

const id = (n: number) => n.toString(16).padStart(16, "0");
const tid = (c: string) => c.repeat(32).slice(0, 32);
const bare = [str("openinference.span.kind", "AGENT")];

describe("end-user data on traces shared by several users", () => {
  it("counts only the user's own turn and lists the other user", async () => {
    const t = await seedTenant(admin, "shared");
    const cookie = await seedSession(admin, t);
    await postTraces(
      server,
      t.secret,
      trace(tid("5a"), [
        { id: id(1), from: -5000, to: -4000, attrs: [] },
        {
          id: id(2),
          parent: id(1),
          from: -5000,
          to: -4800,
          attrs: agent(FRANK, "conv-frank"),
        },
        { id: id(3), parent: id(2), from: -4950, to: -4850, attrs: [] },
        {
          id: id(4),
          parent: id(1),
          from: -4500,
          to: -4300,
          attrs: agent(GINA, "conv-gina"),
        },
        { id: id(5), parent: id(4), from: -4450, to: -4350, attrs: [] },
      ]),
    );
    await postTraces(
      server,
      t.secret,
      trace(tid("6b"), [
        { id: id(1), from: -3000, to: -2800, attrs: agent(SOLO, "conv-solo") },
        { id: id(2), parent: id(1), from: -2950, to: -2850, attrs: [] },
      ]),
    );
    const frank = await search(cookie, t.projectId, FRANK);
    expect(frank.rows).toEqual([
      { environment: "prod", traces: 1, spans: 2, conversations: 1, turns: 1 },
    ]);
    expect(frank.shared).toEqual({
      users: [
        {
          environment: "prod",
          userRef: GINA,
          turns: 1,
          conversations: ["conv-gina"],
        },
      ],
      usersMore: 0,
      unresolvedTurns: 0,
      partial: false,
    });
    const gina = await search(cookie, t.projectId, GINA);
    expect(gina.rows[0]).toMatchObject({ spans: 2, turns: 1 });
    expect(gina.shared.users.map((u) => u.userRef)).toEqual([FRANK]);
    const solo = await search(cookie, t.projectId, SOLO);
    expect(solo.rows[0]).toMatchObject({ traces: 1, spans: 2, turns: 1 });
    expect(solo.shared).toEqual({
      users: [],
      usersMore: 0,
      unresolvedTurns: 0,
      partial: false,
    });
  });

  it("marks only on downstream spans: the turns resolve to no user, they are not 'other users'", async () => {
    const t = await seedTenant(admin, "downstream");
    const cookie = await seedSession(admin, t);
    await postTraces(
      server,
      t.secret,
      trace(tid("7c"), [
        { id: id(1), from: -5000, to: -4000, attrs: [] },
        { id: id(2), parent: id(1), from: -5000, to: -4800, attrs: bare },
        {
          id: id(3),
          parent: id(2),
          from: -4950,
          to: -4850,
          attrs: [str("user.id", FRANK)],
        },
        { id: id(4), parent: id(1), from: -4500, to: -4300, attrs: bare },
        {
          id: id(5),
          parent: id(4),
          from: -4450,
          to: -4350,
          attrs: [str("user.id", GINA)],
        },
      ]),
    );
    const frank = await search(cookie, t.projectId, FRANK);
    expect(frank.rows[0]).toMatchObject({ traces: 1, turns: 0 });
    expect(frank.shared.unresolvedTurns).toBe(2);
    expect(frank.shared.users).toEqual([
      { environment: "prod", userRef: GINA, turns: 0, conversations: [] },
    ]);
  });

  it("lists another user's span outside any turn", async () => {
    const t = await seedTenant(admin, "outside");
    const cookie = await seedSession(admin, t);
    await postTraces(
      server,
      t.secret,
      trace(tid("8d"), [
        { id: id(1), from: -5000, to: -4000, attrs: [] },
        {
          id: id(2),
          parent: id(1),
          from: -5000,
          to: -4800,
          attrs: agent(FRANK, "conv-frank"),
        },
        {
          id: id(3),
          parent: id(1),
          from: -4500,
          to: -4300,
          attrs: agent(SOLO, "conv-solo"),
        },
        {
          id: id(4),
          parent: id(1),
          from: -4200,
          to: -4100,
          attrs: [str("user.id", GINA)],
        },
      ]),
    );
    const frank = await search(cookie, t.projectId, FRANK);
    expect(frank.rows[0]).toMatchObject({ turns: 1, spans: 1 });
    expect(frank.shared.users.map((u) => [u.userRef, u.turns])).toEqual([
      [SOLO, 1],
      [GINA, 0],
    ]);
  });

  it("lists other users of a trace with no turns", async () => {
    const t = await seedTenant(admin, "noturns");
    const cookie = await seedSession(admin, t);
    await postTraces(
      server,
      t.secret,
      trace(tid("9e"), [
        { id: id(1), from: -5000, to: -4000, attrs: [str("user.id", FRANK)] },
        {
          id: id(2),
          parent: id(1),
          from: -4900,
          to: -4800,
          attrs: [str("user.id", GINA)],
        },
      ]),
    );
    const frank = await search(cookie, t.projectId, FRANK);
    expect(frank.rows[0]).toMatchObject({ traces: 1, turns: 0, spans: 0 });
    expect(frank.shared.users.map((u) => u.userRef)).toEqual([GINA]);
  });

  it("reports each environment of a user", async () => {
    const t = await seedTenant(admin, "multienv");
    const stage = await seedEnvironment(admin, t, "stage");
    const cookie = await seedSession(admin, t);
    const two = (c: string) => [
      { id: id(1), from: -5000, to: -4000, attrs: [] },
      {
        id: id(2),
        parent: id(1),
        from: -5000,
        to: -4800,
        attrs: agent(FRANK, "conv-f"),
      },
      {
        id: id(3),
        parent: id(1),
        from: -4500,
        to: -4300,
        attrs: agent(c, "conv-o"),
      },
    ];
    await postTraces(server, t.secret, trace(tid("a1"), two(GINA)));
    await postTraces(server, stage.secret, trace(tid("a2"), two(SOLO)));
    const frank = await search(cookie, t.projectId, FRANK);
    expect(frank.rows.map((r) => [r.environment, r.turns])).toEqual([
      ["prod", 1],
      ["stage", 1],
    ]);
    expect(
      frank.shared.users.map((u) => [u.environment, u.userRef]).sort(),
    ).toEqual([
      ["prod", GINA],
      ["stage", SOLO],
    ]);
  });
});
