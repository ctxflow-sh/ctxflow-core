import postgres from "postgres";
import { afterAll, beforeAll, describe, expect, inject, it } from "vitest";
import {
  getJson,
  ingestFixture,
  postTraces,
  startServer,
  type RunningServer,
} from "./harness.ts";
import { pipelineBody, requestBody, stepSpan } from "./pipeline-spans.ts";
import {
  seedEnvironment,
  seedSession,
  seedTenant,
  type Tenant,
} from "./seed.ts";

let admin: postgres.Sql;
let app: postgres.Sql;
let a: Tenant;
let b: Tenant;

/** Settings the app puts on a transaction: `withTenant(ctx)` with or without a project. */
interface Context {
  name: string;
  tenant: (a: Tenant, b: Tenant) => string;
  project?: (a: Tenant, b: Tenant) => string;
  /** What org A may see in this context. */
  sees: { own: boolean };
}

const contexts: Context[] = [
  {
    name: "tenant A and project A",
    tenant: (a) => a.tenantId,
    project: (a) => a.projectId,
    sees: { own: true },
  },
  {
    name: "tenant A only (no project)",
    tenant: (a) => a.tenantId,
    sees: { own: true },
  },
  {
    name: "tenant A and project B",
    tenant: (a) => a.tenantId,
    project: (_a, b) => b.projectId,
    sees: { own: false },
  },
];

/** Runs `fn` as `ctxflow_app` in a transaction with the same settings as `withTenant`. */
async function inContext<T>(
  ctx: Context,
  fn: (tx: postgres.TransactionSql) => Promise<T>,
): Promise<T> {
  const result = await app.begin(async (tx) => {
    await tx`select set_config('app.tenant_id', ${ctx.tenant(a, b)}, true)`;
    if (ctx.project !== undefined) {
      await tx`select set_config('app.project_id', ${ctx.project(a, b)}, true)`;
    }
    return fn(tx);
  });
  return result as T;
}

function ledgerRow(t: Tenant, seq: number) {
  return {
    tenant_id: t.tenantId,
    project_id: t.projectId,
    environment_id: t.environmentId,
    seq,
    kind: "span",
    content_hash: `c${seq}`,
    payload: "{}",
    hash: `h${seq}`,
  };
}

beforeAll(async () => {
  admin = postgres(inject("adminUrl"));
  app = postgres(inject("appUrl"));
  a = await seedTenant(admin, "a");
  b = await seedTenant(admin, "b");
  for (const t of [a, b]) {
    await admin`insert into evidence_event ${admin(ledgerRow(t, 1))}`;
  }
});

afterAll(async () => {
  await app.end();
  await admin.end();
});

describe.each(contexts)("RLS with the context of org A: $name", (ctx) => {
  it("does not read rows of org B", async () => {
    const { projects, keys } = await inContext(ctx, async (tx) => ({
      projects: await tx`select id from project`,
      keys: await tx`select id from api_key`,
    }));
    expect(projects.map((r) => r.id)).toEqual(
      ctx.sees.own ? [a.projectId] : [],
    );
    expect(keys.map((r) => r.id)).toEqual(ctx.sees.own ? [a.keyId] : []);

    const direct = await inContext(ctx, async (tx) => ({
      project: await tx`select id from project where id = ${b.projectId}`,
      key: await tx`select id from api_key where id = ${b.keyId}`,
      event:
        await tx`select id from evidence_event where tenant_id = ${b.tenantId}`,
    }));
    expect(direct.project).toHaveLength(0);
    expect(direct.key).toHaveLength(0);
    expect(direct.event).toHaveLength(0);
  });

  it("reads only the ledger of its own tenant and project", async () => {
    const events = await inContext(
      ctx,
      (tx) => tx`select tenant_id from evidence_event`,
    );
    // The ledger policy needs tenant AND project: a tenant-only context sees nothing.
    expect(events.map((r) => r.tenant_id)).toEqual(
      ctx.sees.own && ctx.project !== undefined ? [a.tenantId] : [],
    );
  });

  it("cannot update or delete rows of org B", async () => {
    const counts = await inContext(ctx, async (tx) => ({
      updateProject:
        await tx`update project set name = 'hacked' where id = ${b.projectId}`,
      updateKey:
        await tx`update api_key set revoked_at = now() where id = ${b.keyId}`,
      deleteKey: await tx`delete from api_key where id = ${b.keyId}`,
      deleteProject: await tx`delete from project where id = ${b.projectId}`,
    }));
    expect(counts.updateProject.count).toBe(0);
    expect(counts.updateKey.count).toBe(0);
    expect(counts.deleteKey.count).toBe(0);
    expect(counts.deleteProject.count).toBe(0);

    const [project] =
      await admin`select name from project where id = ${b.projectId}`;
    const [key] =
      await admin`select revoked_at from api_key where id = ${b.keyId}`;
    expect(project?.name).toBe("b");
    expect(key?.revoked_at).toBeNull();
  });

  it("cannot insert rows for org B (RLS violation, 42501)", async () => {
    await expect(
      inContext(
        ctx,
        (tx) =>
          tx`insert into project (id, tenant_id, name, slug) values ('x-prj', ${b.tenantId}, 'x', 'x')`,
      ),
    ).rejects.toMatchObject({ code: "42501" });
    await expect(
      inContext(
        ctx,
        (tx) =>
          tx`insert into api_key (id, tenant_id, project_id, environment_id, name, prefix, hash)
            values ('x-key', ${b.tenantId}, ${b.projectId}, ${b.environmentId}, 'x', 'ctx_x', 'x')`,
      ),
    ).rejects.toMatchObject({ code: "42501" });
    await expect(
      inContext(
        ctx,
        (tx) => tx`insert into evidence_event ${tx(ledgerRow(b, 2))}`,
      ),
    ).rejects.toMatchObject({ code: "42501" });
  });
});

describe("ledger is append-only for the app role", () => {
  const own = contexts[0] as Context;

  it("gets permission denied (42501) on UPDATE and DELETE of its own rows", async () => {
    await expect(
      inContext(
        own,
        (tx) =>
          tx`update evidence_event set hash = 'forged' where tenant_id = ${a.tenantId}`,
      ),
    ).rejects.toMatchObject({ code: "42501" });
    await expect(
      inContext(
        own,
        (tx) => tx`delete from evidence_event where tenant_id = ${a.tenantId}`,
      ),
    ).rejects.toMatchObject({ code: "42501" });
    const [row] =
      await admin`select hash from evidence_event where tenant_id = ${a.tenantId}`;
    expect(row?.hash).toBe("h1");
  });
});

/** Distinct tenant ids and row count the app role reads from `view` in the given context. */
async function readView(
  view: string,
  tenant: Tenant,
  project: Tenant,
): Promise<{ tenants: string[]; rows: number }> {
  return app.begin(async (tx) => {
    await tx`select set_config('app.tenant_id', ${tenant.tenantId}, true)`;
    await tx`select set_config('app.project_id', ${project.projectId}, true)`;
    const [row] = await tx<{ tenants: string[]; rows: number }[]>`
      select coalesce(array_agg(distinct tenant_id), '{}') as tenants, count(*)::int as rows
      from ${tx(view)}`;
    if (row === undefined) throw new Error(`no result for ${view}`);
    return row;
  }) as Promise<{ tenants: string[]; rows: number }>;
}

/** Rows of `view` that belong to the tenant, read as the superuser (no RLS). */
async function rowsOf(view: string, tenant: Tenant): Promise<number> {
  const [row] = await admin<{ rows: number }[]>`
    select count(*)::int as rows from ${admin(view)} where tenant_id = ${tenant.tenantId}`;
  return row?.rows ?? 0;
}

/** The span read tables: one row per span version, and the child rows of each (RLS-forced). */
const spanTables = [
  "span",
  "span_text",
  "span_document",
  "span_chunk",
  "span_artifact_ref",
  "span_artifact_pair",
  "span_event",
  "span_link",
] as const;

describe("RLS of the span read tables (real ingest of the spike fixture with its ingest spans, in both tenants)", () => {
  let server: RunningServer;
  let va: Tenant;
  let vb: Tenant;

  /**
   * Rows for every span table in one tenant: a plain span with an input text, an event and a link
   * (`span_text`, `span_event`, `span_link`), and a step whose output declares the input it comes
   * from (`span_artifact_ref`, `span_artifact_pair`).
   */
  const seedAll = async (tenant: Tenant) => {
    const withEventAndLink = {
      resourceSpans: [
        {
          resource: { attributes: [] },
          scopeSpans: [
            {
              scope: { name: "it.rls" },
              spans: [
                {
                  traceId: "0af7651916cd43dd8448eb211c80319c",
                  spanId: "b7ad6b7169203331",
                  name: "rls-rows",
                  kind: 1,
                  startTimeUnixNano: "1700000000000000000",
                  endTimeUnixNano: "1700000001000000000",
                  attributes: [
                    {
                      key: "input.value",
                      value: { stringValue: "rls text" },
                    },
                  ],
                  events: [
                    { name: "rls.event", timeUnixNano: "1700000000500000000" },
                  ],
                  links: [
                    {
                      traceId: "1af7651916cd43dd8448eb211c80319c",
                      spanId: "c7ad6b7169203331",
                    },
                  ],
                },
              ],
            },
          ],
        },
      ],
    };
    expect(
      (await postTraces(server, tenant.secret, withEventAndLink)).status,
    ).toBe(200);
    expect(
      (
        await postTraces(
          server,
          tenant.secret,
          requestBody(
            "svc",
            stepSpan({
              name: "derive",
              trace: 78,
              span: 78,
              inputs: [{ kind: "doc", id: "rls-d1", hash: "aa".repeat(32) }],
              outputs: [{ kind: "chunk", id: "rls-c1", hash: "bb".repeat(32) }],
              derived: [[0]],
            }),
          ),
        )
      ).status,
    ).toBe(200);
  };

  beforeAll(async () => {
    server = await startServer();
    va = await ingestFixture(admin, server, "ctxobs", { pipeline: true });
    vb = await ingestFixture(admin, server, "ctxobs", { pipeline: true });
    for (const tenant of [va, vb]) await seedAll(tenant);
  }, 300_000);

  afterAll(() => {
    server?.process.kill("SIGTERM");
  });

  it.each(spanTables)(
    "%s has rows in both tenants and the app role reads only its own",
    async (table) => {
      const ownA = await rowsOf(table, va);
      const ownB = await rowsOf(table, vb);
      // A table with no rows from this fixture cannot leak; the ones that matter are not empty.
      if (
        ![
          "span_text",
          "span_artifact_pair",
          "span_event",
          "span_link",
        ].includes(table)
      ) {
        expect(ownA).toBeGreaterThan(0);
        expect(ownB).toBeGreaterThan(0);
      }

      const asA = await readView(table, va, va);
      expect(asA.rows).toBe(ownA);
      expect(asA.tenants).toEqual([va.tenantId]);

      const asB = await readView(table, vb, vb);
      expect(asB.rows).toBe(ownB);
      expect(asB.tenants).toEqual([vb.tenantId]);

      // Tenant A with the project of tenant B: nothing of either tenant.
      expect(await readView(table, va, vb)).toEqual({ tenants: [], rows: 0 });
    },
  );

  it("two environments of one tenant with the same pipeline, trace and span ids never read each other (API)", async () => {
    const tenant = await seedTenant(admin, "rls-two-env");
    const other = await seedEnvironment(admin, tenant, "rls-two-env-b");
    const send = (t: Tenant, hash: string) =>
      postTraces(
        server,
        t.secret,
        pipelineBody({
          name: "ingest.upsert",
          service: "indexer",
          trace: 1,
          span: 1,
          at: "08:00:00",
          ids: ["shared-chunk"],
          hashes: [hash],
        }),
      );
    expect((await send(tenant, "aa".repeat(32))).status).toBe(200);
    expect((await send(other, "bb".repeat(32))).status).toBe(200);
    expect((await send(other, "cc".repeat(32))).status).toBe(200);

    // RLS is tenant and project: the app role of the tenant sees both environments, so the
    // environment filter is the only thing that keeps them apart.
    const rows = await app.begin(async (tx) => {
      await tx`select set_config('app.tenant_id', ${tenant.tenantId}, true)`;
      await tx`select set_config('app.project_id', ${tenant.projectId}, true)`;
      return tx<{ environment_id: string; hash: string }[]>`
        select s.environment_id, r.version_hash as hash
        from span_artifact_ref r join span s on s.id = r.span_id
        where r.artifact_ref = 'shared-chunk' and r.direction = 'output' order by 2`;
    });
    expect(rows.map((r) => [r.environment_id, r.hash])).toEqual([
      [tenant.environmentId, "aa".repeat(32)],
      [other.environmentId, "bb".repeat(32)],
      [other.environmentId, "cc".repeat(32)],
    ]);

    // The API of each environment reads only its own spans, runs and provenance.
    const apiOf = (t: Tenant) => `/api/environments/${t.environmentId}`;
    const count = async (t: Tenant) => {
      const cookie = await seedSession(admin, t);
      const page = await getJson<{ items: unknown[] }>(
        server,
        cookie,
        `${apiOf(t)}/spans?limit=100`,
      );
      return page.items.length;
    };
    expect(await count(tenant)).toBe(1);
    expect(await count(other)).toBe(1);

    // The same run id in both environments, with different steps and outputs.
    const step = (name: string, trace: number, out: string) =>
      stepSpan({
        name,
        trace,
        span: trace,
        pipeline: { id: "same-run" },
        outputs: [{ kind: "chunk", id: out, hash: "dd".repeat(32) }],
      });
    const post = async (t: Tenant, ...spans: ReturnType<typeof step>[]) =>
      expect(
        (await postTraces(server, t.secret, requestBody("svc", ...spans)))
          .status,
      ).toBe(200);
    await post(tenant, step("make", 41, "only-in-a"));
    await post(
      other,
      step("make", 41, "only-in-b"),
      step("pack", 42, "also-in-b"),
    );
    for (const [t, steps, mine, theirs] of [
      [tenant, 1, "only-in-a", "only-in-b"],
      [other, 2, "only-in-b", "only-in-a"],
    ] as const) {
      const cookie = await seedSession(admin, t);
      const runs = await getJson<{
        items: { ref: string; stepCount: number }[];
      }>(server, cookie, `${apiOf(t)}/pipelines?limit=50`);
      expect(runs.items.map((r) => [r.ref, r.stepCount])).toEqual([
        ["same-run", steps],
      ]);
      const graph = JSON.stringify(
        await getJson<unknown>(
          server,
          cookie,
          `${apiOf(t)}/provenance?start=run&run=same-run`,
        ),
      );
      expect(graph).toContain(mine);
      expect(graph).not.toContain(theirs);
    }
  }, 120_000);
});
