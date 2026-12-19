import { randomUUID } from "node:crypto";
import postgres from "postgres";
import { z } from "zod";
import { afterAll, beforeAll, describe, expect, inject, it } from "vitest";
import {
  WINDOW,
  getJson,
  ingestFixture,
  postTraces,
  sendJson,
  runTaskUntil,
  startServer,
  type RunningServer,
} from "./harness.ts";
import { seedSession } from "./seed.ts";
import {
  api,
  apiCredentials,
  seedWorld,
  snapshotTenant,
  type Credential,
  type World,
} from "./world.ts";
import type {
  AnalyticsEnvironmentMetricsBody as EnvironmentMetrics,
  AnalyticsTurnDetailBody,
  AnalyticsTurnText,
} from "../../app/src/generated/api/types.gen";
import { zAnalyticsTurnText } from "../../app/src/generated/api/zod.gen";

let admin: postgres.Sql;
let server: RunningServer;

type Attribute = { key: string; value: { stringValue?: string } };
type Request = {
  resourceSpans?: {
    scopeSpans?: {
      spans?: { parentSpanId?: string; attributes?: Attribute[] }[];
    }[];
  }[];
};

const DOCUMENT_ID = /^retrieval\.documents\.(\d+)\.document\.id$/;

/**
 * Adds text to an agent-traces request in place, as an SDK sends it: the prompt and the
 * answer on each root span and the text of each retrieved document.
 */
function addText(body: unknown): void {
  const request = body as Request;
  for (const rs of request.resourceSpans ?? []) {
    for (const ss of rs.scopeSpans ?? []) {
      for (const span of ss.spans ?? []) {
        const attributes = (span.attributes ??= []);
        const texts: Attribute[] = [];
        if (!span.parentSpanId) {
          texts.push(
            { key: "input.value", value: { stringValue: "the question" } },
            { key: "output.value", value: { stringValue: "the answer" } },
          );
        }
        for (const a of attributes) {
          const rank = DOCUMENT_ID.exec(a.key)?.[1];
          if (rank === undefined) continue;
          texts.push({
            key: `retrieval.documents.${rank}.document.content`,
            value: { stringValue: `text of ${a.value.stringValue ?? "?"}` },
          });
        }
        attributes.push(...texts);
      }
    }
  }
}

beforeAll(async () => {
  admin = postgres(inject("adminUrl"));
  server = await startServer();
});

afterAll(async () => {
  server?.process.kill("SIGTERM");
  await admin.end();
});

describe("text retention: the text:sweep", () => {
  it("deletes expired text and leaves metrics and lineage intact", async () => {
    const tenant = await ingestFixture(admin, server, "ctxobs", {
      transform: addText,
    });
    const cookie = await seedSession(admin, tenant);
    const settings = await sendJson(
      server,
      cookie,
      "PATCH",
      `/api/v1/projects/${tenant.projectId}/settings`,
      { textRetentionDays: 1 },
    );
    expect(settings.status).toBe(200);

    // Two turns with retrieved items: the text of the first expires, the second keeps it.
    const turns = await admin<{ ref: string; trace_id: string }[]>`
      select distinct on (t.trace_id) t.trace_id || '-' || t.span_id as ref, t.trace_id
      from span t
      where t.tenant_id = ${tenant.tenantId} and t.turn_kind = 'agent'
        and exists (select 1 from span c join span_document d on d.span_id = c.id
                    where c.trace_id = t.trace_id and c.tenant_id = t.tenant_id)
      order by t.trace_id, t.started_at limit 2`;
    const [expiring, kept] = turns;
    if (expiring === undefined || kept === undefined) {
      throw new Error(
        "the fixture has fewer than two turns with retrieved items",
      );
    }
    const base = `/api/v1/environments/${tenant.environmentId}`;
    const read = async () => ({
      turn: await getJson<AnalyticsTurnDetailBody>(
        server,
        cookie,
        `${base}/turns/${expiring.ref}`,
      ),
      metrics: await getJson<EnvironmentMetrics>(
        server,
        cookie,
        `${base}/metrics?${WINDOW}`,
      ),
      text: await getJson<AnalyticsTurnText>(
        server,
        cookie,
        `${base}/turns/${expiring.ref}/text`,
      ),
      keptText: await getJson<AnalyticsTurnText>(
        server,
        cookie,
        `${base}/turns/${kept.ref}/text`,
      ),
    });
    const ledger = async () =>
      (
        await admin<{ n: number; head: string | null }[]>`
          select count(*)::int as n, max(seq)::text as head from evidence_event
          where tenant_id = ${tenant.tenantId}`
      )[0];

    const before = await read();
    const ledgerBefore = await ledger();
    expect(before.text.prompt).toMatchObject({
      state: "stored",
      text: "the question",
    });
    expect(before.text.answer).toMatchObject({
      state: "stored",
      text: "the answer",
    });
    const items = before.text.toolCalls.flatMap((c) => c.items);
    expect(items.length).toBeGreaterThan(0);
    expect(items.every((i) => i.content.state === "stored")).toBe(true);
    expect(before.keptText.prompt.state).toBe("stored");
    // The ingest spans of the fixture give a known source state to the retrieved items.
    expect(
      before.turn.toolCalls.some((c) =>
        c.contextItems.some((i) => i.lineage.sourceState !== "unknown"),
      ),
    ).toBe(true);

    // The text of every trace but `kept` arrived two days ago: past the retention of one day.
    await admin`
      update span_text set received_at = now() - interval '2 days'
      where tenant_id = ${tenant.tenantId} and trace_id <> ${kept.trace_id}`;
    const live = async () =>
      (
        await admin<{ n: number }[]>`
          select count(*)::int as n from span_text
          where tenant_id = ${tenant.tenantId} and trace_id <> ${kept.trace_id}
            and value is not null`
      )[0]?.n ?? 0;
    await runTaskUntil(server, "text:sweep", async () => (await live()) === 0);

    const after = await read();
    expect(after.text.prompt.state).toBe("expired");
    expect(after.text.prompt.text).toBeNull();
    expect(after.text.answer.state).toBe("expired");
    const expired = after.text.toolCalls.flatMap((c) => c.items);
    expect(expired.every((i) => i.content.state === "expired")).toBe(true);
    // Recent text stays.
    expect(after.keptText).toEqual(before.keptText);
    // Metrics, lineage and the ledger do not change.
    expect(after.turn).toEqual(before.turn);
    expect(after.metrics).toEqual(before.metrics);
    expect(await ledger()).toEqual(ledgerBefore);
  }, 300_000);
});

const textSweepSchema = z.object({
  result: z.object({
    tenants: z.number(),
    projects: z.number(),
    expired: z.number(),
    failed: z.number(),
  }),
});

/** Runs the `text:sweep` task once (test-build route) and returns its result. */
async function runTextSweep(): Promise<
  z.infer<typeof textSweepSchema>["result"]
> {
  const res = await fetch(`${server.baseUrl}/api/_test/tasks/text:sweep`, {
    method: "POST",
    headers: { origin: server.baseUrl },
  });
  expect(res.status).toBe(200);
  return textSweepSchema.parse(await res.json()).result;
}

const str = (key: string, value: string) => ({
  key,
  value: { stringValue: value },
});

/** An OTLP request with one agent turn (prompt and answer) whose root span is `spanId`. */
function turnBody(traceId: string, prompt: string, answer: string) {
  return {
    resourceSpans: [
      {
        resource: { attributes: [str("service.name", "text-it")] },
        scopeSpans: [
          {
            scope: { name: "it.text" },
            spans: [
              {
                traceId,
                spanId: "0000000000000001",
                name: "agent",
                kind: 1,
                startTimeUnixNano: (BigInt(Date.now()) * 1_000_000n).toString(),
                endTimeUnixNano: (
                  BigInt(Date.now() + 500) * 1_000_000n
                ).toString(),
                status: { code: 1 },
                attributes: [
                  str("openinference.span.kind", "AGENT"),
                  str("input.value", prompt),
                  str("output.value", answer),
                ],
              },
            ],
          },
        ],
      },
    ],
  };
}

const traceOf = (n: number, tag: string): string =>
  `${n.toString(16).padStart(4, "0")}${tag.padEnd(12, "0").slice(0, 12)}${"cd".repeat(8)}`;
const turnRef = (traceId: string): string => `${traceId}-0000000000000001`;

describe("text settings, store-text and the text sweep (T1, T2, T3, T4)", () => {
  let w: World;
  const tag = randomUUID().replaceAll("-", "").slice(0, 12);
  beforeAll(async () => {
    w = await seedWorld(admin, server);
  });

  const projectPath = (org: World["A"]): string =>
    `/api/v1/projects/${org.tenant.projectId}`;
  const textOf = async (org: World["A"], trace: string) => {
    const res = await api(
      server,
      { cookie: org.cookies.owner },
      "GET",
      `/api/v1/environments/${org.tenant.environmentId}/turns/${turnRef(trace)}/text`,
    );
    expect(res.status).toBe(200);
    return zAnalyticsTurnText.parse(res.body);
  };
  const dbText = (trace: string) =>
    admin<
      {
        key: string;
        value: string | null;
        bytes: number;
        seq: string;
        expired_at: Date | null;
        received_at: Date;
      }[]
    >`select key, value, bytes, seq::text, expired_at, received_at from span_text
      where trace_id = ${trace} order by key`;
  const ledgerCount = async (org: World["A"]): Promise<number> =>
    (
      await admin<{ n: number }[]>`
        select count(*)::int as n from evidence_event where tenant_id = ${org.tenant.tenantId}`
    )[0]?.n ?? -1;

  it("T1-T4 lifecycle: change the settings, ingest with store-text off and on, lower the retention, sweep", async () => {
    const A = w.A;
    const owner: Credential = { cookie: A.cookies.owner };
    const tenantId = A.tenant.tenantId;
    const stored = traceOf(1, tag);
    const notStored = traceOf(2, tag);
    const later = traceOf(3, tag);

    // Defaults, read back through the project.
    const first = await api(server, owner, "GET", projectPath(A));
    expect(first.body).toMatchObject({
      storeText: true,
      textRetentionDays: 30,
    });

    // T2 with store-text on: text rows written, one per content attribute.
    expect(
      (
        await postTraces(
          server,
          A.ingestKey,
          turnBody(stored, "question 1", "answer 1"),
        )
      ).status,
    ).toBe(200);
    const rows = await dbText(stored);
    expect(rows.map((r) => [r.key, r.value, r.bytes, r.expired_at])).toEqual([
      ["input.value", "question 1", 10, null],
      ["output.value", "answer 1", 8, null],
    ]);
    const body1 = await textOf(A, stored);
    expect(body1).toMatchObject({ storeText: true, retentionDays: 30 });
    expect(body1.prompt).toMatchObject({
      state: "stored",
      text: "question 1",
      key: "input.value",
      bytes: 10,
    });
    expect(body1.answer).toMatchObject({ state: "stored", text: "answer 1" });

    // T1: store-text off. Response, row, read back; nothing else changes.
    const ledgerBefore = await ledgerCount(A);
    const off = await api(
      server,
      owner,
      "PATCH",
      `${projectPath(A)}/settings`,
      { storeText: false },
    );
    expect(off.status).toBe(200);
    expect(off.body).toEqual({ storeText: false, textRetentionDays: 30 });
    expect(
      await admin`select store_text, text_retention_days from project where id = ${A.tenant.projectId}`,
    ).toEqual([{ store_text: false, text_retention_days: 30 }]);
    expect(
      (await api(server, owner, "GET", projectPath(A))).body,
    ).toMatchObject({ storeText: false, textRetentionDays: 30 });
    expect(await ledgerCount(A)).toBe(ledgerBefore);
    // Existing text stays when the switch goes off.
    expect(await dbText(stored)).toEqual(rows);
    expect((await textOf(A, stored)).storeText).toBe(false);

    // T2 with store-text off: accepted, ledger grows, no text, the turn says not_received.
    expect(
      (
        await postTraces(
          server,
          A.ingestKey,
          turnBody(notStored, "secret question", "secret answer"),
        )
      ).status,
    ).toBe(200);
    expect(await ledgerCount(A)).toBeGreaterThan(ledgerBefore);
    expect(await dbText(notStored)).toEqual([]);
    const payloads = JSON.stringify(
      await admin`select payload from evidence_event where tenant_id = ${tenantId} and trace_id = ${notStored}`,
    );
    expect(payloads).not.toContain("secret question");
    expect(payloads).not.toContain("secret answer");
    const body2 = await textOf(A, notStored);
    expect(body2.storeText).toBe(false);
    expect(body2.prompt).toEqual({
      state: "not_received",
      text: null,
      key: null,
      bytes: null,
      receivedAt: null,
    });
    expect(body2.answer.state).toBe("not_received");

    // T1: both fields, retention 5 days.
    const both = await api(
      server,
      owner,
      "PATCH",
      `${projectPath(A)}/settings`,
      { storeText: true, textRetentionDays: 5 },
    );
    expect(both.body).toEqual({ storeText: true, textRetentionDays: 5 });
    expect(
      await admin`select store_text, text_retention_days from project where id = ${A.tenant.projectId}`,
    ).toEqual([{ store_text: true, text_retention_days: 5 }]);
    expect((await textOf(A, stored)).retentionDays).toBe(5);
    expect(
      (
        await postTraces(
          server,
          A.ingestKey,
          turnBody(later, "question 3", "answer 3"),
        )
      ).status,
    ).toBe(200);
    expect((await dbText(later)).map((r) => r.key)).toEqual([
      "input.value",
      "output.value",
    ]);

    // T3: text received 10 days ago is expired by the sweep (retroactive), the recent text stays.
    // SQL on purpose: `received_at` is the server clock; the API cannot make text older.
    await admin`update span_text set received_at = now() - interval '10 days' where trace_id = ${stored}`;
    const before = await dbText(stored);
    const ledgerAtSweep = await ledgerCount(A);
    const laterBefore = await dbText(later);
    // The test route runs the task twice and answers with the last run, so the first run's `expired`
    // is not observable here: the rows are asserted from the database.
    expect((await runTextSweep()).failed).toBe(0);
    const expired = await dbText(stored);
    expect(expired).toHaveLength(2);
    for (const [i, r] of expired.entries()) {
      expect(r.value).toBeNull();
      expect(r.expired_at).toBeInstanceOf(Date);
      expect(r.key).toBe(before[i]?.key);
      expect(r.bytes).toBe(before[i]?.bytes);
      expect(r.seq).toBe(before[i]?.seq);
      expect(r.received_at).toEqual(before[i]?.received_at);
    }
    expect(await dbText(later)).toEqual(laterBefore);
    expect(await ledgerCount(A)).toBe(ledgerAtSweep);
    const body3 = await textOf(A, stored);
    expect(body3.prompt).toMatchObject({
      state: "expired",
      text: null,
      key: "input.value",
      bytes: 10,
    });
    expect(body3.answer.state).toBe("expired");
    expect((await textOf(A, later)).prompt.state).toBe("stored");

    // Raising the retention does not bring the text back, and a second sweep leaves expired rows alone.
    const raised = await api(
      server,
      owner,
      "PATCH",
      `${projectPath(A)}/settings`,
      {
        textRetentionDays: 90,
      },
    );
    expect(raised.body).toEqual({ storeText: true, textRetentionDays: 90 });
    expect((await runTextSweep()).expired).toBe(0);
    expect(await dbText(stored)).toEqual(expired);
    expect((await textOf(A, stored)).prompt.state).toBe("expired");
    expect((await dbText(stored)).every((r) => r.value === null)).toBe(true);
  }, 120_000);

  it("expires old text even when store-text is off, and leaves another organization's text alone", async () => {
    const A = w.A;
    const owner: Credential = { cookie: A.cookies.owner };
    const mine = traceOf(4, tag);
    const theirs = traceOf(5, tag);
    expect(
      (
        await api(server, owner, "PATCH", `${projectPath(A)}/settings`, {
          storeText: true,
          textRetentionDays: 2,
        })
      ).status,
    ).toBe(200);
    expect(
      (await postTraces(server, A.ingestKey, turnBody(mine, "q", "a"))).status,
    ).toBe(200);
    expect(
      (await postTraces(server, w.B.ingestKey, turnBody(theirs, "q", "a")))
        .status,
    ).toBe(200);
    await admin`update span_text set received_at = now() - interval '5 days' where trace_id = any(${[mine, theirs]})`;
    await api(server, owner, "PATCH", `${projectPath(A)}/settings`, {
      storeText: false,
    });
    const otherBefore = await dbText(theirs);
    await runTaskUntil(server, "text:sweep", async () =>
      (await dbText(mine)).every((r) => r.value === null),
    );
    expect((await dbText(mine)).every((r) => r.expired_at !== null)).toBe(true);
    // B keeps the default 30 days: its 5-day-old text stays.
    expect(await dbText(theirs)).toEqual(otherBefore);
    expect((await dbText(theirs)).every((r) => r.value !== null)).toBe(true);
  }, 120_000);

  it("T4: a turn that does not exist is 404, and the read follows the environment's access", async () => {
    const A = w.A;
    const trace = traceOf(6, tag);
    expect(
      (await postTraces(server, A.ingestKey, turnBody(trace, "q6", "a6")))
        .status,
    ).toBe(200);
    const path = `/api/v1/environments/${A.tenant.environmentId}/turns`;
    const cases: {
      name: string;
      credential: Credential;
      ref: string;
      base: string;
      status: number;
    }[] = [
      ...apiCredentials(A).map((c) => ({
        name: c.name,
        credential: c.credential,
        ref: turnRef(trace),
        base: path,
        status: 200,
      })),
      {
        name: "ingest-key",
        credential: { bearer: A.ingestKey },
        ref: turnRef(trace),
        base: path,
        status: 401,
      },
      {
        name: "unknown turn",
        credential: { cookie: A.cookies.viewer },
        ref: turnRef(traceOf(7, tag)),
        base: path,
        status: 404,
      },
      {
        name: "turn of another organization",
        credential: { cookie: A.cookies.owner },
        ref: turnRef(trace),
        base: `/api/v1/environments/${w.B.tenant.environmentId}/turns`,
        status: 404,
      },
    ];
    for (const c of cases) {
      const beforeA = await snapshotTenant(admin, A.tenant.tenantId);
      const beforeB = await snapshotTenant(admin, w.B.tenant.tenantId);
      const res = await api(
        server,
        c.credential,
        "GET",
        `${c.base}/${c.ref}/text`,
      );
      expect([c.name, res.status]).toEqual([c.name, c.status]);
      if (c.status === 404) {
        expect(res.body).toMatchObject({
          defined: true,
          code: "NOT_FOUND",
          status: 404,
        });
      }
      if (c.status === 401) {
        expect(res.body).toMatchObject({
          defined: true,
          code: "UNAUTHORIZED",
          status: 401,
        });
      }
      expect(await snapshotTenant(admin, A.tenant.tenantId)).toEqual(beforeA);
      expect(await snapshotTenant(admin, w.B.tenant.tenantId)).toEqual(beforeB);
    }
  }, 120_000);
});

describe("project settings: roles, other organization and invalid input (T1)", () => {
  let w: World;
  let capped: RunningServer;
  let cw: World;
  beforeAll(async () => {
    w = await seedWorld(admin, server);
    capped = await startServer({ CTXFLOW_LIMITS_RETENTION_MAX_DAYS: "100" });
    cw = await seedWorld(admin, capped);
  });
  afterAll(() => {
    capped?.process.kill("SIGTERM");
  });

  const ok = { textRetentionDays: 30 };
  const codes: Record<number, string> = {
    400: "VALIDATION",
    401: "UNAUTHORIZED",
    403: "FORBIDDEN",
    404: "NOT_FOUND",
  };

  it.each([
    {
      name: "cookie:owner",
      pick: (x: World): Credential => ({ cookie: x.A.cookies.owner }),
      status: 200,
    },
    {
      name: "cookie:admin",
      pick: (x: World): Credential => ({ cookie: x.A.cookies.admin }),
      status: 200,
    },
    {
      name: "cookie:member",
      pick: (x: World): Credential => ({ cookie: x.A.cookies.member }),
      status: 403,
    },
    {
      name: "cookie:viewer",
      pick: (x: World): Credential => ({ cookie: x.A.cookies.viewer }),
      status: 403,
    },
    {
      name: "service-key:admin",
      pick: (x: World): Credential => ({
        bearer: x.A.serviceKeys.admin.secret,
      }),
      status: 200,
    },
    {
      name: "personal-token:owner",
      pick: (x: World): Credential => ({ bearer: x.A.personalToken.secret }),
      status: 200,
    },
    {
      name: "service-key:viewer",
      pick: (x: World): Credential => ({
        bearer: x.A.serviceKeys.viewer.secret,
      }),
      status: 403,
    },
    {
      name: "service-key:member",
      pick: (x: World): Credential => ({
        bearer: x.A.serviceKeys.member.secret,
      }),
      status: 403,
    },
    {
      name: "ingest-key",
      pick: (x: World): Credential => ({ bearer: x.A.ingestKey }),
      status: 401,
    },
  ])(
    "$name on PATCH settings gets $status and changes nothing when refused",
    async ({ pick, status }) => {
      const before = await snapshotTenant(admin, w.A.tenant.tenantId);
      const res = await api(
        server,
        pick(w),
        "PATCH",
        `/api/v1/projects/${w.A.tenant.projectId}/settings`,
        ok,
      );
      expect(res.status).toBe(status);
      if (status === 200)
        expect(res.body).toEqual({ storeText: true, textRetentionDays: 30 });
      else {
        expect(res.body).toMatchObject({
          defined: true,
          code: codes[status],
          status,
        });
        expect(await snapshotTenant(admin, w.A.tenant.tenantId)).toEqual(
          before,
        );
      }
    },
  );

  it("another organization's project is 404 and neither organization changes", async () => {
    const before = await snapshotTenant(admin, w.A.tenant.tenantId);
    const otherBefore = await snapshotTenant(admin, w.B.tenant.tenantId);
    const res = await api(
      server,
      { cookie: w.A.cookies.owner },
      "PATCH",
      `/api/v1/projects/${w.B.tenant.projectId}/settings`,
      { storeText: false },
    );
    expect(res.status).toBe(404);
    expect(res.body).toMatchObject({
      defined: true,
      code: "NOT_FOUND",
      status: 404,
    });
    expect(await snapshotTenant(admin, w.A.tenant.tenantId)).toEqual(before);
    expect(await snapshotTenant(admin, w.B.tenant.tenantId)).toEqual(
      otherBefore,
    );
  });

  it.each([
    { name: "empty body", body: {} },
    { name: "storeText not a boolean", body: { storeText: "yes" } },
    { name: "retention not an integer", body: { textRetentionDays: 1.5 } },
    { name: "retention 0", body: { textRetentionDays: 0 } },
    { name: "retention 3651", body: { textRetentionDays: 3651 } },
    { name: "retention a string", body: { textRetentionDays: "7" } },
  ])("$name gets 400 VALIDATION and writes nothing", async ({ body }) => {
    const before = await snapshotTenant(admin, w.A.tenant.tenantId);
    const res = await api(
      server,
      { cookie: w.A.cookies.owner },
      "PATCH",
      `/api/v1/projects/${w.A.tenant.projectId}/settings`,
      body,
    );
    expect(res.status).toBe(400);
    expect(res.body).toMatchObject({
      defined: true,
      code: "VALIDATION",
      status: 400,
    });
    expect(await snapshotTenant(admin, w.A.tenant.tenantId)).toEqual(before);
  });

  it("refuses a retention above retention.max_days with 409 LIMIT_EXCEEDED and accepts the maximum", async () => {
    const owner: Credential = { cookie: cw.A.cookies.owner };
    const path = `/api/v1/projects/${cw.A.tenant.projectId}/settings`;
    const before = await snapshotTenant(admin, cw.A.tenant.tenantId);
    const over = await api(capped, owner, "PATCH", path, {
      textRetentionDays: 101,
    });
    expect(over.status).toBe(409);
    expect(over.body).toMatchObject({
      defined: true,
      code: "LIMIT_EXCEEDED",
      status: 409,
      data: { code: "limit_reached", limit: "retention.max_days", max: 100 },
    });
    expect(await snapshotTenant(admin, cw.A.tenant.tenantId)).toEqual(before);
    const at = await api(capped, owner, "PATCH", path, {
      textRetentionDays: 100,
    });
    expect(at.status).toBe(200);
    expect(at.body).toEqual({ storeText: true, textRetentionDays: 100 });
    expect(
      (
        await api(
          capped,
          owner,
          "GET",
          `/api/v1/projects/${cw.A.tenant.projectId}`,
        )
      ).body,
    ).toMatchObject({ textRetentionDays: 100 });
  });
});
