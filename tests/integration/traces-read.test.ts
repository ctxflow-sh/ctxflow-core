import { execFile } from "node:child_process";
import { promisify } from "node:util";
import postgres from "postgres";
import { goBinaryPath } from "../support/server.ts";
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

const run = promisify(execFile);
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
async function upload(
  t: Tenant,
  spans: Span[],
  service: string | null = "checkout",
) {
  for (let i = 0; i < spans.length; i += 100) {
    const response = await postTraces(server, t.secret, {
      resourceSpans: [
        {
          resource: {
            attributes:
              service === null
                ? []
                : [{ key: "service.name", value: { stringValue: service } }],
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
const base = (t: Tenant) => `/api/v1/environments/${t.environmentId}`;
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

it("stores unknown OTLP spans atomically and returns safe resource/scope metadata", async () => {
  const { tenant, cookie } = await setup("unknown-spans");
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
    await admin`select * from span where tenant_id = ${tenant.tenantId}`;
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

it("filters every supported field on spans and traces and preserves full trace summaries", async () => {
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
  // A has cart/OK and billing/error; B has cart/error plus a sibling.
  await upload(tenant, [makeSpan(101, 11, { name: "cart-ok" })], "cart");
  await upload(
    tenant,
    [makeSpan(101, 12, { name: "billing-error", status: { code: 2 } })],
    "billing",
  );
  await upload(
    tenant,
    [
      makeSpan(102, 13, { name: "percent%_span", status: { code: 2 } }),
      makeSpan(102, 14, { name: "other-sibling", status: { code: 0 } }),
    ],
    "cart",
  );
  await upload(tenant, [makeSpan(103, 15, { name: "percentXXspan" })], "decoy");
  const expectedMatches = (
    endpoint: string,
    spanIds: number[],
    traceIds: number[],
  ) =>
    endpoint === "spans"
      ? spanIds.map(span).sort()
      : traceIds.map(trace).sort();
  for (const endpoint of ["spans", "traces"]) {
    const ids = async (query: string) =>
      (await page(cookie, `${root}/${endpoint}?${query}`)).items
        .map((item) => (endpoint === "spans" ? item.spanId : item.traceId))
        .sort();
    expect(await ids("service=cart")).toEqual(
      expectedMatches(endpoint, [1, 2, 11, 13, 14], [10, 101, 102]),
    );
    for (const [status, spanIds, traceIds] of [
      ["unset", [14], [102]],
      ["ok", [2, 3, 4, 11, 15], [10, 11, 12, 101, 103]],
      ["error", [1, 12, 13], [10, 101, 102]],
    ] as const) {
      expect(await ids(`status=${status}`)).toEqual(
        expectedMatches(endpoint, [...spanIds], [...traceIds]),
      );
    }
    expect(await ids(`traceId=${trace(101)}`)).toEqual(
      expectedMatches(endpoint, [11, 12], [101]),
    );
    for (const term of ["%", "_", "%_"]) {
      expect(await ids(`q=${encodeURIComponent(term)}`)).toEqual(
        expectedMatches(endpoint, [13], [102]),
      );
    }
  }
  const directSpan = await page(cookie, `${root}/spans?spanId=${span(13)}`);
  expect(directSpan.items.map((item) => item.spanId)).toEqual([span(13)]);
  const persisted = await admin<
    { trace_id: string; received_at: Date }[]
  >`select trace_id, received_at from span where tenant_id=${tenant.tenantId} and span_id=${span(13)}`;
  expect(persisted).toHaveLength(1);
  const instant = persisted[0]!.received_at.toISOString();
  const next = new Date(persisted[0]!.received_at.getTime() + 1).toISOString();
  const previous = new Date(
    persisted[0]!.received_at.getTime() - 1,
  ).toISOString();
  for (const endpoint of ["spans", "traces"]) {
    const request = async (query: string) =>
      page(cookie, `${root}/${endpoint}?${query}`);
    for (const [q, id] of [
      ["percent%_span", trace(102)],
      [trace(102), trace(102)],
      [span(13), trace(102)],
    ]) {
      const result = await request(`q=${encodeURIComponent(q!)}`);
      expect(result.items.map((item) => item.traceId)).toContain(id);
      if (endpoint === "traces")
        expect(result.items.find((item) => item.traceId === id)).toMatchObject({
          spanCount: 2,
          errorCount: 1,
        });
    }
    expect(
      (await request(`q=${encodeURIComponent("%_")}`)).items.every(
        (item) => item.traceId === trace(102),
      ),
    ).toBe(true);
    for (const status of ["unset", "ok", "error"]) {
      const result = await request(`status=${status}&traceId=${trace(102)}`);
      expect(result.items.length).toBe(status === "ok" ? 0 : 1);
      if (endpoint === "traces" && result.items.length)
        expect(result.items[0]).toMatchObject({ spanCount: 2, errorCount: 1 });
    }
    expect(
      (await request(`service=cart&status=error&traceId=${trace(101)}`)).items,
    ).toHaveLength(0);
    const match = await request(
      `service=cart&status=error&traceId=${trace(102)}`,
    );
    expect(match.items).toHaveLength(1);
    if (endpoint === "traces")
      expect(match.items[0]).toMatchObject({ spanCount: 2, errorCount: 1 });
    const inclusive = await request(
      `from=${encodeURIComponent(instant)}&to=${encodeURIComponent(next)}&traceId=${trace(102)}`,
    );
    expect(inclusive.items.length).toBeGreaterThan(0);
    const exclusive = await request(
      `from=${encodeURIComponent(previous)}&to=${encodeURIComponent(instant)}&traceId=${trace(102)}`,
    );
    expect(exclusive.items).toHaveLength(0);
  }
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
    `${base(tenant)}/traces?from=2024-01-01T00:00:00Z&to=2025-02-03T00:00:00Z`,
  ];
  for (const path of invalid) {
    const response = await getRaw(server, cookie, path);
    expect(response.status, path).toBe(400);
    expect(await response.text()).not.toMatch(
      /select\s|from\s+span|postgres|parameters/i,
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
  >`select seq, name from span where tenant_id = ${tenant.tenantId} and not exists (select 1 from span later where later.tenant_id = span.tenant_id and later.project_id = span.project_id and later.environment_id = span.environment_id and later.trace_id = span.trace_id and later.span_id = span.span_id and later.seq > span.seq)`;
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

it("isolates tenants, reads write no span rows, rejects invalid reads without waiting for a rebuild, and rebuilds the span rows in bounded batches", async () => {
  const a = await setup("history-a");
  const b = await setup("history-b");
  await upload(
    a.tenant,
    Array.from({ length: 1001 }, (_, i) => makeSpan(50, i + 1)),
  );
  await upload(b.tenant, [makeSpan(51, 1)]);
  const bPage = await page(b.cookie, `${base(b.tenant)}/traces`);
  const bRef = bPage.items[0]!.traceRef;
  await admin`delete from span where tenant_id = ${a.tenant.tenantId} and project_id = ${a.tenant.projectId} and environment_id = ${a.tenant.environmentId}`;
  await admin`delete from span_rebuild_cursor where tenant_id = ${a.tenant.tenantId} and project_id = ${a.tenant.projectId} and environment_id = ${a.tenant.environmentId}`;
  // Hold a real cursor row lock: invalid requests must be rejected without waiting for it.
  await admin`insert into span_rebuild_cursor (tenant_id, project_id, environment_id) values (${a.tenant.tenantId}, ${a.tenant.projectId}, ${a.tenant.environmentId})`;
  let releaseLock!: () => void;
  let locked!: () => void;
  const lockHeld = new Promise<void>((resolve) => {
    locked = resolve;
  });
  const lockRelease = new Promise<void>((resolve) => {
    releaseLock = resolve;
  });
  const lockTransaction = admin.begin(async (tx) => {
    await tx`select last_seq from span_rebuild_cursor where tenant_id = ${a.tenant.tenantId} and project_id = ${a.tenant.projectId} and environment_id = ${a.tenant.environmentId} for update`;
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
      >`select count(*)::int as n from span where tenant_id = ${a.tenant.tenantId}`
    )[0]!.n;
  const cursor = async () =>
    (
      await admin<{ last_seq: string }[]>`
    select last_seq from span_rebuild_cursor where tenant_id = ${a.tenant.tenantId}
      and project_id = ${a.tenant.projectId} and environment_id = ${a.tenant.environmentId}`
    )[0]!;
  const missingPath = `${base(a.tenant)}/traces/${"a".repeat(22)}`;
  const missingFirst = await getRaw(server, a.cookie, missingPath);
  const afterMissing = await count();
  const firstCursor = await cursor();
  const missingAgain = await getRaw(server, a.cookie, missingPath);
  const secondCursor = await cursor();
  expect(invalidStatuses).toEqual([400, 400, 400, 400]);
  expect(anonymousStatus).toBe(401);
  expect(missingFirst.status).toBe(404);
  expect(missingAgain.status).toBe(404);
  // Reads never project: nothing was written.
  expect(afterMissing).toBe(0);
  expect(await count()).toBe(0);
  expect(secondCursor).toEqual(firstCursor);
  const first = await page(a.cookie, `${base(a.tenant)}/spans`);
  expect(first.indexing.state).toBe("building");
  expect(first.items).toEqual([]);
  expect(await count()).toBe(0);
  // The rebuild is the command itself, as the app role (row-level security applies).
  await run(
    goBinaryPath(),
    [
      "span",
      "rebuild",
      "--environment",
      a.tenant.environmentId,
      "--batch-size",
      "400",
    ],
    {
      env: { ...process.env, CTXFLOW_DATABASE_URL: inject("appUrl") },
    },
  );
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

it("drops the projection tag when an append finds another tag, so the rebuild projects the chain again", async () => {
  const { tenant } = await setup("tag-guard");
  const chain = {
    tenant: tenant.tenantId,
    project: tenant.projectId,
    environment: tenant.environmentId,
  };
  const tagOf = async () =>
    (
      await admin<
        { tag: string | null }[]
      >`select projection_tag as tag from span_rebuild_cursor where tenant_id = ${chain.tenant} and project_id = ${chain.project} and environment_id = ${chain.environment}`
    )[0]!.tag;
  const listed = async (tag: string) =>
    (
      await admin<
        { environment_id: string }[]
      >`select environment_id from ctxflow_span_rebuild_chains(${tag}, false, ${chain.project}, ${chain.environment}, 10)`
    ).length;
  await upload(tenant, [makeSpan(60, 1)]);
  // A chain that starts here carries the tag of the running server.
  const current = (await tagOf())!;
  expect(current).toMatch(/^span-projection@/);
  // Same tag: the append writes no tag and the chain stays unlisted.
  await upload(tenant, [makeSpan(60, 2)]);
  expect(await tagOf()).toBe(current);
  expect(await listed(current)).toBe(0);
  // Another tag (a server of another version marked the chain): the append drops it.
  await admin`update span_rebuild_cursor set projection_tag = 'span-projection@other' where tenant_id = ${chain.tenant} and project_id = ${chain.project} and environment_id = ${chain.environment}`;
  await upload(tenant, [makeSpan(60, 3)]);
  expect(await tagOf()).toBeNull();
  expect(await listed(current)).toBe(1);
  await run(
    goBinaryPath(),
    ["span", "rebuild", "--environment", chain.environment],
    {
      env: { ...process.env, CTXFLOW_DATABASE_URL: inject("appUrl") },
    },
  );
  expect(await tagOf()).toBe(current);
  expect(await listed(current)).toBe(0);
}, 120_000);

it("rebuilds the chains of another projection tag at server start, without the command, and reports them to the instance admin", async () => {
  const { tenant } = await setup("auto-rebuild");
  const email = `it-${tenant.tenantId}@example.test`;
  const cookie = await seedSession(admin, tenant, undefined, "owner", email);
  const tagOf = async () =>
    (
      await admin<
        { tag: string | null }[]
      >`select projection_tag as tag from span_rebuild_cursor where tenant_id = ${tenant.tenantId} and project_id = ${tenant.projectId} and environment_id = ${tenant.environmentId}`
    )[0]!.tag;
  await upload(tenant, [makeSpan(70, 1)]);
  const current = (await tagOf())!;
  await admin`update span_rebuild_cursor set projection_tag = 'span-projection@other' where tenant_id = ${tenant.tenantId} and project_id = ${tenant.projectId} and environment_id = ${tenant.environmentId}`;
  const pending = async (srv: RunningServer) =>
    (await (await getRaw(srv, cookie, "/api/v1/rebuild")).json()) as {
      pending: number;
      capped: boolean;
    };
  // `manual` mode (the default): nothing runs, and the field counts the chain.
  const manual = await startServer({ CTXFLOW_INSTANCE_ADMINS: email });
  let auto: RunningServer | undefined;
  try {
    expect((await pending(manual)).pending).toBeGreaterThan(0);
    expect(await tagOf()).toBe("span-projection@other");
    // `schema-manual`: the server brings the chain to the current tag by itself.
    auto = await startServer({
      CTXFLOW_INSTANCE_ADMINS: email,
      CTXFLOW_UPGRADE_MODE: "schema-manual",
    });
    const deadline = Date.now() + 60_000;
    while ((await pending(manual)).pending > 0 && Date.now() < deadline)
      await new Promise((r) => setTimeout(r, 250));
    const last = await pending(manual);
    expect(
      last,
      `pending chains after 60 s: ${last.pending}; own chain tag is ${(await tagOf()) === current ? "current" : "not current"}`,
    ).toEqual({ pending: 0, capped: false });
    expect(await tagOf()).toBe(current);
  } finally {
    manual.process.kill("SIGTERM");
    auto?.process.kill("SIGTERM");
  }
}, 180_000);

it("globally sorts every supported span and trace column before keyset pagination", async () => {
  const { tenant, cookie } = await setup("sorting");
  const fixtures = [
    {
      t: 201,
      s: 21,
      name: "Alpha",
      service: "Zulu",
      status: 2,
      duration: 1000,
    },
    {
      t: 202,
      s: 22,
      name: "alpha",
      service: "beta",
      status: 1,
      duration: 1000,
    },
    {
      t: 203,
      s: 23,
      name: `B${"x".repeat(2100)}`,
      service: `Long${"s".repeat(2100)}`,
      status: 0,
      duration: 3000,
    },
    { t: 204, s: 24, name: "zeta", service: null, status: 2, duration: null },
    {
      t: 205,
      s: 25,
      name: "Gamma",
      service: "beta",
      status: 1,
      duration: 2000,
    },
  ];
  for (const f of fixtures)
    await upload(
      tenant,
      [
        makeSpan(f.t, f.s, {
          name: f.name,
          status: { code: f.status },
          endTimeUnixNano:
            f.duration === null
              ? "0"
              : String(1700000000000000000n + BigInt(f.duration) * 1000000n),
        }),
      ],
      f.service,
    );
  await upload(
    tenant,
    [makeSpan(201, 26, { name: "omega", status: { code: 2 } })],
    "Zulu",
  );
  await upload(
    tenant,
    [makeSpan(201, 27, { name: "Aardvark", status: { code: 1 } })],
    "Aardvark service",
  );
  const tied = [
    { t: 206, s: 28, name: "Tie", service: "tie", status: 1, duration: 1000 },
    { t: 207, s: 29, name: "tie", service: "tie", status: 1, duration: 1000 },
  ];
  await upload(
    tenant,
    tied.map((f) => makeSpan(f.t, f.s, { name: f.name })),
    "tie",
  );
  const allFixtures = [...fixtures, ...tied];
  const rows = await admin<
    {
      trace_id: string;
      span_id: string;
      trace_ref: string;
      span_ref: string;
      received_at: Date;
    }[]
  >`select trace_id, span_id, trace_ref, span_ref, received_at from span where tenant_id=${tenant.tenantId}`;
  expect(rows).toHaveLength(9);
  const tieRows = rows.filter((row) =>
    [span(28), span(29)].includes(row.span_id),
  );
  expect(tieRows).toHaveLength(2);
  expect(tieRows[0]!.received_at.getTime()).toBe(
    tieRows[1]!.received_at.getTime(),
  );
  const representatives = await page(
    cookie,
    `${base(tenant)}/traces?traceId=${trace(201)}`,
  );
  expect(representatives.items[0]).toMatchObject({
    spanCount: 3,
    errorCount: 2,
    spanNames: ["Aardvark", "Alpha", "omega"],
    serviceNames: ["Aardvark service", "Zulu"],
  });
  const fById = new Map(
    [
      ...allFixtures,
      {
        t: 201,
        s: 27,
        name: "Aardvark",
        service: "Aardvark service",
        status: 1,
        duration: 1000,
      },
    ].map((f) => [span(f.s), f]),
  );
  const spanData = rows.map((row) => {
    const f = fById.get(row.span_id) ?? {
      t: 201,
      s: 26,
      name: "omega",
      service: "Zulu",
      status: 2,
      duration: 1000,
    };
    return {
      ref: row.span_ref,
      name: f.name,
      service: f.service,
      status: ["unset", "ok", "error"][f.status]!,
      duration: f.duration,
      received: row.received_at.getTime(),
      spans: 1,
      errors: f.status === 2 ? 1 : 0,
    };
  });
  const traceData = allFixtures.map((f) => {
    const members = rows.filter((row) => row.trace_id === trace(f.t));
    return {
      ref: members[0]!.trace_ref,
      name: f.t === 201 ? "Aardvark" : f.name,
      service: f.t === 201 ? "Aardvark service" : f.service,
      status: "",
      duration: f.duration,
      received: Math.max(...members.map((r) => r.received_at.getTime())),
      spans: members.length,
      errors: f.t === 201 ? 2 : f.status === 2 ? members.length : 0,
    };
  });
  const orderings = [
    ["newest", "received", -1],
    ["oldest", "received", 1],
    ["duration_desc", "duration", -1],
    ["duration_asc", "duration", 1],
    ["name_asc", "name", 1],
    ["name_desc", "name", -1],
    ["service_asc", "service", 1],
    ["service_desc", "service", -1],
  ] as const;
  const compareText = (a: string, b: string) => (a < b ? -1 : a > b ? 1 : 0);
  for (const endpoint of ["spans", "traces"] as const) {
    const data = endpoint === "spans" ? spanData : traceData;
    const orderedRefs =
      endpoint === "spans"
        ? await admin<
            { ref: string }[]
          >`select span_ref as ref from span where tenant_id=${tenant.tenantId} order by span_ref`
        : await admin<
            { ref: string }[]
          >`select distinct trace_ref as ref from span where tenant_id=${tenant.tenantId} order by ref`;
    const refRank = new Map(orderedRefs.map((row, i) => [row.ref, i]));
    const compareRef = (a: string, b: string) =>
      refRank.get(a)! - refRank.get(b)!;
    const options =
      endpoint === "spans"
        ? [
            ...orderings,
            ["status_asc", "status", 1] as const,
            ["status_desc", "status", -1] as const,
          ]
        : [
            ...orderings,
            ["spans_asc", "spans", 1] as const,
            ["spans_desc", "spans", -1] as const,
            ["errors_asc", "errors", 1] as const,
            ["errors_desc", "errors", -1] as const,
          ];
    for (const [sort, field, direction] of options) {
      const expected = [...data]
        .sort((a, b) => {
          const av = a[field];
          const bv = b[field];
          if (av === null || bv === null)
            return av === bv ? compareRef(a.ref, b.ref) : av === null ? 1 : -1;
          const cmp =
            typeof av === "string" && typeof bv === "string"
              ? compareText(av.toLowerCase(), bv.toLowerCase())
              : Number(av) - Number(bv);
          return cmp === 0 ? compareRef(a.ref, b.ref) : direction * cmp;
        })
        .map((row) => row.ref);
      let cursor: string | null = null;
      const refs: string[] = [];
      do {
        const result: Page = await page(
          cookie,
          `${base(tenant)}/${endpoint}?sort=${sort}&limit=2${cursor ? `&cursor=${encodeURIComponent(cursor)}` : ""}`,
        );
        refs.push(
          ...result.items.map((row) =>
            endpoint === "spans" ? row.spanRef : row.traceRef,
          ),
        );
        cursor = result.nextCursor;
        expect(refs.length).toBeLessThanOrEqual(expected.length);
      } while (cursor);
      expect(refs, `${endpoint} ${sort}`).toEqual(expected);
      expect(new Set(refs).size).toBe(expected.length);
    }
  }
}, 120_000);

it("emits bounded v2 cursors and rejects invalid, stale or cross-endpoint sort anchors before maintenance", async () => {
  const { tenant, cookie } = await setup("cursor-v2");
  const longName = `LongName${"n".repeat(2200)}`;
  const longService = `LongService${"s".repeat(2200)}`;
  await upload(tenant, [makeSpan(301, 31, { name: longName })], longService);
  await upload(
    tenant,
    [makeSpan(302, 32, { name: `${longName}z` })],
    `${longService}z`,
  );
  const persisted = await admin<
    { received_at: Date }[]
  >`select received_at from span where tenant_id=${tenant.tenantId} order by received_at`;
  expect(persisted).toHaveLength(2);
  const from = new Date(
    persisted[0]!.received_at.getTime() - 1000,
  ).toISOString();
  const to = new Date(
    persisted.at(-1)!.received_at.getTime() + 1000,
  ).toISOString();
  const encode = (value: object) =>
    Buffer.from(JSON.stringify(value)).toString("base64url");
  const decode = (value: string) =>
    JSON.parse(Buffer.from(value, "base64url").toString("utf8")) as Record<
      string,
      unknown
    >;
  for (const endpoint of ["spans", "traces"] as const) {
    for (const sort of ["newest", "oldest", "duration_desc"]) {
      const path = `${base(tenant)}/${endpoint}?sort=${sort}&limit=1&from=${encodeURIComponent(from)}&to=${encodeURIComponent(to)}`;
      const first = await page(cookie, path);
      expect(first.nextCursor).toBeTruthy();
      const last = first.items[0]!;
      const old = encode({
        v: 1,
        environmentId: tenant.environmentId,
        type: endpoint === "spans" ? "span" : "trace",
        window: { from, to },
        filters: JSON.stringify({ sort }),
        sort,
        value:
          sort === "duration_desc"
            ? last.durationMs
            : endpoint === "spans"
              ? last.receivedAt
              : (last as Item & { lastReceivedAt: string }).lastReceivedAt,
        ref: endpoint === "spans" ? last.spanRef : last.traceRef,
      });
      // A version 1 cursor is no longer read: it gets the invalid-cursor error.
      const legacy = await getRaw(
        server,
        cookie,
        `${path}&cursor=${encodeURIComponent(old)}`,
      );
      expect(legacy.status).toBe(400);
      expect(await legacy.json()).toMatchObject({ code: "VALIDATION" });
    }
    for (const sort of ["name_asc", "service_asc"]) {
      const q = "Long";
      const path = `${base(tenant)}/${endpoint}?sort=${sort}&q=${q}&limit=1&from=${encodeURIComponent(from)}&to=${encodeURIComponent(to)}`;
      const first = await page(cookie, path);
      expect(first.nextCursor).toBeTruthy();
      expect(first.nextCursor!.length).toBeLessThanOrEqual(2000);
      const decoded = decode(first.nextCursor!);
      expect(decoded.v).toBe(2);
      expect(JSON.stringify(decoded)).not.toContain(longName);
      expect(JSON.stringify(decoded)).not.toContain(longService);
      expect(JSON.stringify(decoded)).not.toContain(q);
      expect(
        (
          await page(
            cookie,
            `${path}&cursor=${encodeURIComponent(first.nextCursor!)}`,
          )
        ).items,
      ).toHaveLength(1);
      for (const malformed of [
        { ...decoded, v: 3 },
        { ...decoded, type: endpoint === "spans" ? "trace" : "span" },
        { ...decoded, key: { kind: "number", value: "NaN" } },
      ])
        expect(
          (
            await getRaw(
              server,
              cookie,
              `${path}&cursor=${encodeURIComponent(encode(malformed))}`,
            )
          ).status,
        ).toBe(400);
      expect(
        (
          await getRaw(
            server,
            cookie,
            `${path.replace(`sort=${sort}`, "sort=name_desc")}&cursor=${encodeURIComponent(first.nextCursor!)}`,
          )
        ).status,
      ).toBe(400);
      expect(
        (
          await getRaw(
            server,
            cookie,
            `${path.replace("q=Long", "q=other")}&cursor=${encodeURIComponent(first.nextCursor!)}`,
          )
        ).status,
      ).toBe(400);
    }
    const wrongSort = endpoint === "spans" ? "spans_asc" : "status_asc";
    expect(
      (
        await getRaw(
          server,
          cookie,
          `${base(tenant)}/${endpoint}?sort=${wrongSort}`,
        )
      ).status,
    ).toBe(400);
  }
  const path = `${base(tenant)}/spans?sort=name_asc&limit=1`;
  const first = await page(cookie, path);
  const anchor = first.items[0]!;
  await admin`update span_rebuild_cursor set last_seq=0 where tenant_id=${tenant.tenantId} and project_id=${tenant.projectId} and environment_id=${tenant.environmentId}`;
  const before =
    await admin`select last_seq from span_rebuild_cursor where tenant_id=${tenant.tenantId}`;
  await admin`delete from span where tenant_id=${tenant.tenantId} and trace_ref=${anchor.traceRef} and span_ref=${anchor.spanRef}`;
  expect(
    (
      await getRaw(
        server,
        cookie,
        `${path}&cursor=${encodeURIComponent(first.nextCursor!)}`,
      )
    ).status,
  ).toBe(400);
  const after =
    await admin`select last_seq from span_rebuild_cursor where tenant_id=${tenant.tenantId}`;
  expect(after).toEqual(before);
  for (const endpoint of ["spans", "traces"] as const) {
    for (const sort of ["name_asc", "service_asc"] as const) {
      for (const mutation of ["missing", "changed"] as const) {
        const scoped = await setup(`stale-${endpoint}-${sort}-${mutation}`);
        await upload(
          scoped.tenant,
          [makeSpan(401, 41, { name: "a-first" })],
          "a-service",
        );
        await upload(
          scoped.tenant,
          [makeSpan(402, 42, { name: "z-second" })],
          "z-service",
        );
        // Sorts by name and service accept a window of at most one day (`sort_window_too_long`).
        // One clock read: two reads can be 1 ms apart and make the window 1 day + 1 ms.
        const now = Date.now();
        const windowFrom = new Date(now - 43_200_000).toISOString();
        const windowTo = new Date(now + 43_200_000).toISOString();
        const requestPath = `${base(scoped.tenant)}/${endpoint}?sort=${sort}&limit=1&from=${encodeURIComponent(windowFrom)}&to=${encodeURIComponent(windowTo)}`;
        const issued = await page(scoped.cookie, requestPath);
        expect(issued.nextCursor).toBeTruthy();
        const issuedAnchor = issued.items[0]!;
        expect(issuedAnchor.traceId).toBe(trace(401));
        if (mutation === "missing") {
          await admin`delete from span where tenant_id=${scoped.tenant.tenantId} and project_id=${scoped.tenant.projectId} and environment_id=${scoped.tenant.environmentId} and trace_ref=${issuedAnchor.traceRef}`;
        } else {
          const original = await admin<
            { name: string; service_name: string }[]
          >`select name, service_name from span where tenant_id=${scoped.tenant.tenantId} and project_id=${scoped.tenant.projectId} and environment_id=${scoped.tenant.environmentId} and trace_ref=${issuedAnchor.traceRef} and received_at >= ${windowFrom}::timestamptz and received_at < ${windowTo}::timestamptz`;
          expect(original).toMatchObject([
            { name: "a-first", service_name: "a-service" },
          ]);
          await upload(
            scoped.tenant,
            [makeSpan(401, 41, { name: "zz-changed" })],
            "zz-service",
          );
          const changed = await admin<
            { name: string; service_name: string }[]
          >`select name, service_name from span where tenant_id=${scoped.tenant.tenantId} and project_id=${scoped.tenant.projectId} and environment_id=${scoped.tenant.environmentId} and trace_ref=${issuedAnchor.traceRef} and received_at >= ${windowFrom}::timestamptz and received_at < ${windowTo}::timestamptz and not exists (select 1 from span later where later.tenant_id = span.tenant_id and later.project_id = span.project_id and later.environment_id = span.environment_id and later.trace_id = span.trace_id and later.span_id = span.span_id and later.seq > span.seq)`;
          expect(changed).toMatchObject([
            { name: "zz-changed", service_name: "zz-service" },
          ]);
          expect(
            changed[0]![sort === "name_asc" ? "name" : "service_name"],
          ).not.toBe(
            original[0]![sort === "name_asc" ? "name" : "service_name"],
          );
        }
        await admin`update span_rebuild_cursor set last_seq=0 where tenant_id=${scoped.tenant.tenantId} and project_id=${scoped.tenant.projectId} and environment_id=${scoped.tenant.environmentId}`;
        const snapshot =
          await admin`select last_seq from span_rebuild_cursor where tenant_id=${scoped.tenant.tenantId} and project_id=${scoped.tenant.projectId} and environment_id=${scoped.tenant.environmentId}`;
        expect(
          (
            await getRaw(
              server,
              scoped.cookie,
              `${requestPath}&cursor=${encodeURIComponent(issued.nextCursor!)}`,
            )
          ).status,
          `${endpoint} ${sort} ${mutation}`,
        ).toBe(400);
        const unchanged =
          await admin`select last_seq from span_rebuild_cursor where tenant_id=${scoped.tenant.tenantId} and project_id=${scoped.tenant.projectId} and environment_id=${scoped.tenant.environmentId}`;
        expect(unchanged, `${endpoint} ${sort} ${mutation}`).toEqual(snapshot);
      }
    }
  }
}, 120_000);
