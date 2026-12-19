import postgres from "postgres";
import { afterAll, beforeAll, describe, expect, inject, it } from "vitest";
import type { AnalyticsTurnText as TurnText } from "../../app/src/generated/api/types.gen";
import {
  getJson,
  ingestFixture,
  postTraces,
  sendJson,
  startServer,
  type RunningServer,
} from "./harness.ts";
import { seedSession, seedTenant, type Tenant } from "./seed.ts";

let admin: postgres.Sql;
let server: RunningServer;

const TASKS = ["text:sweep", "purge:sweep", "ledger:sweep", "auth:sweep"];

beforeAll(async () => {
  admin = postgres(inject("adminUrl"));
  server = await startServer();
});

afterAll(async () => {
  server?.process.kill("SIGTERM");
  await admin.end();
});

const sleep = (ms: number): Promise<void> =>
  new Promise((resolve) => setTimeout(resolve, ms));

/** Polls `check` until it holds or `ms` pass. */
async function waitFor(
  check: () => Promise<boolean>,
  ms = 20_000,
): Promise<boolean> {
  const end = Date.now() + ms;
  while (Date.now() < end) {
    if (await check()) return true;
    await sleep(250);
  }
  return check();
}

/** Sets `started_at` of every task to `ago` (a Postgres interval) before now. */
async function setJobRuns(ago: string): Promise<void> {
  await admin`update job_run set started_at = now() - ${ago}::interval
    where name = any(${TASKS})`;
}

/** The age in seconds of the last run of `name`. */
async function ageOf(name: string): Promise<number> {
  const [row] = await admin<{ age: number }[]>`
    select extract(epoch from now() - started_at)::float as age
    from job_run where name = ${name}`;
  if (row === undefined) throw new Error(`no job_run row for ${name}`);
  return row.age;
}

/** Posts one root span with an input text, so the environment has a `span_text` row. */
async function ingestText(t: Tenant, spanId: string): Promise<string> {
  const traceId = `${spanId.padEnd(32, "0")}`.slice(0, 32);
  const res = await postTraces(server, t.secret, {
    resourceSpans: [
      {
        resource: { attributes: [] },
        scopeSpans: [
          {
            scope: { name: "it" },
            spans: [
              {
                traceId,
                spanId,
                name: "trigger-it",
                kind: 1,
                startTimeUnixNano: "1700000000000000000",
                endTimeUnixNano: "1700000001000000000",
                attributes: [
                  {
                    key: "input.value",
                    value: { stringValue: `text of ${spanId}` },
                  },
                ],
              },
            ],
          },
        ],
      },
    ],
  });
  expect(res.status).toBe(200);
  return traceId;
}

/** A tenant with text retention of one day. */
async function retentionTenant(): Promise<{ t: Tenant; cookie: string }> {
  const t = await seedTenant(admin, "trigger");
  const cookie = await seedSession(admin, t);
  const res = await sendJson(
    server,
    cookie,
    "PATCH",
    `/api/v1/projects/${t.projectId}/settings`,
    { textRetentionDays: 1 },
  );
  expect(res.status).toBe(200);
  return { t, cookie };
}

/** Number of texts of the trace that still hold a value. */
async function liveTexts(t: Tenant, traceId: string): Promise<number> {
  const [row] = await admin<{ n: number }[]>`
    select count(*)::int as n from span_text
    where tenant_id = ${t.tenantId} and trace_id = ${traceId}
      and value is not null`;
  return row?.n ?? 0;
}

/** Makes the texts of the trace past the one-day retention. */
async function expireTexts(t: Tenant, traceId: string): Promise<void> {
  await admin`update span_text set received_at = now() - interval '2 days'
    where tenant_id = ${t.tenantId} and trace_id = ${traceId}`;
}

describe("job trigger: sweeps started by activity", () => {
  it("an authenticated request claims a due task and runs it (AC-3)", async () => {
    await setJobRuns("1 minute"); // no setup request may claim
    const { t, cookie } = await retentionTenant();
    const traceId = await ingestText(t, "a3a3a3a3a3a3a3a3");
    expect(await liveTexts(t, traceId)).toBeGreaterThan(0);
    await expireTexts(t, traceId);
    await setJobRuns("2 hours");

    const res = await sendJson(
      server,
      cookie,
      "PATCH",
      `/api/v1/projects/${t.projectId}/settings`,
      { textRetentionDays: 1 },
    );
    expect(res.status).toBe(200);

    expect(await waitFor(async () => (await liveTexts(t, traceId)) === 0)).toBe(
      true,
    );
    expect(await ageOf("text:sweep")).toBeLessThan(60);
  }, 60_000);

  it("an OTLP ingest request claims a due task and runs it (AC-4)", async () => {
    await setJobRuns("1 minute"); // no setup request may claim
    const { t } = await retentionTenant();
    const traceId = await ingestText(t, "a4a4a4a4a4a4a4a4");
    await expireTexts(t, traceId);
    await setJobRuns("2 hours");

    await ingestText(t, "a4b4b4b4b4b4b4b4");

    expect(await waitFor(async () => (await liveTexts(t, traceId)) === 0)).toBe(
      true,
    );
    expect(await ageOf("text:sweep")).toBeLessThan(60);
  }, 60_000);

  it("within an hour of a run, requests do not run the task again (AC-5)", async () => {
    await setJobRuns("1 minute"); // no setup request may claim
    const { t, cookie } = await retentionTenant();
    const traceId = await ingestText(t, "a5a5a5a5a5a5a5a5");
    await expireTexts(t, traceId);
    await setJobRuns("10 minutes");
    const before = await admin<{ name: string; started_at: Date }[]>`
      select name, started_at from job_run where name = any(${TASKS})
      order by name`;

    for (let i = 0; i < 3; i++) {
      const res = await sendJson(
        server,
        cookie,
        "PATCH",
        `/api/v1/projects/${t.projectId}/settings`,
        { textRetentionDays: 1 },
      );
      expect(res.status).toBe(200);
    }
    await ingestText(t, "a5b5b5b5b5b5b5b5");
    await sleep(5_000);

    const after = await admin<{ name: string; started_at: Date }[]>`
      select name, started_at from job_run where name = any(${TASKS})
      order by name`;
    expect(after).toEqual(before);
    expect(await liveTexts(t, traceId)).toBeGreaterThan(0);
  }, 60_000);
});

describe("text retention at read time", () => {
  it("a text past its retention reads expired before any sweep (AC-8)", async () => {
    await setJobRuns("1 minute"); // no setup request may claim
    const t = await ingestFixture(admin, server, "ctxobs", {
      transform: (body) => {
        const request = body as {
          resourceSpans?: {
            scopeSpans?: {
              spans?: {
                parentSpanId?: string;
                attributes?: { key: string; value: { stringValue: string } }[];
              }[];
            }[];
          }[];
        };
        for (const rs of request.resourceSpans ?? [])
          for (const ss of rs.scopeSpans ?? [])
            for (const span of ss.spans ?? [])
              if (!span.parentSpanId)
                (span.attributes ??= []).push(
                  {
                    key: "input.value",
                    value: { stringValue: "the question" },
                  },
                  { key: "output.value", value: { stringValue: "the answer" } },
                );
      },
    });
    const cookie = await seedSession(admin, t);
    const settings = await sendJson(
      server,
      cookie,
      "PATCH",
      `/api/v1/projects/${t.projectId}/settings`,
      { textRetentionDays: 1 },
    );
    expect(settings.status).toBe(200);

    const [turn] = await admin<{ ref: string }[]>`
      select t.trace_id || '-' || t.span_id as ref from span t
      where t.tenant_id = ${t.tenantId} and t.turn_kind = 'agent'
      order by t.started_at limit 1`;
    if (turn === undefined) throw new Error("the fixture has no agent turn");
    const url = `/api/v1/environments/${t.environmentId}/turns/${turn.ref}/text`;

    // No sweep may run during the read: every task counts as just run.
    await setJobRuns("1 minute");
    expect((await getJson<TurnText>(server, cookie, url)).prompt.state).toBe(
      "stored",
    );

    await admin`update span_text set received_at = now() - interval '2 days'
      where tenant_id = ${t.tenantId}`;
    const read = await getJson<TurnText>(server, cookie, url);
    expect(read.prompt.state).toBe("expired");
    expect(read.prompt.text).toBeNull();
    expect(read.answer.state).toBe("expired");
    expect(read.answer.text).toBeNull();
    // The sweep has not run: the value is still in the database.
    const [stored] = await admin<{ n: number }[]>`
      select count(*)::int as n from span_text
      where tenant_id = ${t.tenantId} and value is not null`;
    expect(stored?.n).toBeGreaterThan(0);
  }, 120_000);
});
