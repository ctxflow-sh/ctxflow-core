import postgres from "postgres";
import { afterAll, beforeAll, describe, expect, inject, it } from "vitest";
import { z } from "zod";
import { postTraces, startServer, type RunningServer } from "./harness.ts";
import { api, seedWorld, snapshotTenant, type World } from "./world.ts";

let admin: postgres.Sql;
let server: RunningServer;
let world: World;
/** Role the app connects as (from `appUrl`). */
let appRole = "";

/** Longest a request may take while the database refuses the app role, or the server may take to recover. */
const REQUEST_TIMEOUT_MS = 15_000;
const RECOVERY_TIMEOUT_MS = 30_000;

const sleep = (ms: number): Promise<void> =>
  new Promise((resolve) => setTimeout(resolve, ms));

/** The app role can log in again. */
async function allowLogin(): Promise<void> {
  await admin`select 1`; // fails loudly if the admin connection is gone
  await admin.unsafe(`ALTER ROLE ${appRole} LOGIN`);
}

/**
 * Failure model: the app role cannot log in and its open connections are terminated, so the
 * server gets refused or closed connections. The role is always restored afterwards.
 */
async function withDatabaseDown<T>(body: () => Promise<T>): Promise<T> {
  await admin.unsafe(`ALTER ROLE ${appRole} NOLOGIN`);
  try {
    await admin`select pg_terminate_backend(pid) from pg_stat_activity where usename = ${appRole} and pid <> pg_backend_pid()`;
    return await body();
  } finally {
    await allowLogin();
  }
}

/** A request that must answer before the timeout. */
function timed(
  url: string,
  init: RequestInit,
): Promise<{ status: number; headers: Headers; text: string }> {
  return fetch(url, {
    ...init,
    signal: AbortSignal.timeout(REQUEST_TIMEOUT_MS),
  }).then(async (res) => ({
    status: res.status,
    headers: res.headers,
    text: await res.text(),
  }));
}

/** Waits until `/api/v1/health` answers 200 again, with no restart of the server. */
async function waitHealthy(): Promise<void> {
  const deadline = Date.now() + RECOVERY_TIMEOUT_MS;
  while (Date.now() < deadline) {
    const ok = await fetch(`${server.baseUrl}/api/v1/health`, {
      signal: AbortSignal.timeout(REQUEST_TIMEOUT_MS),
    })
      .then((r) => r.status === 200)
      .catch(() => false);
    if (ok) return;
    await sleep(300);
  }
  throw new Error("the server did not recover after the role could log in");
}

const envelopeSchema = z.object({
  defined: z.boolean(),
  code: z.string(),
  status: z.number(),
  message: z.string(),
});

/** OTLP/JSON request with one span. */
function otlp(spanId: string): unknown {
  return {
    resourceSpans: [
      {
        resource: { attributes: [] },
        scopeSpans: [
          {
            scope: { name: "it" },
            spans: [
              {
                traceId: "0af7651916cd43dd8448eb211c80319c",
                spanId,
                name: "faults",
                kind: 1,
                startTimeUnixNano: "1700000000000000000",
                endTimeUnixNano: "1700000001000000000",
                attributes: [],
              },
            ],
          },
        ],
      },
    ],
  };
}

beforeAll(async () => {
  admin = postgres(inject("adminUrl"));
  appRole = decodeURIComponent(new URL(inject("appUrl")).username);
  server = await startServer();
  world = await seedWorld(admin, server);
}, 300_000);

afterAll(async () => {
  // Safety net: never leave the shared database refusing the app role.
  await allowLogin().catch(() => undefined);
  server?.process.kill("SIGTERM");
  await admin.end();
});

async function ledgerRows(): Promise<number> {
  const [row] = await admin<
    { n: number }[]
  >`select count(*)::int as n from evidence_event where tenant_id = ${world.A.tenant.tenantId}`;
  return row?.n ?? 0;
}

describe("the app role cannot connect to the database while the server runs (catalogue README: Boot and faults)", () => {
  it("health answers 503 DEGRADED in the envelope while down and 200 again after, with no restart (contract: getHealth)", async () => {
    const res = await withDatabaseDown(() =>
      timed(`${server.baseUrl}/api/v1/health`, {}),
    );
    expect(res.status).toBe(503);
    const envelope = envelopeSchema.parse(JSON.parse(res.text));
    expect(envelope).toMatchObject({ status: 503, code: "DEGRADED" });
    await waitHealthy();
    const after = await fetch(`${server.baseUrl}/api/v1/health`);
    expect(after.status).toBe(200);
    expect(await after.json()).toMatchObject({ status: "ok", db: "ok" });
  }, 120_000);

  it("a Bearer mutation fails with a 5xx envelope, persists nothing, and works again after (R7)", async () => {
    const key = { bearer: world.A.serviceKeys.admin.secret };
    const before = await snapshotTenant(admin, world.A.tenant.tenantId);
    const name = `faults-${Date.now()}`;
    const res = await withDatabaseDown(() =>
      timed(`${server.baseUrl}/api/v1/projects`, {
        method: "POST",
        headers: {
          authorization: `Bearer ${key.bearer}`,
          "content-type": "application/json",
        },
        body: JSON.stringify({ name }),
      }),
    );
    expect(res.status).toBeGreaterThanOrEqual(500);
    expect(res.status).toBeLessThan(600);
    expect(envelopeSchema.parse(JSON.parse(res.text)).status).toBe(res.status);
    await waitHealthy();
    expect(await snapshotTenant(admin, world.A.tenant.tenantId)).toEqual(
      before,
    );
    expect(
      await admin`select id from project where tenant_id = ${world.A.tenant.tenantId} and name = ${name}`,
    ).toHaveLength(0);

    // The server serves again without a restart: the same request now succeeds and reads back.
    const retry = await api(server, key, "POST", "/api/v1/projects", { name });
    expect(retry.status).toBe(200);
    const created = z
      .object({ id: z.string(), name: z.string() })
      .parse(retry.body);
    expect(created.name).toBe(name);
    expect(
      await admin`select name from project where id = ${created.id}`,
    ).toEqual([{ name }]);
    const back = await api(
      server,
      key,
      "GET",
      `/api/v1/projects/${created.id}`,
    );
    expect(back.status).toBe(200);
  }, 120_000);

  it("a cookie read fails with a 5xx envelope while down and answers again after", async () => {
    const cookie = world.A.cookies.owner;
    const res = await withDatabaseDown(() =>
      timed(`${server.baseUrl}/api/v1/projects`, { headers: { cookie } }),
    );
    expect(res.status).toBeGreaterThanOrEqual(500);
    expect(res.status).toBeLessThan(600);
    expect(envelopeSchema.parse(JSON.parse(res.text)).status).toBe(res.status);
    await waitHealthy();
    const after = await api(server, { cookie }, "GET", "/api/v1/projects");
    expect(after.status).toBe(200);
  }, 120_000);

  it("ingest answers 503 with retry-after 5 and OTLP status code 14, writes no event, and ingests again after (ingest-ledger.md: 503 temporarily unavailable)", async () => {
    const before = await snapshotTenant(admin, world.A.tenant.tenantId);
    const rowsBefore = await ledgerRows();
    const res = await withDatabaseDown(() =>
      timed(`${server.baseUrl}/v1/traces`, {
        method: "POST",
        headers: {
          authorization: `Bearer ${world.A.ingestKey}`,
          "content-type": "application/json",
        },
        body: JSON.stringify(otlp("00f067aa0ba902b7")),
      }),
    );
    expect(res.status).toBe(503);
    expect(res.headers.get("retry-after")).toBe("5");
    expect(res.headers.get("content-type")).toContain("application/json");
    expect(JSON.parse(res.text)).toMatchObject({ code: 14 });
    await waitHealthy();
    expect(await ledgerRows()).toBe(rowsBefore);
    expect(await snapshotTenant(admin, world.A.tenant.tenantId)).toEqual(
      before,
    );

    // After the database is back the same request is accepted and appended to the chain.
    const retry = await postTraces(
      server,
      world.A.ingestKey,
      otlp("00f067aa0ba902b7"),
    );
    expect(retry.status).toBe(200);
    expect(await retry.json()).toEqual({ partialSuccess: {} });
    expect(await ledgerRows()).toBeGreaterThan(rowsBefore);
    const spans =
      await admin`select span_id from evidence_event where tenant_id = ${world.A.tenant.tenantId} and span_id = '00f067aa0ba902b7'`;
    expect(spans).toHaveLength(1);
  }, 120_000);
});
