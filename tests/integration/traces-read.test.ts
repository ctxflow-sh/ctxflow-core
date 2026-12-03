import postgres from "postgres";
import { afterAll, beforeAll, expect, inject, it } from "vitest";
import {
  getRaw,
  postTraces,
  startServer,
  type RunningServer,
} from "./harness.ts";
import {
  seedEnvironment,
  seedSession,
  seedTenant,
  type Tenant,
} from "./seed.ts";

let admin: postgres.Sql;
let server: RunningServer;
const trace = (n: number) => n.toString(16).padStart(32, "0");
const span = (n: number) => n.toString(16).padStart(16, "0");
type Span = {
  traceId: string;
  spanId: string;
  parentSpanId?: string;
  name: string;
  kind: number;
  startTimeUnixNano: string;
  endTimeUnixNano: string;
  status: { code: number };
  attributes?: { key: string; value: { stringValue: string } }[];
};
type Item = {
  traceRef: string;
  spanRef: string;
  traceId: string;
  spanId: string;
  name: string;
  kind: string;
  serviceName: string | null;
  scopeName: string | null;
  scopeVersion: string | null;
  durationMs: number | null;
  status: string;
  receivedAt: string;
  spanCount: number;
  errorCount: number;
  rootCount: number;
};
type Page = {
  items: Item[];
  nextCursor: string | null;
  indexing: { state: string };
  window: { from: string; to: string };
};
type Detail = {
  summary: Item;
  spans: Item[];
  truncated: boolean;
  missingParentCount: number;
  observation: string;
};
function makeSpan(t: number, s: number, overrides: Partial<Span> = {}): Span {
  return {
    traceId: trace(t),
    spanId: span(s),
    name: `unknown-${s}`,
    kind: 2,
    startTimeUnixNano: "1700000000000000000",
    endTimeUnixNano: "1700000001000000000",
    status: { code: 1 },
    ...overrides,
  };
}
async function upload(t: Tenant, spans: Span[], service = "checkout") {
  for (let i = 0; i < spans.length; i += 100) {
    const response = await postTraces(server, t.secret, {
      resourceSpans: [
        {
          resource: {
            attributes: [
              { key: "service.name", value: { stringValue: service } },
            ],
          },
          scopeSpans: [
            {
              scope: { name: "integration-scope", version: "1.2" },
              spans: spans.slice(i, i + 100),
            },
          ],
        },
      ],
    });
    expect(response.status).toBe(200);
  }
}
const base = (t: Tenant) => `/api/environments/${t.environmentId}`;
async function page(cookie: string, path: string): Promise<Page> {
  const response = await getRaw(server, cookie, path);
  expect(response.status).toBe(200);
  return (await response.json()) as Page;
}
async function setup(label: string) {
  const tenant = await seedTenant(admin, label);
  return { tenant, cookie: await seedSession(admin, tenant) };
}
beforeAll(async () => {
  admin = postgres(inject("adminUrl"));
  server = await startServer();
});
afterAll(async () => {
  server?.process.kill("SIGTERM");
  await admin.end();
});

it("projects unknown OTLP spans atomically and returns safe resource/scope metadata", async () => {
  const { tenant, cookie } = await setup("projection");
  await upload(tenant, [
    makeSpan(1, 1, {
      attributes: [
        {
          key: "input.value",
          value: { stringValue: "private-content-marker" },
        },
      ],
      status: { code: 2 },
    }),
  ]);
  const ledger =
    await admin`select seq from evidence_event where tenant_id = ${tenant.tenantId} and kind = 'span'`;
  expect(ledger).toHaveLength(1);
  const projected =
    await admin`select * from span_projection where tenant_id = ${tenant.tenantId}`;
  expect(projected).toHaveLength(1);
  expect(JSON.stringify(projected)).not.toContain("private-content-marker");
  const result = await page(cookie, `${base(tenant)}/spans`);
  expect(result.indexing.state).toBe("ready");
  expect(result.items).toHaveLength(1);
  expect(result.items[0]).toMatchObject({
    traceId: trace(1),
    spanId: span(1),
    name: "unknown-1",
    kind: "server",
    serviceName: "checkout",
    scopeName: "integration-scope",
    scopeVersion: "1.2",
    durationMs: 1000,
    status: "error",
  });
  expect(result.items[0]?.traceRef).toMatch(/^[A-Za-z0-9_-]{22}$/);
  expect(result.items[0]?.spanRef).toMatch(/^[A-Za-z0-9_-]{22}$/);
  expect(JSON.stringify(result)).not.toMatch(
    /private-content-marker|attributes|payload/i,
  );
});

it("filters and keyset-paginates spans and traces with a frozen received window", async () => {
  const { tenant, cookie } = await setup("filters");
  await upload(
    tenant,
    [
      makeSpan(10, 1, { name: "alpha", status: { code: 2 } }),
      makeSpan(10, 2, { name: "sibling" }),
    ],
    "cart",
  );
  await upload(
    tenant,
    [makeSpan(11, 3, { name: "beta", endTimeUnixNano: "1700000003000000000" })],
    "billing",
  );
  await upload(
    tenant,
    [
      makeSpan(12, 4, {
        name: "gamma",
        endTimeUnixNano: "1700000002000000000",
      }),
    ],
    "shipping",
  );
  const root = base(tenant);
  const first = await page(cookie, `${root}/spans?limit=1&sort=newest`);
  expect(first.items).toHaveLength(1);
  expect(first.nextCursor).toBeTruthy();
  const second = await page(
    cookie,
    `${root}/spans?limit=1&sort=newest&cursor=${encodeURIComponent(first.nextCursor!)}`,
  );
  expect(second.window).toEqual(first.window);
  expect(second.items[0]?.spanRef).not.toBe(first.items[0]?.spanRef);
  const oldest = await page(cookie, `${root}/spans?sort=oldest`);
  const newest = await page(cookie, `${root}/spans?sort=newest`);
  expect(oldest.items.map((x) => x.receivedAt)).toEqual(
    oldest.items.map((x) => x.receivedAt).sort(),
  );
  expect(newest.items.map((x) => x.receivedAt)).toEqual(
    newest.items
      .map((x) => x.receivedAt)
      .sort()
      .reverse(),
  );
  const duration = await page(cookie, `${root}/spans?sort=duration_desc`);
  expect(duration.items.map((x) => x.durationMs)).toEqual([
    3000, 2000, 1000, 1000,
  ]);
  for (const query of [
    `service=cart`,
    `status=error`,
    `q=alpha`,
    `traceId=${trace(10)}&spanId=${span(1)}`,
  ]) {
    const filtered = await page(cookie, `${root}/spans?${query}`);
    expect(filtered.items.some((x) => x.name === "alpha")).toBe(true);
    expect(
      filtered.items.every((x) =>
        query === "service=cart"
          ? x.serviceName === "cart"
          : x.name === "alpha",
      ),
    ).toBe(true);
  }
  const traces = await page(cookie, `${root}/traces?q=alpha`);
  expect(traces.items).toHaveLength(1);
  expect(traces.items[0]).toMatchObject({
    traceId: trace(10),
    spanCount: 2,
    errorCount: 1,
  });
  const traceFirst = await page(cookie, `${root}/traces?limit=1`);
  expect(traceFirst.nextCursor).toBeTruthy();
  const traceSecond = await page(
    cookie,
    `${root}/traces?limit=1&cursor=${encodeURIComponent(traceFirst.nextCursor!)}`,
  );
  expect(traceSecond.window).toEqual(traceFirst.window);
  expect(traceSecond.items[0]?.traceRef).not.toBe(
    traceFirst.items[0]?.traceRef,
  );
});

it("rejects malformed or mismatched explorer queries without database leakage", async () => {
  const { tenant, cookie } = await setup("invalid");
  const other = await seedEnvironment(admin, tenant, "other");
  await upload(tenant, [makeSpan(20, 1), makeSpan(21, 2)]);
  const first = await page(cookie, `${base(tenant)}/spans?limit=1`);
  const cursor = encodeURIComponent(first.nextCursor!);
  const invalid = [
    `${base(tenant)}/spans?traceId=xyz`,
    `${base(tenant)}/spans?spanId=xyz`,
    `${base(tenant)}/traces/not-a-ref`,
    `${base(tenant)}/spans?cursor=%%%`,
    `${base(other)}/spans?limit=1&cursor=${cursor}`,
    `${base(tenant)}/spans?limit=1&status=error&cursor=${cursor}`,
    `${base(tenant)}/spans?limit=1&sort=oldest&cursor=${cursor}`,
    `${base(tenant)}/spans?from=2025-02-02T00:00:00Z&to=2025-02-01T00:00:00Z`,
    `${base(tenant)}/traces?from=2025-01-01T00:00:00Z&to=2025-02-03T00:00:00Z`,
  ];
  for (const path of invalid) {
    const response = await getRaw(server, cookie, path);
    expect(response.status, path).toBe(400);
    expect(await response.text()).not.toMatch(
      /select\s|from\s+span_projection|postgres|parameters/i,
    );
  }
});

it("keeps the highest receipt sequence for duplicate and late spans", async () => {
  const { tenant, cookie } = await setup("duplicate");
  await upload(tenant, [makeSpan(30, 1, { name: "first" })]);
  await upload(tenant, [
    makeSpan(30, 1, {
      name: "latest",
      startTimeUnixNano: "1600000000000000000",
      endTimeUnixNano: "1600000002000000000",
    }),
  ]);
  const events = await admin<
    { seq: string; hash: string; prev_hash: string | null }[]
  >`select seq, hash, prev_hash from evidence_event where tenant_id = ${tenant.tenantId} order by seq`;
  expect(
    events.every((event, i) =>
      i === 0
        ? event.prev_hash === null
        : event.prev_hash === events[i - 1]?.hash,
    ),
  ).toBe(true);
  const rows = await admin<
    { seq: string; name: string }[]
  >`select seq, name from span_projection where tenant_id = ${tenant.tenantId}`;
  expect(rows).toHaveLength(1);
  expect(String(rows[0]?.seq)).toBe(String(events.at(-1)?.seq));
  expect(rows[0]?.name).toBe("latest");
  expect((await page(cookie, `${base(tenant)}/spans`)).items).toMatchObject([
    { name: "latest", durationMs: 2000 },
  ]);
});

it("returns observed trace detail for missing roots and bounds oversized trees", async () => {
  const { tenant, cookie } = await setup("detail");
  await upload(tenant, [
    makeSpan(40, 1, { parentSpanId: span(9999) }),
    makeSpan(40, 2),
    makeSpan(40, 3),
  ]);
  const small = await page(
    cookie,
    `${base(tenant)}/traces?traceId=${trace(40)}`,
  );
  const response = await getRaw(
    server,
    cookie,
    `${base(tenant)}/traces/${small.items[0]!.traceRef}`,
  );
  expect(response.status).toBe(200);
  const detail = (await response.json()) as Detail;
  expect(detail).toMatchObject({
    observation: "observed",
    truncated: false,
    missingParentCount: 1,
    summary: { traceId: trace(40), rootCount: 2 },
  });
  expect(detail.spans).toHaveLength(3);
  expect(detail.spans.every((s) => /^[A-Za-z0-9_-]{22}$/.test(s.spanRef))).toBe(
    true,
  );
  await upload(
    tenant,
    Array.from({ length: 1001 }, (_, i) => makeSpan(41, i + 1)),
  );
  const large = await page(
    cookie,
    `${base(tenant)}/traces?traceId=${trace(41)}`,
  );
  const path = `${base(tenant)}/traces/${large.items[0]!.traceRef}`;
  const largeResponse = await getRaw(server, cookie, path);
  expect(largeResponse.status).toBe(200);
  const body = (await largeResponse.json()) as Detail;
  expect(body).toMatchObject({ truncated: true, observation: "observed" });
  expect(body.spans).toHaveLength(1000);
  const repeated = await getRaw(server, cookie, path);
  expect(
    ((await repeated.json()) as Detail).spans.map((s) => s.spanRef),
  ).toEqual(body.spans.map((s) => s.spanRef));
  expect(
    (await getRaw(server, cookie, `${base(tenant)}/traces/${"a".repeat(22)}`))
      .status,
  ).toBe(404);
}, 120_000);

it("isolates tenants and catches up historical ledger in bounded cooldown batches", async () => {
  const a = await setup("history-a");
  const b = await setup("history-b");
  await upload(
    a.tenant,
    Array.from({ length: 1001 }, (_, i) => makeSpan(50, i + 1)),
  );
  await upload(b.tenant, [makeSpan(51, 1)]);
  const bPage = await page(b.cookie, `${base(b.tenant)}/traces`);
  const bRef = bPage.items[0]!.traceRef;
  await admin`delete from span_projection where tenant_id = ${a.tenant.tenantId} and project_id = ${a.tenant.projectId} and environment_id = ${a.tenant.environmentId}`;
  await admin`delete from span_projection_cursor where tenant_id = ${a.tenant.tenantId} and project_id = ${a.tenant.projectId} and environment_id = ${a.tenant.environmentId}`;
  // Hold a real cursor row lock: invalid requests must be rejected before attempting catch-up.
  await admin`insert into span_projection_cursor (tenant_id, project_id, environment_id) values (${a.tenant.tenantId}, ${a.tenant.projectId}, ${a.tenant.environmentId})`;
  let releaseLock!: () => void;
  let locked!: () => void;
  const lockHeld = new Promise<void>((resolve) => {
    locked = resolve;
  });
  const lockRelease = new Promise<void>((resolve) => {
    releaseLock = resolve;
  });
  const lockTransaction = admin.begin(async (tx) => {
    await tx`select last_seq from span_projection_cursor where tenant_id = ${a.tenant.tenantId} and project_id = ${a.tenant.projectId} and environment_id = ${a.tenant.environmentId} for update`;
    locked();
    await lockRelease;
  });
  const invalidPaths = [
    `${base(a.tenant)}/spans?traceId=invalid`,
    `${base(a.tenant)}/traces/not-a-ref`,
    `${base(a.tenant)}/spans?cursor=invalid`,
    `${base(a.tenant)}/traces?from=2025-02-02T00:00:00Z&to=2025-02-01T00:00:00Z`,
  ];
  const invalidStatuses: number[] = [];
  let anonymousStatus: number;
  try {
    await lockHeld;
    for (const path of invalidPaths) {
      invalidStatuses.push((await getRaw(server, a.cookie, path)).status);
    }
    anonymousStatus = (
      await fetch(`${server.baseUrl}${base(a.tenant)}/spans?traceId=invalid`)
    ).status;
  } finally {
    releaseLock();
    await lockTransaction;
  }
  const count = async () =>
    (
      await admin<
        { n: number }[]
      >`select count(*)::int as n from span_projection where tenant_id = ${a.tenant.tenantId}`
    )[0]!.n;
  const cursor = async () =>
    (
      await admin<{ last_seq: string; attempted_at: Date | null }[]>`
    select last_seq, attempted_at from span_projection_cursor where tenant_id = ${a.tenant.tenantId}
      and project_id = ${a.tenant.projectId} and environment_id = ${a.tenant.environmentId}`
    )[0]!;
  const missingPath = `${base(a.tenant)}/traces/${"a".repeat(22)}`;
  const missingFirst = await getRaw(server, a.cookie, missingPath);
  const afterMissing = await count();
  const firstCursor = await cursor();
  const missingAgain = await getRaw(server, a.cookie, missingPath);
  const afterRepeat = await count();
  const secondCursor = await cursor();
  expect(invalidStatuses).toEqual([400, 400, 400, 400]);
  expect(anonymousStatus).toBe(401);
  expect(missingFirst.status).toBe(404);
  expect(afterMissing).toBeGreaterThan(0);
  expect(afterMissing).toBeLessThanOrEqual(1000);
  expect(firstCursor.attempted_at).not.toBeNull();
  expect(missingAgain.status).toBe(404);
  expect(afterRepeat).toBe(afterMissing);
  expect(secondCursor).toEqual(firstCursor);
  const first = await page(a.cookie, `${base(a.tenant)}/spans`);
  expect(first.indexing.state).toBe("building");
  const n = await count();
  expect(n).toBeGreaterThan(0);
  expect(n).toBeLessThanOrEqual(1000);
  expect((await page(a.cookie, `${base(a.tenant)}/spans`)).indexing.state).toBe(
    "building",
  );
  expect(await count()).toBe(n);
  await admin`update span_projection_cursor set attempted_at = now() - interval '61 seconds' where tenant_id = ${a.tenant.tenantId} and project_id = ${a.tenant.projectId} and environment_id = ${a.tenant.environmentId}`;
  expect((await page(a.cookie, `${base(a.tenant)}/spans`)).indexing.state).toBe(
    "ready",
  );
  expect(await count()).toBe(1001);
  expect(
    (await getRaw(server, a.cookie, `${base(b.tenant)}/traces`)).status,
  ).toBe(404);
  expect(
    (await getRaw(server, a.cookie, `${base(a.tenant)}/traces/${bRef}`)).status,
  ).toBe(404);
  expect((await fetch(`${server.baseUrl}${base(a.tenant)}/spans`)).status).toBe(
    401,
  );
}, 120_000);
