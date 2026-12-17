import { randomUUID } from "node:crypto";
import postgres from "postgres";
import { z } from "zod";
import { afterAll, beforeAll, describe, expect, inject, it } from "vitest";
import {
  getRaw,
  ingestFixture,
  postTraces,
  ingestFixtureInto,
  sendJson,
  runTaskUntil,
  startServer,
  type RunningServer,
} from "./harness.ts";
import { chainVerifyResponseSchema } from "../../shared/chain-verify.ts";
import { seedEnvironment, seedSession, type Tenant } from "./seed.ts";
import {
  api,
  seedWorld,
  snapshotTenant,
  type Credential,
  type World,
} from "./world.ts";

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

type Span = {
  traceId?: string;
  spanId?: string;
  parentSpanId?: string;
};
type Request = {
  resourceSpans?: { scopeSpans?: { spans?: Span[] }[] }[];
};

/** Gives the spans of a request new ids (a new set of traces, `prefix` replaces 4 hex digits) with the same content otherwise. */
const renewIds =
  (prefix: string) =>
  (body: unknown): void => {
    const fresh = (id: string | undefined) =>
      id === undefined || id === "" ? id : `${prefix}${id.slice(4)}`;
    for (const rs of (body as Request).resourceSpans ?? []) {
      for (const ss of rs.scopeSpans ?? []) {
        for (const span of ss.spans ?? []) {
          span.traceId = fresh(span.traceId);
          span.spanId = fresh(span.spanId);
          span.parentSpanId = fresh(span.parentSpanId);
        }
      }
    }
  };

/** Calls the real `verifyChain` through the API (floor, lenient window) and checks it passes. */
async function expectChainVerifies(
  cookie: string,
  t: Tenant,
  floor: number,
  headSeq: number,
): Promise<void> {
  const res = await getRaw(
    server,
    cookie,
    `/api/v1/environments/${t.environmentId}/chain/verify`,
  );
  expect(res.status).toBe(200);
  expect(chainVerifyResponseSchema.parse(await res.json())).toEqual({
    ok: true,
    checked: headSeq - floor,
    floor,
  });
}

describe("ledger retention: the scheduled ledger:sweep", () => {
  it("deletes what is older than the retention, keeps the rest and verifies from the floor", async () => {
    // Batch 1 arrives, then it is moved back ten days (rows and text of the same
    // UTC day, so its resources and scopes stay in the day of its spans).
    const tenant = await ingestFixture(admin, server, "ctxobs");
    const cookie = await seedSession(admin, tenant);
    const env = tenant.environmentId;
    // The fixture rewrites ledger rows, which the append-only guard refuses: replica mode (superuser) skips it.
    await admin.begin(async (tx) => {
      await tx`set local session_replication_role = replica`;
      await tx`
        update evidence_event set received_at = date_trunc('day', now()) - interval '10 days' + interval '12 hours'
        where environment_id = ${env}`;
    });
    await admin`
      update span_text set received_at = date_trunc('day', now()) - interval '10 days' + interval '12 hours'
      where environment_id = ${env}`;
    await admin`
      update span set received_at = date_trunc('day', now()) - interval '10 days' + interval '12 hours'
      where environment_id = ${env}`;
    const [boundary] = await admin<{ seq: string; hash: string }[]>`
      select max(seq)::text as seq, (array_agg(hash order by seq desc))[1] as hash
      from evidence_event where environment_id = ${env}`;
    if (boundary === undefined) throw new Error("batch 1 left no ledger rows");
    const oldSeq = Number(boundary.seq);
    const oldTraces = (
      await admin<{ trace_id: string }[]>`
        select distinct trace_id from span where environment_id = ${env}`
    ).map((r) => r.trace_id);
    expect(oldTraces.length).toBeGreaterThan(1);
    // One old trace is sent again today: its turn crosses the cut (evidence on both sides), so its
    // rows and the aggregates it references must survive the sweep without pointing below the floor.
    const crossing = oldTraces[0] ?? "";
    const purged = oldTraces.filter((t) => t !== crossing);

    // Batch 2 arrives today with the same content (the same resources and scopes) under new ids,
    // except the spans of the crossing trace, which keep their ids.
    await ingestFixtureInto(admin, server, tenant, "ctxobs", {
      transform: (body) => {
        const fresh = (id: string | undefined) =>
          id === undefined || id === "" ? id : `dead${id.slice(4)}`;
        for (const rs of (body as Request).resourceSpans ?? []) {
          for (const ss of rs.scopeSpans ?? []) {
            for (const span of ss.spans ?? []) {
              if (span.traceId === crossing) continue;
              span.traceId = fresh(span.traceId);
              span.spanId = fresh(span.spanId);
              span.parentSpanId = fresh(span.parentSpanId);
            }
          }
        }
      },
    });
    const count = async (table: string, where = "") =>
      Number(
        (
          await admin.unsafe<{ n: string }[]>(
            `select count(*)::text as n from ${table} where environment_id = $1 ${where}`,
            [env],
          )
        )[0]?.n,
      );
    const [head] = await admin<{ seq: string; hash: string }[]>`
      select seq::text, hash from evidence_chain_head where environment_id = ${env}`;
    const newRows = await count("evidence_event", `and seq > ${oldSeq}`);
    const tracesOfNew = (
      await admin<{ n: string }[]>`
        select count(distinct trace_id)::text as n from span where environment_id = ${env}
          and seq > ${oldSeq}`
    )[0]?.n;
    const textNew = await count("span_text", `and seq > ${oldSeq}`);
    const projNew = await count("span", `and seq > ${oldSeq}`);
    expect(newRows).toBeGreaterThan(0);
    // Day epoch: batch 2 stored its own resources and scopes, it did not reuse those of ten days ago.
    expect(
      await count(
        "evidence_event",
        `and seq > ${oldSeq} and kind in ('resource', 'scope')`,
      ),
    ).toBeGreaterThan(0);
    expect(
      await count("evidence_event", `and seq <= ${oldSeq} and kind = 'span'`),
    ).toBeGreaterThan(0);

    // Retention of 3 days through the API: batch 1 is past it, batch 2 is not.
    const patch = await sendJson(
      server,
      cookie,
      "PATCH",
      `/api/v1/projects/${tenant.projectId}/environments/${env}/settings`,
      { ledgerRetentionDays: 3 },
    );
    expect(patch.status).toBe(200);
    expect(await patch.json()).toEqual({ ledgerRetentionDays: 3 });

    await runTaskUntil(
      server,
      "ledger:sweep",
      async () => (await count("evidence_event", `and seq <= ${oldSeq}`)) === 0,
    );

    // The ledger: nothing received before the cut, everything of batch 2.
    expect(
      await count(
        "evidence_event",
        `and received_at < date_trunc('day', now() - interval '3 days')`,
      ),
    ).toBe(0);
    expect(await count("evidence_event")).toBe(newRows);
    // Text and span rows of batch 1 are gone, those of batch 2 stay.
    expect(await count("span_text", `and seq <= ${oldSeq}`)).toBe(0);
    expect(await count("span", `and seq <= ${oldSeq}`)).toBe(0);
    expect(await count("span_text")).toBe(textNew);
    expect(await count("span")).toBe(projNew);
    // Read model: the spans of the traces of batch 1 are gone, those of batch 2 stay, and so do
    // the spans of the crossing trace (sent again after the cut, so it has spans on the new side).
    const oldLeft = await admin<{ n: string }[]>`
      select count(*)::text as n from span where environment_id = ${env}
        and trace_id = any (${purged})`;
    expect(oldLeft[0]?.n).toBe("0");
    const newLeft = await admin<{ n: string }[]>`
      select count(distinct trace_id)::text as n from span where environment_id = ${env}`;
    expect(newLeft[0]?.n).toBe(tracesOfNew);
    expect(await count("span", `and trace_id = '${crossing}'`)).toBeGreaterThan(
      0,
    );
    // The child rows of a deleted span go with it.
    for (const table of ["span_document", "span_chunk", "span_artifact_ref"]) {
      expect(
        (
          await admin.unsafe<{ n: string }[]>(
            `select count(*)::text as n from ${table} c where c.environment_id = $1
              and not exists (select 1 from span s where s.id = c.span_id)`,
            [env],
          )
        )[0]?.n,
      ).toBe("0");
    }

    // The floor is the last deleted event; the head did not move.
    const [floor] = await admin<
      { seq: string; hash: string; cut_at: Date }[]
    >`select seq::text, hash, cut_at from evidence_chain_floor where environment_id = ${env}`;
    expect(floor).toMatchObject({ seq: boundary.seq, hash: boundary.hash });
    expect(floor?.cut_at).toBeInstanceOf(Date);
    const [headAfter] = await admin<{ seq: string; hash: string }[]>`
      select seq::text, hash from evidence_chain_head where environment_id = ${env}`;
    expect(headAfter).toEqual(head);

    // The chain verifies from the floor to the head (the real `verifyChain`).
    const headSeq = Number(head?.seq);
    await expectChainVerifies(cookie, tenant, oldSeq, headSeq);

    // The chain still takes appends after a cut (the head guard), and verifies again.
    await ingestFixtureInto(admin, server, tenant, "ctxobs", {
      transform: renewIds("beef"),
    });
    const [headLater] = await admin<{ seq: string }[]>`
      select seq::text from evidence_chain_head where environment_id = ${env}`;
    expect(Number(headLater?.seq)).toBeGreaterThan(headSeq);
    await expectChainVerifies(cookie, tenant, oldSeq, Number(headLater?.seq));
  }, 420_000);
});

const str = (key: string, value: string) => ({
  key,
  value: { stringValue: value },
});

/** One OTLP request with one span `spanId` in trace `traceId`. */
const ledgerSweepSchema = z.object({
  result: z.object({
    tenants: z.number(),
    environments: z.number(),
    trimmed: z.number(),
    failed: z.number(),
  }),
});

/** Runs the `ledger:sweep` task once (test-build route) and returns its result. */
async function runLedgerSweep(): Promise<
  z.infer<typeof ledgerSweepSchema>["result"]
> {
  const res = await fetch(`${server.baseUrl}/api/_test/tasks/ledger:sweep`, {
    method: "POST",
    headers: { origin: server.baseUrl },
  });
  expect(res.status).toBe(200);
  return ledgerSweepSchema.parse(await res.json()).result;
}

const oneSpan = (traceId: string, spanId: string, user?: string) => ({
  resourceSpans: [
    {
      resource: { attributes: [str("service.name", "ledger-it")] },
      scopeSpans: [
        {
          scope: { name: "it.ledger" },
          spans: [
            {
              traceId,
              spanId,
              name: "work",
              kind: 1,
              startTimeUnixNano: (BigInt(Date.now()) * 1_000_000n).toString(),
              endTimeUnixNano: (
                BigInt(Date.now() + 100) * 1_000_000n
              ).toString(),
              status: { code: 1 },
              attributes: [
                str("input.value", "ledger text"),
                ...(user === undefined ? [] : [str("user.id", user)]),
              ],
            },
          ],
        },
      ],
    },
  ],
});

describe("ledger retention (R1, R2): settings, scope of the sweep, errors", () => {
  let w: World;
  let envB2: Tenant;
  const tag = randomUUID().slice(0, 8);
  beforeAll(async () => {
    w = await seedWorld(admin, server);
    envB2 = await seedEnvironment(admin, w.A.tenant, "second");
  });

  const settingsPath = (projectId: string, environmentId: string): string =>
    `/api/v1/projects/${projectId}/environments/${environmentId}/settings`;
  const seqs = async (environmentId: string): Promise<string[]> =>
    (
      await admin<{ seq: string }[]>`
        select seq::text from evidence_event where environment_id = ${environmentId} order by seq`
    ).map((r) => r.seq);
  const dbRetention = async (environmentId: string): Promise<number | null> =>
    (
      await admin<{ d: number | null }[]>`
        select ledger_retention_days as d from environment where id = ${environmentId}`
    )[0]?.d ?? null;

  it("R2 lifecycle: set, read back, clear; the ledger is not touched", async () => {
    const t = w.A.tenant;
    const owner: Credential = { cookie: w.A.cookies.owner };
    const path = settingsPath(t.projectId, t.environmentId);
    expect(
      (
        await postTraces(
          server,
          t.secret,
          oneSpan("a1".repeat(16), "00000000000000a1"),
        )
      ).status,
    ).toBe(200);
    const ledger = await seqs(t.environmentId);
    expect(ledger.length).toBeGreaterThan(0);

    expect((await api(server, owner, "GET", path)).body).toEqual({
      ledgerRetentionDays: null,
    });
    const set = await api(server, owner, "PATCH", path, {
      ledgerRetentionDays: 7,
    });
    expect(set.status).toBe(200);
    expect(set.body).toEqual({ ledgerRetentionDays: 7 });
    expect(await dbRetention(t.environmentId)).toBe(7);
    expect((await api(server, owner, "GET", path)).body).toEqual({
      ledgerRetentionDays: 7,
    });
    expect(await seqs(t.environmentId)).toEqual(ledger);
    // Only that environment changes.
    expect(await dbRetention(envB2.environmentId)).toBeNull();

    const cleared = await api(server, owner, "PATCH", path, {
      ledgerRetentionDays: null,
    });
    expect(cleared.body).toEqual({ ledgerRetentionDays: null });
    expect(await dbRetention(t.environmentId)).toBeNull();
    expect((await api(server, owner, "GET", path)).body).toEqual({
      ledgerRetentionDays: null,
    });
    expect(await seqs(t.environmentId)).toEqual(ledger);
  });

  it("R1 scope: only an environment with a retention is cut; another environment and another organization keep their rows", async () => {
    const withRetention = w.A.tenant;
    const without = envB2;
    const other = w.B.tenant;
    const owner: Credential = { cookie: w.A.cookies.owner };
    const old =
      "date_trunc('day', now()) - interval '10 days' + interval '12 hours'";
    for (const [i, t] of [withRetention, without, other].entries()) {
      expect(
        (
          await postTraces(
            server,
            t.secret,
            oneSpan(
              `b${i}`.repeat(16),
              `00000000000000b${i}`,
              `old-user-${i}-${tag}`,
            ),
          )
        ).status,
      ).toBe(200);
      // SQL on purpose: `received_at` is the server clock and the app role cannot write the ledger
      // (it is append-only), so the test moves the rows back ten days as the superuser, in replica mode.
      await admin.begin(async (tx) => {
        await tx`set local session_replication_role = replica`;
        await tx.unsafe(
          `update evidence_event set received_at = ${old} where environment_id = $1`,
          [t.environmentId],
        );
      });
      // A newer span, so the cut falls between the old rows and this one.
      expect(
        (
          await postTraces(
            server,
            t.secret,
            oneSpan(
              `c${i}`.repeat(16),
              `00000000000000c${i}`,
              `new-user-${i}-${tag}`,
            ),
          )
        ).status,
      ).toBe(200);
    }
    const beforeWithout = await seqs(without.environmentId);
    const beforeOther = await seqs(other.environmentId);
    const beforeWith = await seqs(withRetention.environmentId);
    const hashBefore = new Map(
      (
        await admin<{ seq: string; hash: string }[]>`
          select seq::text, hash from evidence_event where environment_id = ${withRetention.environmentId}`
      ).map((r) => [r.seq, r.hash]),
    );
    const lookups = async (environmentId: string): Promise<string[]> =>
      (
        await admin<{ user_ref: string }[]>`
          select user_ref from end_user_trace where environment_id = ${environmentId} order by user_ref`
      ).map((r) => r.user_ref);
    const lookupBefore = await lookups(withRetention.environmentId);
    expect(lookupBefore).toHaveLength(2);
    const lookupWithout = await lookups(without.environmentId);
    const lookupOther = await lookups(other.environmentId);
    const textOther =
      await admin`select id from span_text where environment_id = ${other.environmentId}`;
    expect(
      (
        await api(
          server,
          owner,
          "PATCH",
          settingsPath(withRetention.projectId, withRetention.environmentId),
          { ledgerRetentionDays: 3 },
        )
      ).status,
    ).toBe(200);

    // The test route runs the task twice and answers with the last run, so `trimmed` of the run that
    // did the work is not observable: it is asserted from the database (rows gone, floor).
    for (let run = 0; run < 10; run++) {
      expect((await runLedgerSweep()).failed).toBe(0);
      if (
        (await seqs(withRetention.environmentId)).length < beforeWith.length
      ) {
        break;
      }
    }

    const after = await seqs(withRetention.environmentId);
    // Rows newer than the cut stay (the span of today and its resource and scope), the old ones go.
    expect(after.length).toBeGreaterThan(0);
    expect(after.every((s) => beforeWith.includes(s))).toBe(true);
    expect(
      await admin`select 1 from evidence_event where environment_id = ${withRetention.environmentId} and received_at < date_trunc('day', now() - interval '3 days')`,
    ).toHaveLength(0);
    const [floor] = await admin<{ seq: string; hash: string }[]>`
      select seq::text, hash from evidence_chain_floor where environment_id = ${withRetention.environmentId}`;
    // The floor is the last deleted event: its hash is the one that event had.
    expect(floor?.hash).toBe(hashBefore.get(floor?.seq ?? ""));
    // The end-user lookup of the deleted trace goes; the one of the trace after the cut stays.
    expect(await lookups(withRetention.environmentId)).toEqual(
      lookupBefore.filter((u) => u.startsWith("new-user-")),
    );
    expect(await lookups(without.environmentId)).toEqual(lookupWithout);
    expect(await lookups(other.environmentId)).toEqual(lookupOther);
    expect(Number(floor?.seq)).toBe(
      Math.max(
        ...beforeWith.map(Number).filter((s) => !after.includes(String(s))),
      ),
    );
    // The environment with no retention and the other organization are untouched.
    expect(await seqs(without.environmentId)).toEqual(beforeWithout);
    expect(await seqs(other.environmentId)).toEqual(beforeOther);
    expect(
      await admin`select 1 from evidence_chain_floor where environment_id = any(${[without.environmentId, other.environmentId]})`,
    ).toHaveLength(0);
    expect(
      await admin`select id from span_text where environment_id = ${other.environmentId}`,
    ).toEqual(textOther);
    // The chain of the cut environment still verifies from its floor.
    const verify = await api(
      server,
      owner,
      "GET",
      `/api/v1/environments/${withRetention.environmentId}/chain/verify`,
    );
    expect(verify.status).toBe(200);
    expect(verify.body).toMatchObject({ ok: true, floor: Number(floor?.seq) });
  }, 120_000);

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
      name: "service-key:member",
      pick: (x: World): Credential => ({
        bearer: x.A.serviceKeys.member.secret,
      }),
      status: 403,
    },
    {
      name: "service-key:viewer",
      pick: (x: World): Credential => ({
        bearer: x.A.serviceKeys.viewer.secret,
      }),
      status: 403,
    },
    {
      name: "ingest-key",
      pick: (x: World): Credential => ({ bearer: x.A.ingestKey }),
      status: 401,
    },
  ])(
    "$name on PATCH environment settings gets $status",
    async ({ pick, status }) => {
      const t = w.A.tenant;
      const before = await snapshotTenant(admin, t.tenantId);
      const res = await api(
        server,
        pick(w),
        "PATCH",
        settingsPath(t.projectId, t.environmentId),
        { ledgerRetentionDays: 14 },
      );
      expect(res.status).toBe(status);
      if (status === 200) {
        expect(res.body).toEqual({ ledgerRetentionDays: 14 });
        expect(await dbRetention(t.environmentId)).toBe(14);
      } else {
        expect(res.body).toMatchObject({
          defined: true,
          code: codes[status],
          status,
        });
        expect(await snapshotTenant(admin, t.tenantId)).toEqual(before);
      }
    },
  );

  it.each(["GET", "PATCH"] as const)(
    "%s on an environment of another organization is 404 and neither organization changes",
    async (method) => {
      const a = w.A.tenant;
      const b = w.B.tenant;
      const before = await snapshotTenant(admin, a.tenantId);
      const otherBefore = await snapshotTenant(admin, b.tenantId);
      const owner: Credential = { cookie: w.A.cookies.owner };
      const cases = [
        settingsPath(b.projectId, b.environmentId),
        // B's environment under A's project: the environment is not in that project.
        settingsPath(a.projectId, b.environmentId),
      ];
      for (const path of cases) {
        const res = await api(
          server,
          owner,
          method,
          path,
          method === "PATCH" ? { ledgerRetentionDays: 9 } : undefined,
        );
        expect([path, res.status]).toEqual([path, 404]);
        expect(res.body).toMatchObject({
          defined: true,
          code: "NOT_FOUND",
          status: 404,
        });
      }
      expect(await snapshotTenant(admin, a.tenantId)).toEqual(before);
      expect(await snapshotTenant(admin, b.tenantId)).toEqual(otherBefore);
    },
  );

  it.each([
    { name: "field missing", body: {} },
    { name: "not an integer", body: { ledgerRetentionDays: 1.5 } },
    { name: "a string", body: { ledgerRetentionDays: "7" } },
    { name: "0", body: { ledgerRetentionDays: 0 } },
    { name: "3651", body: { ledgerRetentionDays: 3651 } },
  ])("$name gets 400 VALIDATION and writes nothing", async ({ body }) => {
    const t = w.A.tenant;
    const before = await snapshotTenant(admin, t.tenantId);
    const res = await api(
      server,
      { cookie: w.A.cookies.owner },
      "PATCH",
      settingsPath(t.projectId, t.environmentId),
      body,
    );
    expect(res.status).toBe(400);
    expect(res.body).toMatchObject({
      defined: true,
      code: "VALIDATION",
      status: 400,
    });
    expect(await snapshotTenant(admin, t.tenantId)).toEqual(before);
  });

  it("refuses a value above retention.max_days, and forever, with 409 LIMIT_EXCEEDED", async () => {
    const capped = await startServer({
      CTXFLOW_LIMITS_RETENTION_MAX_DAYS: "100",
    });
    try {
      const cw = await seedWorld(admin, capped);
      const t = cw.A.tenant;
      const owner: Credential = { cookie: cw.A.cookies.owner };
      const path = settingsPath(t.projectId, t.environmentId);
      const before = await snapshotTenant(admin, t.tenantId);
      for (const value of [101, null]) {
        const res = await api(capped, owner, "PATCH", path, {
          ledgerRetentionDays: value,
        });
        expect([value, res.status]).toEqual([value, 409]);
        expect(res.body).toMatchObject({
          defined: true,
          code: "LIMIT_EXCEEDED",
          status: 409,
          data: {
            code: "limit_reached",
            limit: "retention.max_days",
            max: 100,
          },
        });
      }
      expect(await snapshotTenant(admin, t.tenantId)).toEqual(before);
      const at = await api(capped, owner, "PATCH", path, {
        ledgerRetentionDays: 100,
      });
      expect(at.body).toEqual({ ledgerRetentionDays: 100 });
      expect((await api(capped, owner, "GET", path)).body).toEqual({
        ledgerRetentionDays: 100,
      });
    } finally {
      capped.process.kill("SIGTERM");
    }
  });
});
