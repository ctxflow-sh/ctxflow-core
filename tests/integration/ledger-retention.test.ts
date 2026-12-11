import postgres from "postgres";
import { afterAll, beforeAll, describe, expect, inject, it } from "vitest";
import {
  getRaw,
  ingestFixture,
  ingestFixtureInto,
  sendJson,
  runTaskUntil,
  startServer,
  type RunningServer,
} from "./harness.ts";
import { chainVerifyResponseSchema } from "../../shared/chain-verify.ts";
import { seedSession, type Tenant } from "./seed.ts";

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
    `/api/environments/${t.environmentId}/chain/verify`,
  );
  expect(res.status).toBe(200);
  expect(chainVerifyResponseSchema.parse(await res.json())).toEqual({
    ok: true,
    checked: headSeq - floor,
    floor,
  });
}

describe("ledger retention (ADR-021): the scheduled ledger:sweep", () => {
  it("deletes what is older than the retention, keeps the rest and verifies from the floor", async () => {
    // Batch 1 arrives, then it is moved back ten days (rows and text of the same
    // UTC day, so its resources and scopes stay in the day of its spans).
    const tenant = await ingestFixture(admin, server, "ctxobs", {
      observe: true,
    });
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
      observe: true,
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
      `/api/projects/${tenant.projectId}/environments/${env}/settings`,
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
    // Text and projection of batch 1 are gone, those of batch 2 stay.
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
