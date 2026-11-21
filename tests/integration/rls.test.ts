import postgres from "postgres";
import { afterAll, beforeAll, describe, expect, inject, it } from "vitest";
import { seedTenant, type Tenant } from "./seed.ts";

let admin: postgres.Sql;
let app: postgres.Sql;
let a: Tenant;
let b: Tenant;

/** Runs `fn` as `ctxflow_app` in a transaction with the same settings as `withTenant`. */
async function asTenant<T>(
  tenant: Tenant,
  fn: (tx: postgres.TransactionSql) => Promise<T>,
): Promise<T> {
  const result = await app.begin(async (tx) => {
    await tx`select set_config('app.tenant_id', ${tenant.tenantId}, true)`;
    await tx`select set_config('app.project_id', ${tenant.projectId}, true)`;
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

describe("RLS with the context of org A", () => {
  it("does not read rows of org B", async () => {
    const { projects, keys, events } = await asTenant(a, async (tx) => ({
      projects: await tx`select id, tenant_id from project`,
      keys: await tx`select id, tenant_id from api_key`,
      events: await tx`select tenant_id from evidence_event`,
    }));
    expect(projects.map((r) => r.id)).toEqual([a.projectId]);
    expect(keys.map((r) => r.id)).toEqual([a.keyId]);
    expect(events.map((r) => r.tenant_id)).toEqual([a.tenantId]);

    const direct = await asTenant(a, async (tx) => ({
      project: await tx`select id from project where id = ${b.projectId}`,
      key: await tx`select id from api_key where id = ${b.keyId}`,
      event:
        await tx`select id from evidence_event where tenant_id = ${b.tenantId}`,
    }));
    expect(direct.project).toHaveLength(0);
    expect(direct.key).toHaveLength(0);
    expect(direct.event).toHaveLength(0);
  });

  it("does not read the ledger of org B even with the project of B", async () => {
    const rows = await app.begin(async (tx) => {
      await tx`select set_config('app.tenant_id', ${a.tenantId}, true)`;
      await tx`select set_config('app.project_id', ${b.projectId}, true)`;
      return tx`select id from evidence_event`;
    });
    expect(rows).toHaveLength(0);
  });

  it("cannot update or delete rows of org B", async () => {
    const counts = await asTenant(a, async (tx) => ({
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
      asTenant(
        a,
        (tx) =>
          tx`insert into project (id, tenant_id, name, slug) values ('x-prj', ${b.tenantId}, 'x', 'x')`,
      ),
    ).rejects.toMatchObject({ code: "42501" });
    await expect(
      asTenant(
        a,
        (tx) =>
          tx`insert into api_key (id, tenant_id, project_id, environment_id, name, prefix, hash)
            values ('x-key', ${b.tenantId}, ${b.projectId}, ${b.environmentId}, 'x', 'ctx_x', 'x')`,
      ),
    ).rejects.toMatchObject({ code: "42501" });
    await expect(
      asTenant(
        a,
        (tx) => tx`insert into evidence_event ${tx(ledgerRow(b, 2))}`,
      ),
    ).rejects.toMatchObject({ code: "42501" });
  });

  it("gets permission denied (42501) on UPDATE and DELETE of its own ledger rows", async () => {
    await expect(
      asTenant(
        a,
        (tx) =>
          tx`update evidence_event set hash = 'forged' where tenant_id = ${a.tenantId}`,
      ),
    ).rejects.toMatchObject({ code: "42501" });
    await expect(
      asTenant(
        a,
        (tx) => tx`delete from evidence_event where tenant_id = ${a.tenantId}`,
      ),
    ).rejects.toMatchObject({ code: "42501" });
    const [row] =
      await admin`select hash from evidence_event where tenant_id = ${a.tenantId}`;
    expect(row?.hash).toBe("h1");
  });
});
