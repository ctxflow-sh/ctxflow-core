import postgres from "postgres";
import { afterAll, beforeAll, describe, expect, inject, it } from "vitest";
import { exportLineSchema } from "../../shared/project-export";
import { stableRef } from "../../server/utils/ref";
import {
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

const RETENTION_DAYS = 3;
const trace = (n: number) => n.toString(16).padStart(32, "0");
const span = (n: number) => n.toString(16).padStart(16, "0");
/** Three traces: received before the floor, exactly on it, and now. */
const BEFORE = 1;
const ON_FLOOR = 2;
const AFTER = 3;

/** One OTLP request with one span (with an input text, so `span_text` gets a row) of trace `n`. */
async function ingestTrace(t: Tenant, n: number): Promise<void> {
  const res = await postTraces(server, t.secret, {
    resourceSpans: [
      {
        resource: {
          attributes: [
            { key: "service.name", value: { stringValue: "retention-read" } },
          ],
        },
        scopeSpans: [
          {
            scope: { name: "it" },
            spans: [
              {
                traceId: trace(n),
                spanId: span(n),
                name: `retention-${n}`,
                kind: 2,
                startTimeUnixNano: "1700000000000000000",
                endTimeUnixNano: "1700000001000000000",
                status: { code: 1 },
                attributes: [
                  {
                    key: "input.value",
                    value: { stringValue: `retention text ${n}` },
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
}

/** Marks every sweep task as run a minute ago, so no request of the case claims a sweep that would delete the old rows. */
async function quietSweeps(): Promise<void> {
  await admin`update job_run set started_at = now() - interval '1 minute'
    where name = any(${["text:sweep", "purge:sweep", "ledger:sweep", "auth:sweep"]})`;
}

/** Today's retention floor in UTC, as the day boundary N days back (same definition as the sweep cut). */
async function floorOf(days: number): Promise<Date> {
  // The server computes the floor at read time: do not start a case close to UTC midnight, or the floor moves a day mid-test.
  // The wait (at most 121 s) plus the case (about 25 s) fits the 240 s timeout of the cases.
  const toMidnight = 86_400_000 - (Date.now() % 86_400_000);
  if (toMidnight < 120_000) {
    await new Promise((r) => setTimeout(r, toMidnight + 1_000));
  }
  const [row] = await admin<{ floor: Date }[]>`
    select (date_trunc('day', now() at time zone 'UTC' - make_interval(days => ${days})) at time zone 'UTC') as floor`;
  if (row === undefined) throw new Error("no floor");
  return row.floor;
}

/** Moves every row of trace `n` to `receivedAt`. Ledger rows are append-only: replica mode (superuser) skips the guard. */
async function receivedAt(t: Tenant, n: number, at: Date): Promise<void> {
  const env = t.environmentId;
  const tid = trace(n);
  await admin.begin(async (tx) => {
    await tx`set local session_replication_role = replica`;
    await tx`update evidence_event set received_at = ${at} where environment_id = ${env} and trace_id = ${tid}`;
  });
  await admin`update span_text set received_at = ${at} where environment_id = ${env} and trace_id = ${tid}`;
  await admin`update span set received_at = ${at} where environment_id = ${env} and trace_id = ${tid}`;
}

/** An environment with the three traces dated before the floor, on it and after it. */
async function seedDated(label: string, floor: Date) {
  const tenant = await seedTenant(admin, label);
  for (const n of [BEFORE, ON_FLOOR, AFTER]) await ingestTrace(tenant, n);
  await receivedAt(tenant, BEFORE, new Date(floor.getTime() - 3_600_000));
  await receivedAt(tenant, ON_FLOOR, floor);
  const cookie = await seedSession(admin, tenant);
  return { tenant, cookie };
}

type Row = { traceId: string };
type Page = { items: Row[] };
type Detail = { spans: Row[] };

const apiOf = (t: Tenant) => `/api/v1/environments/${t.environmentId}`;

/** A 30-day window up to tomorrow: it covers the three dated traces (the read accepts at most 90 days). */
const readWindow = () =>
  `from=${encodeURIComponent(new Date(Date.now() - 30 * 86_400_000).toISOString())}&to=${encodeURIComponent(new Date(Date.now() + 86_400_000).toISOString())}`;

/** Trace ids a window read returns (`/spans` and `/traces`, whole-history window). */
async function windowTraces(
  cookie: string,
  t: Tenant,
  path: "spans" | "traces",
): Promise<string[]> {
  const res = await getRaw(
    server,
    cookie,
    `${apiOf(t)}/${path}?${readWindow()}&limit=100`,
  );
  expect(res.status).toBe(200);
  const ids = ((await res.json()) as Page).items.map((i) => i.traceId);
  return [...new Set(ids)].sort();
}

/** Trace ids of the trace detail read: empty when the trace is not found (404) or has no spans. */
async function detailTraces(
  cookie: string,
  t: Tenant,
  n: number,
): Promise<string[]> {
  const res = await getRaw(
    server,
    cookie,
    `${apiOf(t)}/traces/${stableRef(t.environmentId, trace(n))}`,
  );
  if (res.status === 404) return [];
  expect(res.status).toBe(200);
  return ((await res.json()) as Detail).spans.map((s) => s.traceId);
}

/** Trace ids that appear in the NDJSON export of the project, in ledger events and in text rows. */
async function exportedTraces(
  cookie: string,
  t: Tenant,
): Promise<{ events: string[]; texts: string[] }> {
  const res = await getRaw(
    server,
    cookie,
    `/api/v1/projects/${t.projectId}/export`,
  );
  expect(res.status).toBe(200);
  const lines = (await res.text())
    .split("\n")
    .filter((l) => l !== "")
    .map((l) => exportLineSchema.parse(JSON.parse(l)));
  const ids = (type: "event" | "text") =>
    [
      ...new Set(
        lines.flatMap((l) =>
          l.type === type && l.trace_id !== null ? [l.trace_id] : [],
        ),
      ),
    ].sort();
  return { events: ids("event"), texts: ids("text") };
}

describe("ledger retention applied at read time (before the sweep runs)", () => {
  it("hides what was received before the floor in window reads, detail reads and the export; keeps the rest", async () => {
    const floor = await floorOf(RETENTION_DAYS);
    await quietSweeps();
    const { tenant, cookie } = await seedDated("ret-read-on", floor);
    const visible = [trace(ON_FLOOR), trace(AFTER)].sort();
    const all = [trace(BEFORE), trace(ON_FLOOR), trace(AFTER)].sort();

    // No retention yet: AC-3, everything reads as before.
    expect(await windowTraces(cookie, tenant, "spans")).toEqual(all);
    expect(await windowTraces(cookie, tenant, "traces")).toEqual(all);
    expect(await detailTraces(cookie, tenant, BEFORE)).toEqual([trace(BEFORE)]);
    expect((await exportedTraces(cookie, tenant)).events).toEqual(all);
    expect((await exportedTraces(cookie, tenant)).texts).toEqual(all);

    const patch = await sendJson(
      server,
      cookie,
      "PATCH",
      `/api/v1/projects/${tenant.projectId}/environments/${tenant.environmentId}/settings`,
      { ledgerRetentionDays: RETENTION_DAYS },
    );
    expect(patch.status).toBe(200);
    expect(await patch.json()).toEqual({ ledgerRetentionDays: RETENTION_DAYS });

    // AC-1: window reads hide the span received before the floor; AC-4: the others stay.
    expect(await windowTraces(cookie, tenant, "spans")).toEqual(visible);
    expect(await windowTraces(cookie, tenant, "traces")).toEqual(visible);
    // AC-2: detail read of the old trace finds nothing; the visible ones still resolve.
    expect(await detailTraces(cookie, tenant, BEFORE)).toEqual([]);
    expect(await detailTraces(cookie, tenant, ON_FLOOR)).toEqual([
      trace(ON_FLOOR),
    ]);
    expect(await detailTraces(cookie, tenant, AFTER)).toEqual([trace(AFTER)]);
    // AC-2: the export hides the old ledger events and text rows too.
    const exported = await exportedTraces(cookie, tenant);
    expect(exported.events).toEqual(visible);
    expect(exported.texts).toEqual(visible);

    // The sweep did not run: the old rows are still physically there, so the read hid them on its own.
    const [old] = await admin<
      { spans: number; events: number; texts: number }[]
    >`
      select
        (select count(*)::int from span where environment_id = ${tenant.environmentId} and trace_id = ${trace(BEFORE)}) as spans,
        (select count(*)::int from evidence_event where environment_id = ${tenant.environmentId} and trace_id = ${trace(BEFORE)}) as events,
        (select count(*)::int from span_text where environment_id = ${tenant.environmentId} and trace_id = ${trace(BEFORE)}) as texts`;
    expect(old?.spans).toBe(1);
    expect(old?.events).toBeGreaterThan(0);
    expect(old?.texts).toBeGreaterThan(0);
  }, 240_000);

  it("an environment without retention keeps reading everything (AC-3), also next to one that has it", async () => {
    const floor = await floorOf(RETENTION_DAYS);
    await quietSweeps();
    const { tenant, cookie } = await seedDated("ret-read-off", floor);
    const all = [trace(BEFORE), trace(ON_FLOOR), trace(AFTER)].sort();
    // Another organization with the retention set must not change this environment's reads.
    const other = await seedDated("ret-read-other", floor);
    const patch = await sendJson(
      server,
      other.cookie,
      "PATCH",
      `/api/v1/projects/${other.tenant.projectId}/environments/${other.tenant.environmentId}/settings`,
      { ledgerRetentionDays: RETENTION_DAYS },
    );
    expect(patch.status).toBe(200);

    expect(await windowTraces(cookie, tenant, "spans")).toEqual(all);
    expect(await windowTraces(cookie, tenant, "traces")).toEqual(all);
    expect(await detailTraces(cookie, tenant, BEFORE)).toEqual([trace(BEFORE)]);
    const exported = await exportedTraces(cookie, tenant);
    expect(exported.events).toEqual(all);
    expect(exported.texts).toEqual(all);
  }, 240_000);
});
