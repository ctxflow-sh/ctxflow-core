import postgres from "postgres";
import { afterAll, beforeAll, describe, expect, inject, it } from "vitest";
import {
  ingestFixture,
  postTraces,
  startServer,
  waitNormalized,
  type RunningServer,
} from "./harness.ts";
import {
  chunkReadBody,
  pipelineBody,
  requestBody,
  stepSpan,
  type OtlpSpan,
} from "./pipeline-spans.ts";
import { seedEnvironment, seedTenant, type Tenant } from "./seed.ts";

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

/** Analytic views over the derived tables: `security_invoker`, so the RLS of the tables applies. */
const analyticViews = [
  "metric_m3",
  "metric_m4",
  "metric_m5",
  "metric_turn",
  "omission",
  "consulted_item",
] as const;

describe("RLS of the analytic views (real ingest of the spike fixture in both tenants)", () => {
  let server: RunningServer;
  let va: Tenant;
  let vb: Tenant;

  beforeAll(async () => {
    server = await startServer();
    va = await ingestFixture(admin, server, "ctxobs");
    vb = await ingestFixture(admin, server, "ctxobs");
  }, 300_000);

  afterAll(() => {
    server?.process.kill("SIGTERM");
  });

  it.each(analyticViews)(
    "%s has rows in both tenants and the app role reads only its own",
    async (view) => {
      const ownA = await rowsOf(view, va);
      const ownB = await rowsOf(view, vb);
      // Not vacuous: each tenant has rows, so a leak would show up.
      expect(ownA).toBeGreaterThan(0);
      expect(ownB).toBeGreaterThan(0);

      const asA = await readView(view, va, va);
      expect(asA.tenants).toEqual([va.tenantId]);
      expect(asA.rows).toBe(ownA);

      const asB = await readView(view, vb, vb);
      expect(asB.tenants).toEqual([vb.tenantId]);
      expect(asB.rows).toBe(ownB);

      // Tenant A with the project of tenant B: nothing of either tenant.
      const crossed = await readView(view, va, vb);
      expect(crossed).toEqual({ tenants: [], rows: 0 });
    },
  );
});

/** Provenance graph of the pipeline (7-1): tables and the live-version view, all `security_invoker` or RLS-forced. */
const artifactRelations = [
  "artifact",
  "artifact_version",
  "step",
  "artifact_edge",
  "artifact_version_live",
] as const;

describe("RLS of the provenance graph (real ingest of the spike fixture with its ingest spans, in both tenants)", () => {
  let server: RunningServer;
  let va: Tenant;
  let vb: Tenant;

  beforeAll(async () => {
    server = await startServer();
    va = await ingestFixture(admin, server, "ctxobs", { pipeline: true });
    vb = await ingestFixture(admin, server, "ctxobs", { pipeline: true });
  }, 300_000);

  afterAll(() => {
    server?.process.kill("SIGTERM");
  });

  it.each(artifactRelations)(
    "%s has rows in both tenants and the app role reads only its own",
    async (relation) => {
      const ownA = await rowsOf(relation, va);
      const ownB = await rowsOf(relation, vb);
      expect(ownA).toBeGreaterThan(0);
      expect(ownB).toBeGreaterThan(0);

      const asA = await readView(relation, va, va);
      expect(asA.tenants).toEqual([va.tenantId]);
      expect(asA.rows).toBe(ownA);

      const asB = await readView(relation, vb, vb);
      expect(asB.tenants).toEqual([vb.tenantId]);
      expect(asB.rows).toBe(ownB);

      expect(await readView(relation, va, vb)).toEqual({
        tenants: [],
        rows: 0,
      });
    },
  );

  it("artifact_version_live gives an artifact of one environment only the versions of that environment (two environments of one tenant)", async () => {
    const other = await seedEnvironment(admin, va, "rls-env-b");
    const write = (tenant: Tenant, hash: string) =>
      postTraces(
        server,
        tenant.secret,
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
    const hashA = "aa".repeat(32);
    const hashB = "bb".repeat(32);
    expect((await write(va, hashA)).status).toBe(200);
    expect((await write(other, hashB)).status).toBe(200);
    await waitNormalized(admin, va);
    await waitNormalized(admin, other);

    // RLS is tenant and project: the app role of tenant A sees both environments.
    const rows = await app.begin(async (tx) => {
      await tx`select set_config('app.tenant_id', ${va.tenantId}, true)`;
      await tx`select set_config('app.project_id', ${va.projectId}, true)`;
      return tx<{ environment_id: string; hash: string }[]>`
        select environment_id, hash from artifact_version_live
        where artifact_ref = 'shared-chunk' order by hash`;
    });
    expect(rows).toEqual([
      { environment_id: va.environmentId, hash: hashA },
      { environment_id: other.environmentId, hash: hashB },
    ]);
  }, 120_000);
});

/** Pipeline runs and the read surface of plain values (7-2b): a table and the views over it. */
const pipelineRelations = [
  "pipeline",
  "pipeline_run",
  "step_superseded",
  "artifact_plain_match",
  "artifact_edge_resolved",
  "pipeline_run_list",
  "artifact_collision",
] as const;

describe("RLS of the pipeline runs and the plain-value views (real step spans, in both tenants and in two environments of one)", () => {
  let server: RunningServer;
  let va: Tenant;
  let vb: Tenant;

  /** A run with a failed step that a retry took over, and a plain value that matches a declared artifact. */
  const runSpans = (run: string, parent?: string, base = 0): OtlpSpan[] => {
    const pipeline = {
      id: run,
      ...(parent === undefined ? {} : { parent }),
    };
    return [
      stepSpan({
        name: "make",
        trace: base + 1,
        span: base + 1,
        pipeline,
        outputs: [{ kind: "doc", id: "ref-1", hash: "r1" }],
      }),
      stepSpan({
        name: "use",
        trace: base + 2,
        span: base + 2,
        pipeline,
        inputs: [{ id: "ref-1" }],
      }),
      stepSpan({
        name: "ocr",
        trace: base + 3,
        span: base + 3,
        attempt: 1,
        failed: true,
        pipeline,
        inputs: [{ kind: "page", id: "pg-1" }],
      }),
      stepSpan({
        name: "ocr",
        trace: base + 3,
        span: base + 4,
        attempt: 2,
        from: 2000,
        to: 3000,
        pipeline,
        inputs: [{ kind: "page", id: "pg-1" }],
      }),
    ];
  };

  const send = async (tenant: Tenant, ...spans: OtlpSpan[]) => {
    expect(
      (await postTraces(server, tenant.secret, requestBody("svc", ...spans)))
        .status,
    ).toBe(200);
    await waitNormalized(admin, tenant);
  };

  beforeAll(async () => {
    server = await startServer();
    va = await seedTenant(admin, "rls-pl-a");
    vb = await seedTenant(admin, "rls-pl-b");
    await send(va, ...runSpans("run-a"));
    await send(vb, ...runSpans("run-b"));
    // A chunk live in two indexes with two hashes: a row of `artifact_collision` in each tenant (7-3).
    for (const tenant of [va, vb]) {
      for (const [index, hash, span] of [
        ["idx-a", "aa", 91],
        ["idx-b", "bb", 92],
      ] as const) {
        expect(
          (
            await postTraces(
              server,
              tenant.secret,
              pipelineBody({
                name: "ingest.upsert",
                service: index,
                trace: span,
                span,
                at: "08:00:00",
                ids: ["col-1"],
                hashes: [hash.repeat(32)],
              }),
            )
          ).status,
        ).toBe(200);
      }
      await waitNormalized(admin, tenant);
    }
  }, 300_000);

  afterAll(() => {
    server?.process.kill("SIGTERM");
  });

  it.each(pipelineRelations)(
    "%s has rows in both tenants and the app role reads only its own",
    async (relation) => {
      const ownA = await rowsOf(relation, va);
      const ownB = await rowsOf(relation, vb);
      expect(ownA).toBeGreaterThan(0);
      expect(ownB).toBeGreaterThan(0);
      const asA = await readView(relation, va, va);
      expect(asA.tenants).toEqual([va.tenantId]);
      expect(asA.rows).toBe(ownA);
      expect(await readView(relation, vb, vb)).toMatchObject({ rows: ownB });
      expect(await readView(relation, va, vb)).toEqual({
        tenants: [],
        rows: 0,
      });
    },
  );

  it("a child run of environment B with the same parent id as one of A is not a child of A's run (two environments of one tenant)", async () => {
    const other = await seedEnvironment(admin, va, "rls-pl-env-b");
    await send(va, ...runSpans("child-a", "shared-parent", 10));
    await send(va, ...runSpans("shared-parent", undefined, 20));
    await send(other, ...runSpans("child-b", "shared-parent", 30));
    // RLS is tenant and project: the app role of tenant A sees both environments.
    const rows = await app.begin(async (tx) => {
      await tx`select set_config('app.tenant_id', ${va.tenantId}, true)`;
      await tx`select set_config('app.project_id', ${va.projectId}, true)`;
      return tx<
        {
          pipeline_ref: string;
          environment_id: string;
          parent_ref: string | null;
          parent_env: string | null;
        }[]
      >`
        select c.pipeline_ref, c.environment_id, c.parent_ref, p.environment_id as parent_env
        from pipeline_run c left join pipeline_run p on p.pipeline_id = c.parent_pipeline_id
        where c.pipeline_ref in ('child-a', 'child-b') order by c.pipeline_ref`;
    });
    // B has no run `shared-parent`: its child has no parent run, and A's child has A's.
    expect(rows).toEqual([
      {
        pipeline_ref: "child-a",
        environment_id: va.environmentId,
        parent_ref: "shared-parent",
        parent_env: va.environmentId,
      },
      {
        pipeline_ref: "child-b",
        environment_id: other.environmentId,
        parent_ref: "shared-parent",
        parent_env: null,
      },
    ]);
  }, 120_000);

  it("the walk, the item resolution and the consumers of an environment never read another environment of the same tenant", async () => {
    const other = await seedEnvironment(admin, va, "rls-walk-env-b");
    // The same artifact (`doc`, `ref-1`) in both environments, each with its own steps and its own read.
    await send(va, ...runSpans("walk-a", undefined, 60));
    await send(other, ...runSpans("walk-b", undefined, 70));
    for (const [tenant, label] of [
      [va, "1"],
      [other, "2"],
    ] as const) {
      // A chunk written and read in each environment, under the same id.
      for (const body of [
        pipelineBody({
          name: "ingest.upsert",
          service: "indexer",
          trace: 80,
          span: 80,
          at: "08:00:00",
          ids: ["shared-c"],
          hashes: ["cc".repeat(32)],
        }),
        chunkReadBody(label, "09:00:00", ["shared-c"], ["cc".repeat(32)]),
      ]) {
        expect((await postTraces(server, tenant.secret, body)).status).toBe(
          200,
        );
        await waitNormalized(admin, tenant);
      }
    }
    const idOf = async (tenant: Tenant, kind: string, ref: string) => {
      const [row] = await admin<{ id: number }[]>`
        select id from artifact where environment_id = ${tenant.environmentId} and kind = ${kind} and artifact_ref = ${ref}`;
      if (row === undefined) throw new Error(`no artifact ${kind}/${ref}`);
      return row.id;
    };
    const itemOf = async (tenant: Tenant) => {
      const [row] = await admin<{ id: number }[]>`
        select id from context_item where environment_id = ${tenant.environmentId} limit 1`;
      if (row === undefined) throw new Error("no item");
      return row.id;
    };
    const docA = await idOf(va, "doc", "ref-1");
    const docB = await idOf(other, "doc", "ref-1");
    const chunkA = await idOf(va, "chunk", "shared-c");
    const chunkB = await idOf(other, "chunk", "shared-c");
    expect(docA).not.toBe(docB);
    expect(chunkA).not.toBe(chunkB);
    const itemA = await itemOf(va);
    const itemB = await itemOf(other);
    // RLS is tenant and project: the app role of tenant A sees both environments, so the chain key decides.
    const read = await app.begin(async (tx) => {
      await tx`select set_config('app.tenant_id', ${va.tenantId}, true)`;
      await tx`select set_config('app.project_id', ${va.projectId}, true)`;
      const walk = (env: Tenant, direction: string, artifact: number) =>
        tx<{ step_id: number | null }[]>`
          select step_id from provenance_walk(${env.tenantId}, ${env.projectId}, ${env.environmentId}, ${direction},
            array[${artifact}]::bigint[], array[null]::bigint[], 6, 100)`;
      return {
        ownForward: await walk(va, "forward", docA),
        crossForward: await walk(va, "forward", docB),
        crossBackward: await walk(va, "backward", docB),
        ownItem:
          await tx`select * from artifact_of_item(${va.tenantId}, ${va.projectId}, ${va.environmentId}, ${itemA})`,
        item: await tx`select * from artifact_of_item(${va.tenantId}, ${va.projectId}, ${va.environmentId}, ${itemB})`,
        ownConsumers:
          await tx`select * from artifact_consumers(${va.tenantId}, ${va.projectId}, ${va.environmentId}, array[${chunkA}]::bigint[], 10)`,
        consumers:
          await tx`select * from artifact_consumers(${va.tenantId}, ${va.projectId}, ${va.environmentId}, array[${chunkB}]::bigint[], 10)`,
        ownSteps: await tx<{ environment_id: string }[]>`
          select distinct s.environment_id from step s
          where s.id = any (array(select step_id from provenance_walk(${va.tenantId}, ${va.projectId}, ${va.environmentId},
            'forward', array[${docA}]::bigint[], array[null]::bigint[], 6, 100) where step_id is not null))`,
      };
    });
    // Not vacuous: A's own walk finds A's steps, all of A.
    expect(read.ownForward.length).toBeGreaterThan(0);
    expect(read.ownItem).toHaveLength(1);
    expect(read.ownConsumers).toHaveLength(1);
    expect(read.ownSteps).toEqual([{ environment_id: va.environmentId }]);
    // B's artifact and item asked in A's chain key give nothing.
    expect(read.crossForward).toHaveLength(0);
    expect(read.crossBackward).toHaveLength(0);
    expect(read.item).toHaveLength(0);
    expect(read.consumers).toHaveLength(0);
  }, 180_000);

  it("7-4: artifact_state_at and step_omission never read another environment of the same tenant, nor another tenant", async () => {
    const other = await seedEnvironment(admin, va, "rls-fresh-env-b");
    // The same chunk id in each environment, and a failed step with the same input in each.
    for (const [tenant, hash, base] of [
      [va, "aa".repeat(32), 100],
      [other, "bb".repeat(32), 110],
      [vb, "cc".repeat(32), 120],
    ] as const) {
      expect(
        (
          await postTraces(
            server,
            tenant.secret,
            pipelineBody({
              name: "ingest.upsert",
              service: "indexer",
              trace: base,
              span: base,
              at: "08:00:00",
              ids: ["fresh-c"],
              hashes: [hash],
            }),
          )
        ).status,
      ).toBe(200);
      await send(
        tenant,
        stepSpan({
          name: "ocr",
          trace: base + 1,
          span: base + 1,
          failed: true,
          pipeline: { id: `fresh-${base}` },
          inputs: [{ kind: "page", id: "fresh-p", hash: "p1" }],
        }),
      );
    }
    const chunkOf = async (tenant: Tenant) => {
      const [row] = await admin<{ id: number; version_id: number }[]>`
        select a.id, v.id as version_id from artifact a join artifact_version v on v.artifact_id = a.id
        where a.environment_id = ${tenant.environmentId} and a.kind = 'chunk' and a.artifact_ref = 'fresh-c'`;
      if (row === undefined) throw new Error("no chunk");
      return row;
    };
    const [a, b, c] = [
      await chunkOf(va),
      await chunkOf(other),
      await chunkOf(vb),
    ];
    const at = "2027-01-15T09:00:00Z";
    const read = await app.begin(async (tx) => {
      await tx`select set_config('app.tenant_id', ${va.tenantId}, true)`;
      await tx`select set_config('app.project_id', ${va.projectId}, true)`;
      const state = (env: Tenant, node: { id: number; version_id: number }) =>
        tx`select * from artifact_state_at(${env.tenantId}, ${env.projectId}, ${env.environmentId},
          array[${node.id}]::bigint[], array[${node.version_id}]::bigint[], ${at}::timestamptz)`;
      const omissions = (env: Tenant) => tx<{ step_id: number }[]>`
        select step_id from step_omission
        where tenant_id = ${env.tenantId} and project_id = ${env.projectId} and environment_id = ${env.environmentId}`;
      return {
        own: await state(va, a),
        crossEnv: await state(va, b),
        crossTenant: await state(va, c),
        ownOmissions: await omissions(va),
        otherEnvOmissions: await omissions(other),
        otherTenantOmissions: await omissions(vb),
      };
    });
    // Not vacuous: A's own chunk is judged, and A has one omission.
    expect(read.own).toHaveLength(1);
    expect(read.own[0]).toMatchObject({
      state: "current",
      reason: "latest_at_read",
    });
    expect(read.ownOmissions).toHaveLength(1);
    // The id of a chunk of B asked with the key of A gives no row; so do the omissions of B.
    expect(read.crossEnv).toHaveLength(0);
    expect(read.crossTenant).toHaveLength(0);
    expect(read.otherEnvOmissions).toHaveLength(1);
    expect(read.otherTenantOmissions).toHaveLength(0);
  }, 180_000);
});
