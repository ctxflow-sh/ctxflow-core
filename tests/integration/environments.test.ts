/**
 * Environments: the life of an environment through the API (create, rename, settings, delete,
 * restore, "Delete now", purge sweep) and the error tables (roles, another organization, invalid
 * input). Written from the contract (`shared/contract/project-environments.ts`).
 */
import postgres from "postgres";
import { z } from "zod";
import { afterAll, beforeAll, describe, expect, inject, it } from "vitest";
import { postTraces, runTaskUntil, startServer } from "./harness.ts";
import type { RunningServer } from "./harness.ts";
import {
  api,
  apiCredentials,
  seedWorld,
  snapshotTenant,
  type ApiResponse,
  type Credential,
  type World,
} from "./world.ts";
import { projectSchema } from "../../shared/contract/projects";
import {
  deleteImpactSchema,
  deleteResultSchema,
  pendingDeletionSchema,
  purgeNowResultSchema,
  restoreResultSchema,
} from "../../shared/purge";
import { environmentRowSchema } from "../../shared/environment-status";
import { environmentSettingsSchema } from "../../shared/tenancy";

const DAY_MS = 86_400_000;
const PROJECTS = "/api/v1/projects";

let admin: postgres.Sql;
let server: RunningServer;
let limited: RunningServer;
let world: World;
let limitedWorld: World;

beforeAll(async () => {
  admin = postgres(inject("adminUrl"));
  server = await startServer();
  limited = await startServer({ CTXFLOW_LIMITS_RETENTION_MAX_DAYS: "30" });
  world = await seedWorld(admin, server);
  limitedWorld = await seedWorld(admin, limited);
}, 120_000);

afterAll(async () => {
  server?.process.kill("SIGTERM");
  limited?.process.kill("SIGTERM");
  await admin.end();
});

const errorSchema = z.object({
  defined: z.boolean(),
  code: z.string(),
  status: z.number(),
  message: z.string(),
  data: z.unknown().optional(),
});

/** Asserts the status and the error `code` of the envelope of an error response. */
function expectError(
  res: ApiResponse,
  status: number,
  code: string,
  label = "",
): z.infer<typeof errorSchema> {
  expect(res.status, `${label} ${JSON.stringify(res.body)}`).toBe(status);
  const body = errorSchema.parse(res.body);
  expect(body.code, label).toBe(code);
  return body;
}

const environmentSchema = z.object({
  id: z.string(),
  tenantId: z.string(),
  projectId: z.string(),
  name: z.string(),
  slug: z.string(),
  createdAt: z.iso.datetime(),
  ignoredAttributes: z.unknown(),
  deletedAt: z.string().nullable(),
  ledgerRetentionDays: z.number().int().nullable(),
});

const keySchema = z.object({ id: z.string(), secret: z.string() });

interface EnvRow {
  id: string;
  name: string;
  slug: string;
  tenant_id: string;
  project_id: string;
  created_at: Date;
  deleted_at: Date | null;
  ledger_retention_days: number | null;
  ignored_attributes: unknown;
}

interface KeyRow {
  id: string;
  revoked_at: Date | null;
}

interface AuditRow {
  event: string;
  scope: string;
  project_id: string | null;
  environment_id: string | null;
  requested_by: string | null;
  requested_at: Date | null;
  complete: boolean;
  row_counts: Record<string, number>;
}

const envRow = async (id: string): Promise<EnvRow | undefined> =>
  (
    await admin<
      EnvRow[]
    >`select id, name, slug, tenant_id, project_id, created_at, deleted_at, ledger_retention_days, ignored_attributes from environment where id = ${id}`
  )[0];

const envRowsOf = (projectId: string): Promise<EnvRow[]> =>
  admin<
    EnvRow[]
  >`select id, name, slug, tenant_id, project_id, created_at, deleted_at, ledger_retention_days, ignored_attributes from environment where project_id = ${projectId} order by created_at, id`;

const keyRowsOf = (environmentId: string): Promise<KeyRow[]> =>
  admin<
    KeyRow[]
  >`select id, revoked_at from api_key where environment_id = ${environmentId} order by id`;

const auditOf = (environmentId: string, event: string): Promise<AuditRow[]> =>
  admin<AuditRow[]>`
    select event, scope, project_id, environment_id, requested_by, requested_at, complete, row_counts
    from purge_audit where environment_id = ${environmentId} and event = ${event}
    order by coalesce(purged_at, requested_at)`;

const SPAN = {
  resourceSpans: [
    {
      resource: { attributes: [] },
      scopeSpans: [
        {
          scope: { name: "it" },
          spans: [
            {
              traceId: "0af7651916cd43dd8448eb211c80319c",
              spanId: "00f067aa0ba902b7",
              name: "environments-it",
              kind: 1,
              startTimeUnixNano: "1700000000000000000",
              endTimeUnixNano: "1700000001000000000",
            },
          ],
        },
      ],
    },
  ],
};
const ingest = async (secret: string): Promise<number> =>
  (await postTraces(server, secret, SPAN)).status;

const ownerOf = (w: World): Credential => ({ cookie: w.A.cookies.owner });

/** A fresh project of organization A (with its three environments), created through the API. */
async function newProject(
  w: World,
  s: RunningServer,
  name: string,
): Promise<{ id: string; envs: EnvRow[] }> {
  const res = await api(s, ownerOf(w), "POST", PROJECTS, { name });
  expect(res.status, JSON.stringify(res.body)).toBe(200);
  const p = projectSchema.parse(res.body);
  return { id: p.id, envs: await envRowsOf(p.id) };
}

/**
 * A delete kicks a background `purge:sweep` that writes after the response. Runs the sweep on demand
 * until one run leaves the tenant snapshot unchanged, so a later `before` snapshot is settled.
 */
async function settlePurge(tenantId: string): Promise<void> {
  let last = JSON.stringify(await snapshotTenant(admin, tenantId));
  await runTaskUntil(server, "purge:sweep", async () => {
    const now = JSON.stringify(await snapshotTenant(admin, tenantId));
    const same = now === last;
    last = now;
    return same;
  });
}

describe("environment lifecycle", () => {
  it("create -> rename -> settings -> delete -> restore -> delete -> Delete now -> purge sweep", async () => {
    const A = world.A.tenant;
    const bBefore = await snapshotTenant(admin, world.B.tenant.tenantId);
    const owner = ownerOf(world);
    const ownerId = world.A.userIds.owner;
    const { id: P, envs: defaults } = await newProject(
      world,
      server,
      "Env Lifecycle",
    );
    const base = `${PROJECTS}/${P}/environments`;
    const defaultsBefore = defaults.map((e) => ({ ...e }));
    const projectBefore = (
      await admin`select * from project where id = ${P}`
    )[0];

    // --- create (a member may create)
    const created = await api(
      server,
      { cookie: world.A.cookies.member },
      "POST",
      base,
      {
        name: "  Qa  ",
      },
    );
    expect(created.status, JSON.stringify(created.body)).toBe(200);
    const env = environmentSchema.parse(created.body);
    expect(env).toMatchObject({
      tenantId: A.tenantId,
      projectId: P,
      name: "Qa",
      slug: "qa",
      deletedAt: null,
      ledgerRetentionDays: null,
    });
    expect(env.ignoredAttributes).toEqual({});
    const E = env.id;
    const row = await envRow(E);
    expect(row).toMatchObject({
      tenant_id: A.tenantId,
      project_id: P,
      name: "Qa",
      slug: "qa",
      deleted_at: null,
      ledger_retention_days: null,
      ignored_attributes: {},
    });
    expect(row?.created_at.toISOString()).toBe(env.createdAt);
    // other environments, the project row and the other tenant do not change
    expect((await envRowsOf(P)).filter((e) => e.id !== E)).toEqual(
      defaultsBefore,
    );
    expect((await admin`select * from project where id = ${P}`)[0]).toEqual(
      projectBefore,
    );
    expect(await keyRowsOf(E)).toEqual([]);
    expect(await snapshotTenant(admin, world.B.tenant.tenantId)).toEqual(
      bBefore,
    );
    // read back: oldest first
    const listed = z
      .array(environmentRowSchema)
      .parse((await api(server, owner, "GET", base)).body);
    expect(listed.map((e) => e.slug)).toEqual(["dev", "staging", "prod", "qa"]);
    expect(listed.at(-1)).toMatchObject({
      id: E,
      projectId: P,
      name: "Qa",
      slug: "qa",
      createdAt: env.createdAt,
    });
    expect(
      (await api(server, owner, "GET", `${base}/${E}/settings`)).body,
    ).toEqual({
      ledgerRetentionDays: null,
    });

    // --- name conflict
    const before = await envRowsOf(P);
    expectError(
      await api(server, owner, "POST", base, { name: "QA" }),
      409,
      "CONFLICT",
      "same slug",
    );
    expectError(
      await api(server, owner, "POST", base, { name: "Qa" }),
      409,
      "CONFLICT",
      "same name",
    );
    expect(await envRowsOf(P)).toEqual(before);

    // --- rename: the slug stays
    const renamed = await api(
      server,
      adminCredential(),
      "PATCH",
      `${base}/${E}`,
      { name: " Quality " },
    );
    expect(renamed.status, JSON.stringify(renamed.body)).toBe(200);
    expect(environmentSchema.parse(renamed.body)).toEqual({
      ...env,
      name: "Quality",
    });
    expect(await envRow(E)).toEqual({ ...row, name: "Quality" });
    expect(
      z
        .array(environmentRowSchema)
        .parse((await api(server, owner, "GET", base)).body)
        .find((e) => e.id === E),
    ).toMatchObject({ name: "Quality", slug: "qa" });
    expect((await envRowsOf(P)).filter((e) => e.id !== E)).toEqual(
      defaultsBefore,
    );

    // --- settings
    const set30 = await api(server, owner, "PATCH", `${base}/${E}/settings`, {
      ledgerRetentionDays: 30,
    });
    expect(environmentSettingsSchema.parse(set30.body)).toEqual({
      ledgerRetentionDays: 30,
    });
    expect((await envRow(E))?.ledger_retention_days).toBe(30);
    expect(
      (await api(server, owner, "GET", `${base}/${E}/settings`)).body,
    ).toEqual({ ledgerRetentionDays: 30 });
    const setNull = await api(server, owner, "PATCH", `${base}/${E}/settings`, {
      ledgerRetentionDays: null,
    });
    expect(environmentSettingsSchema.parse(setNull.body)).toEqual({
      ledgerRetentionDays: null,
    });
    expect(await envRow(E)).toEqual({
      ...row,
      name: "Quality",
      ledger_retention_days: null,
    });

    // --- keys and data
    const key = keySchema.parse(
      (
        await api(server, owner, "POST", `${base}/${E}/api-keys`, {
          name: "qa-key",
        })
      ).body,
    );
    const hand = keySchema.parse(
      (
        await api(server, owner, "POST", `${base}/${E}/api-keys`, {
          name: "qa-hand",
        })
      ).body,
    );
    expect(
      (
        await api(
          server,
          owner,
          "POST",
          `${base}/${E}/api-keys/${hand.id}/revoke`,
          {},
        )
      ).status,
    ).toBe(200);
    const handRevokedAt = (await keyRowsOf(E)).find(
      (k) => k.id === hand.id,
    )?.revoked_at;
    expect(handRevokedAt).toBeInstanceOf(Date);
    expect(await ingest(key.secret)).toBe(200);
    const impact = deleteImpactSchema.parse(
      (await api(server, owner, "GET", `${base}/${E}/delete-impact`)).body,
    );
    expect(impact).toMatchObject({
      projects: null,
      environments: null,
      activeApiKeys: 1,
    });
    expect(impact.spans).toBeGreaterThan(0);
    expect(impact.lastIngestAt).not.toBeNull();

    // --- delete
    const defaultKeys = await Promise.all(defaults.map((e) => keyRowsOf(e.id)));
    const deleted = await api(server, owner, "DELETE", `${base}/${E}`);
    expect(deleted.status, JSON.stringify(deleted.body)).toBe(200);
    const result = deleteResultSchema.parse(deleted.body);
    expect(result.graceDays).toBe(7);
    const T = (await envRow(E))?.deleted_at;
    if (!T) throw new Error("environment not marked deleted");
    expect(Date.parse(result.purgeAfter)).toBe(T.getTime() + 7 * DAY_MS);
    const keysAfter = await keyRowsOf(E);
    expect(keysAfter.find((k) => k.id === key.id)?.revoked_at).toEqual(T);
    expect(keysAfter.find((k) => k.id === hand.id)?.revoked_at).toEqual(
      handRevokedAt,
    );
    const requested = await auditOf(E, "requested");
    expect(requested).toHaveLength(1);
    expect(requested[0]).toMatchObject({
      scope: "environment",
      project_id: P,
      environment_id: E,
      requested_by: ownerId,
    });
    expect(requested[0]?.requested_at).toEqual(T);
    // not changed: sibling environments and their keys, the project, the other tenant
    expect((await envRowsOf(P)).filter((e) => e.id !== E)).toEqual(
      defaultsBefore,
    );
    expect(await Promise.all(defaults.map((e) => keyRowsOf(e.id)))).toEqual(
      defaultKeys,
    );
    expect((await admin`select * from project where id = ${P}`)[0]).toEqual(
      projectBefore,
    );
    expect(await snapshotTenant(admin, world.B.tenant.tenantId)).toEqual(
      bBefore,
    );
    // read back
    expect(
      z
        .array(environmentRowSchema)
        .parse((await api(server, owner, "GET", base)).body)
        .map((e) => e.id),
    ).toEqual(defaults.map((e) => e.id));
    expectError(
      await api(server, owner, "GET", `${base}/${E}/settings`),
      404,
      "NOT_FOUND",
    );
    expectError(
      await api(server, owner, "GET", `${base}/${E}/delete-impact`),
      404,
      "NOT_FOUND",
    );
    expectError(
      await api(server, owner, "DELETE", `${base}/${E}`),
      404,
      "NOT_FOUND",
    );
    expectError(
      await api(server, owner, "PATCH", `${base}/${E}`, { name: "Zed" }),
      404,
      "NOT_FOUND",
    );
    expect(await auditOf(E, "requested")).toHaveLength(1);
    const pending = z
      .array(pendingDeletionSchema)
      .parse(
        (
          await api(
            server,
            owner,
            "GET",
            `${PROJECTS}/${P}/deleted-environments`,
          )
        ).body,
      );
    expect(pending).toEqual([
      {
        id: E,
        name: "Quality",
        deletedAt: T.toISOString(),
        purgeAfter: new Date(T.getTime() + 7 * DAY_MS).toISOString(),
        purging: false,
      },
    ]);
    const pendingImpact = deleteImpactSchema.parse(
      (await api(server, owner, "GET", `${base}/${E}/pending-impact`)).body,
    );
    expect(pendingImpact).toMatchObject({
      environments: null,
      activeApiKeys: 1,
    });
    expect(await ingest(key.secret)).toBe(401);
    // the slug of a pending environment is still taken
    expectError(
      await api(server, owner, "POST", base, { name: "Qa" }),
      409,
      "CONFLICT",
      "pending slug",
    );

    // --- restore: only the keys this delete revoked come back
    const restored = await api(
      server,
      owner,
      "POST",
      `${base}/${E}/restore`,
      {},
    );
    expect(restoreResultSchema.parse(restored.body)).toEqual({
      restored: true,
    });
    expect(await envRow(E)).toEqual({
      ...row,
      name: "Quality",
      ledger_retention_days: null,
    });
    const keysRestored = await keyRowsOf(E);
    expect(keysRestored.find((k) => k.id === key.id)?.revoked_at).toBeNull();
    expect(keysRestored.find((k) => k.id === hand.id)?.revoked_at).toEqual(
      handRevokedAt,
    );
    const cancelled = await auditOf(E, "cancelled");
    expect(cancelled).toHaveLength(1);
    expect(cancelled[0]).toMatchObject({
      scope: "environment",
      project_id: P,
      environment_id: E,
      requested_by: ownerId,
    });
    expect(await auditOf(E, "requested")).toHaveLength(1);
    expect((await envRowsOf(P)).filter((e) => e.id !== E)).toEqual(
      defaultsBefore,
    );
    // read back
    expect(
      z
        .array(environmentRowSchema)
        .parse((await api(server, owner, "GET", base)).body)
        .map((e) => e.id),
    ).toEqual([...defaults.map((e) => e.id), E]);
    expect(
      (await api(server, owner, "GET", `${base}/${E}/settings`)).status,
    ).toBe(200);
    expect(
      (await api(server, owner, "GET", `${PROJECTS}/${P}/deleted-environments`))
        .body,
    ).toEqual([]);
    expect(await ingest(key.secret)).toBe(200);
    expect(await ingest(hand.secret)).toBe(401);
    expectError(
      await api(server, owner, "POST", `${base}/${E}/restore`, {}),
      404,
      "NOT_FOUND",
    );
    expect(await auditOf(E, "cancelled")).toHaveLength(1);

    // --- delete again, "Delete now"
    expect((await api(server, owner, "DELETE", `${base}/${E}`)).status).toBe(
      200,
    );
    const purge = await api(server, owner, "POST", `${base}/${E}/purge`, {});
    expect(purgeNowResultSchema.parse(purge.body)).toEqual({ purging: true });
    const expedited = await auditOf(E, "expedited");
    expect(expedited).toHaveLength(1);
    expect(expedited[0]).toMatchObject({
      scope: "environment",
      project_id: P,
      environment_id: E,
      requested_by: ownerId,
    });
    // The purge runs in the background: while the environment exists the restore is refused (409)
    // and the list says `purging`; once the sweep removed it, it is a 404 and an empty list.
    // The purge runs in the background (`kickPurgeSweep`) and may finish before this read. Only
    // when the target still exists is the 409 branch below exercised; if the sweep won the race the
    // lenient branch runs (404 or 409). The sweep itself is asserted afterwards in any case.
    const lateRestore = await api(
      server,
      owner,
      "POST",
      `${base}/${E}/restore`,
      {},
    );
    const latePending = z
      .array(pendingDeletionSchema)
      .parse(
        (
          await api(
            server,
            owner,
            "GET",
            `${PROJECTS}/${P}/deleted-environments`,
          )
        ).body,
      );
    if ((await envRow(E)) !== undefined) {
      expectError(lateRestore, 409, "CONFLICT");
      expect(latePending).toMatchObject([{ id: E, purging: true }]);
    } else {
      expect([404, 409]).toContain(lateRestore.status);
    }
    expect((await envRowsOf(P)).filter((e) => e.id !== E)).toEqual(
      defaultsBefore,
    );

    // --- the sweep
    await runTaskUntil(
      server,
      "purge:sweep",
      async () => (await envRow(E)) === undefined,
    );
    expect(await envRow(E)).toBeUndefined();
    expect(await keyRowsOf(E)).toEqual([]);
    const purged = await auditOf(E, "purged");
    expect(purged.length).toBeGreaterThan(0);
    expect(purged.at(-1)?.complete).toBe(true);
    expect(
      purged.every(
        (r) =>
          r.scope === "environment" &&
          r.project_id === P &&
          r.requested_by === ownerId,
      ),
    ).toBe(true);
    expect(
      purged.reduce((n, r) => n + (r.row_counts.evidence_event ?? 0), 0),
    ).toBeGreaterThan(0);
    expect(await auditOf(E, "requested")).toHaveLength(2);
    expect(await auditOf(E, "cancelled")).toHaveLength(1);
    expect(await auditOf(E, "expedited")).toHaveLength(1);
    // read back
    expectError(
      await api(server, owner, "GET", `${base}/${E}/settings`),
      404,
      "NOT_FOUND",
    );
    expectError(
      await api(server, owner, "GET", `${base}/${E}/pending-impact`),
      404,
      "NOT_FOUND",
    );
    expectError(
      await api(server, owner, "POST", `${base}/${E}/purge`, {}),
      404,
      "NOT_FOUND",
    );
    expectError(
      await api(server, owner, "POST", `${base}/${E}/restore`, {}),
      404,
      "NOT_FOUND",
    );
    expect(
      (await api(server, owner, "GET", `${PROJECTS}/${P}/deleted-environments`))
        .body,
    ).toEqual([]);
    // siblings and the other tenant are as they were
    expect(await envRowsOf(P)).toEqual(defaultsBefore);
    expect(await snapshotTenant(admin, world.B.tenant.tenantId)).toEqual(
      bBefore,
    );
  }, 240_000);

  function adminCredential(): Credential {
    return { cookie: world.A.cookies.admin };
  }

  it("the project of a pending environment is deleted: restore and purge answer 409 and write nothing", async () => {
    const owner = ownerOf(world);
    const { id: P, envs } = await newProject(
      world,
      server,
      "Env Parent Deleted",
    );
    const dev = envs[0];
    if (dev === undefined) throw new Error("no environment");
    const base = `${PROJECTS}/${P}/environments/${dev.id}`;
    expect((await api(server, owner, "DELETE", base)).status).toBe(200);
    expect(
      (await api(server, owner, "DELETE", `${PROJECTS}/${P}`)).status,
    ).toBe(200);
    await settlePurge(world.A.tenant.tenantId);
    const before = await snapshotTenant(admin, world.A.tenant.tenantId);
    const audit =
      await admin`select count(*)::int as n from purge_audit where tenant_id = ${world.A.tenant.tenantId}`;
    expectError(
      await api(server, owner, "POST", `${base}/restore`, {}),
      409,
      "CONFLICT",
      "restore",
    );
    expectError(
      await api(server, owner, "POST", `${base}/purge`, {}),
      409,
      "CONFLICT",
      "purge",
    );
    expect(await snapshotTenant(admin, world.A.tenant.tenantId)).toEqual(
      before,
    );
    expect(
      await admin`select count(*)::int as n from purge_audit where tenant_id = ${world.A.tenant.tenantId}`,
    ).toEqual(audit);
    // a live environment of a deleted project: delete is 404
    const sibling = envs[1];
    if (sibling === undefined) throw new Error("no sibling");
    expectError(
      await api(
        server,
        owner,
        "DELETE",
        `${PROJECTS}/${P}/environments/${sibling.id}`,
      ),
      404,
      "NOT_FOUND",
    );
  }, 120_000);

  it("a grace period that is over refuses the restore with 409 and writes nothing", async () => {
    const owner = ownerOf(world);
    const { id: P, envs } = await newProject(world, server, "Env Late");
    const dev = envs[0];
    if (dev === undefined) throw new Error("no environment");
    const base = `${PROJECTS}/${P}/environments/${dev.id}`;
    expect((await api(server, owner, "DELETE", base)).status).toBe(200);
    // the test sets the time; the 7 days are in the database
    await admin`update environment set deleted_at = now() - interval '8 days' where id = ${dev.id}`;
    const before = await snapshotTenant(admin, world.A.tenant.tenantId);
    expectError(
      await api(server, owner, "POST", `${base}/restore`, {}),
      409,
      "CONFLICT",
    );
    expect(await snapshotTenant(admin, world.A.tenant.tenantId)).toEqual(
      before,
    );
    expect(await auditOf(dev.id, "cancelled")).toEqual([]);
  }, 60_000);

  it("settings with a plan limit: above the limit and null are refused (409), the limit itself is saved", async () => {
    const owner = ownerOf(limitedWorld);
    const t = limitedWorld.A.tenant;
    const path = `${PROJECTS}/${t.projectId}/environments/${t.environmentId}/settings`;
    const before = await envRow(t.environmentId);
    const over = expectError(
      await api(limited, owner, "PATCH", path, { ledgerRetentionDays: 31 }),
      409,
      "LIMIT_EXCEEDED",
    );
    expect(over.data).toEqual({
      code: "limit_reached",
      limit: "retention.max_days",
      max: 30,
    });
    const forever = expectError(
      await api(limited, owner, "PATCH", path, { ledgerRetentionDays: null }),
      409,
      "LIMIT_EXCEEDED",
    );
    expect(forever.data).toEqual({
      code: "limit_reached",
      limit: "retention.max_days",
      max: 30,
    });
    expect(await envRow(t.environmentId)).toEqual(before);
    const ok = await api(limited, owner, "PATCH", path, {
      ledgerRetentionDays: 30,
    });
    expect(ok.body).toEqual({ ledgerRetentionDays: 30 });
    expect((await envRow(t.environmentId))?.ledger_retention_days).toBe(30);
    // a new environment takes the limit as its retention
    const created = environmentSchema.parse(
      (
        await api(
          limited,
          owner,
          "POST",
          `${PROJECTS}/${t.projectId}/environments`,
          { name: "Capped" },
        )
      ).body,
    );
    expect(created.ledgerRetentionDays).toBe(30);
    expect((await envRow(created.id))?.ledger_retention_days).toBe(30);
    // the limit is checked after the existence of the environment
    expectError(
      await api(
        limited,
        owner,
        "PATCH",
        `${PROJECTS}/${t.projectId}/environments/env-missing/settings`,
        {
          ledgerRetentionDays: 31,
        },
      ),
      404,
      "NOT_FOUND",
    );
  }, 60_000);
});

describe("environments: roles", () => {
  const base = (p: string): string => `${PROJECTS}/${p}/environments`;
  const credentialNamed = (name: string): Credential => {
    const c = apiCredentials(world.A).find((x) => x.name === name)?.credential;
    if (!c) throw new Error(name);
    return c;
  };

  it("every credential of the organization lists the environments and reads the settings", async () => {
    const t = world.A.tenant;
    for (const { name, credential } of apiCredentials(world.A)) {
      const list = await api(server, credential, "GET", base(t.projectId));
      expect(list.status, name).toBe(200);
      const settings = await api(
        server,
        credential,
        "GET",
        `${base(t.projectId)}/${t.environmentId}/settings`,
      );
      expect(settings.status, name).toBe(200);
    }
  });

  it.each([
    ["cookie:owner", 200],
    ["cookie:admin", 200],
    ["cookie:member", 200],
    ["cookie:viewer", 403],
    ["service-key:admin", 200],
    ["service-key:member", 200],
    ["service-key:viewer", 403],
    ["personal-token:owner", 200],
  ] as const)("create: %s -> %i", async (name, status) => {
    const t = world.A.tenant;
    const before = await snapshotTenant(admin, t.tenantId);
    const res = await api(
      server,
      credentialNamed(name),
      "POST",
      base(t.projectId),
      { name: `By ${name}` },
    );
    if (status === 200) {
      expect(res.status, JSON.stringify(res.body)).toBe(200);
      const e = environmentSchema.parse(res.body);
      expect(await envRow(e.id)).toMatchObject({
        name: `By ${name}`,
        project_id: t.projectId,
      });
    } else {
      expectError(res, 403, "FORBIDDEN", name);
      expect(await snapshotTenant(admin, t.tenantId)).toEqual(before);
    }
  });

  it.each([
    ["cookie:owner", 200],
    ["cookie:admin", 200],
    ["cookie:member", 403],
    ["cookie:viewer", 403],
    ["service-key:admin", 200],
    ["service-key:member", 403],
    ["service-key:viewer", 403],
    ["personal-token:owner", 200],
  ] as const)("rename and settings update: %s -> %i", async (name, status) => {
    const t = world.A.tenant;
    const { envs } = await newProject(world, server, `Roles ${name}`);
    const target = envs[0];
    if (target === undefined) throw new Error("no environment");
    const path = `${base(target.project_id)}/${target.id}`;
    const before = await snapshotTenant(admin, t.tenantId);
    const rename = await api(server, credentialNamed(name), "PATCH", path, {
      name: "Renamed",
    });
    const settings = await api(
      server,
      credentialNamed(name),
      "PATCH",
      `${path}/settings`,
      { ledgerRetentionDays: 7 },
    );
    if (status === 200) {
      expect(rename.status, JSON.stringify(rename.body)).toBe(200);
      expect(settings.status, JSON.stringify(settings.body)).toBe(200);
      expect(await envRow(target.id)).toMatchObject({
        name: "Renamed",
        slug: "dev",
        ledger_retention_days: 7,
      });
    } else {
      expectError(rename, 403, "FORBIDDEN", `rename ${name}`);
      expectError(settings, 403, "FORBIDDEN", `settings ${name}`);
      expect(await snapshotTenant(admin, t.tenantId)).toEqual(before);
    }
  });

  // Routes of audience `internal`: sessions of owner or admin only, every key gets 403.
  const INTERNAL: [
    "delete" | "delete-impact" | "pending-impact" | "restore" | "purge",
    "GET" | "POST" | "DELETE",
    string,
  ][] = [
    ["delete", "DELETE", ""],
    ["delete-impact", "GET", "/delete-impact"],
    ["pending-impact", "GET", "/pending-impact"],
    ["restore", "POST", "/restore"],
    ["purge", "POST", "/purge"],
  ];
  it.each(INTERNAL)(
    "%s: member, viewer and every key get 403 and nothing changes",
    async (label, method, suffix) => {
      const { id: P, envs } = await newProject(
        world,
        server,
        `Internal ${label}`,
      );
      const [live, pending] = envs;
      if (live === undefined || pending === undefined)
        throw new Error("no environments");
      expect(
        (
          await api(
            server,
            ownerOf(world),
            "DELETE",
            `${base(P)}/${pending.id}`,
          )
        ).status,
      ).toBe(200);
      const target =
        label === "delete" || label === "delete-impact" ? live : pending;
      await settlePurge(world.A.tenant.tenantId);
      const before = await snapshotTenant(admin, world.A.tenant.tenantId);
      const body = method === "POST" ? {} : undefined;
      for (const { name, credential } of apiCredentials(world.A).filter(
        (c) => c.name !== "cookie:owner" && c.name !== "cookie:admin",
      )) {
        expectError(
          await api(
            server,
            credential,
            method,
            `${base(P)}/${target.id}${suffix}`,
            body,
          ),
          403,
          "FORBIDDEN",
          name,
        );
      }
      expect(await snapshotTenant(admin, world.A.tenant.tenantId)).toEqual(
        before,
      );
    },
    60_000,
  );

  it("deleted-environments: member, viewer and every key get 403", async () => {
    const t = world.A.tenant;
    for (const { name, credential } of apiCredentials(world.A).filter(
      (c) => c.name !== "cookie:owner" && c.name !== "cookie:admin",
    )) {
      expectError(
        await api(
          server,
          credential,
          "GET",
          `${PROJECTS}/${t.projectId}/deleted-environments`,
        ),
        403,
        "FORBIDDEN",
        name,
      );
    }
  });
});

describe("environments: another organization", () => {
  const cases = [
    ["list", "GET", "", undefined],
    ["create", "POST", "", { name: "Hijack" }],
    ["rename", "PATCH", "/{e}", { name: "Hijack" }],
    ["delete", "DELETE", "/{e}", undefined],
    ["delete-impact", "GET", "/{e}/delete-impact", undefined],
    ["pending-impact", "GET", "/{e}/pending-impact", undefined],
    ["restore", "POST", "/{e}/restore", {}],
    ["purge", "POST", "/{e}/purge", {}],
    ["settings.get", "GET", "/{e}/settings", undefined],
    ["settings.update", "PATCH", "/{e}/settings", { ledgerRetentionDays: 5 }],
  ] as const;

  it.each(cases)(
    "%s on B's project and environment answers 404 and changes nothing",
    async (label, method, suffix, body) => {
      const B = world.B.tenant;
      const A = world.A.tenant;
      const aBefore = await snapshotTenant(admin, A.tenantId);
      const bBefore = await snapshotTenant(admin, B.tenantId);
      const path = `${PROJECTS}/${B.projectId}/environments${suffix.replace("{e}", B.environmentId)}`;
      expectError(
        await api(server, ownerOf(world), method, path, body),
        404,
        "NOT_FOUND",
        label,
      );
      expect(await snapshotTenant(admin, A.tenantId)).toEqual(aBefore);
      expect(await snapshotTenant(admin, B.tenantId)).toEqual(bBefore);
    },
  );

  it("B's environment id under A's project answers 404 too", async () => {
    const B = world.B.tenant;
    const A = world.A.tenant;
    const bBefore = await snapshotTenant(admin, B.tenantId);
    const aBefore = await snapshotTenant(admin, A.tenantId);
    for (const [method, suffix, body] of [
      ["PATCH", "", { name: "Hijack" }],
      ["DELETE", "", undefined],
      ["GET", "/settings", undefined],
      ["PATCH", "/settings", { ledgerRetentionDays: 5 }],
    ] as const) {
      const res = await api(
        server,
        ownerOf(world),
        method,
        `${PROJECTS}/${A.projectId}/environments/${B.environmentId}${suffix}`,
        body,
      );
      expectError(res, 404, "NOT_FOUND", `${method} ${suffix}`);
    }
    expect(await snapshotTenant(admin, B.tenantId)).toEqual(bBefore);
    expect(await snapshotTenant(admin, A.tenantId)).toEqual(aBefore);
  });
});

describe("environments: invalid input", () => {
  const long = "x".repeat(41);
  it.each([
    ["create: empty name", "POST", "", { name: "" }],
    ["create: 41 characters", "POST", "", { name: long }],
    ["create: no letters or digits", "POST", "", { name: "!!!" }],
    ["create: wrong type", "POST", "", { name: 1 }],
    ["create: missing name", "POST", "", {}],
    ["rename: empty name", "PATCH", "/{e}", { name: "  " }],
    ["rename: 41 characters", "PATCH", "/{e}", { name: long }],
    ["settings: missing field", "PATCH", "/{e}/settings", {}],
    ["settings: 0", "PATCH", "/{e}/settings", { ledgerRetentionDays: 0 }],
    ["settings: 3651", "PATCH", "/{e}/settings", { ledgerRetentionDays: 3651 }],
    ["settings: 1.5", "PATCH", "/{e}/settings", { ledgerRetentionDays: 1.5 }],
    [
      "settings: string",
      "PATCH",
      "/{e}/settings",
      { ledgerRetentionDays: "7" },
    ],
  ] as const)(
    "%s answers 400 VALIDATION and changes nothing",
    async (label, method, suffix, body) => {
      const t = world.A.tenant;
      const before = await snapshotTenant(admin, t.tenantId);
      const path = `${PROJECTS}/${t.projectId}/environments${suffix.replace("{e}", t.environmentId)}`;
      expectError(
        await api(server, ownerOf(world), method, path, body),
        400,
        "VALIDATION",
        label,
      );
      expect(await snapshotTenant(admin, t.tenantId)).toEqual(before);
    },
  );

  it("unauthenticated callers get 401", async () => {
    const t = world.A.tenant;
    const res = await fetch(
      `${server.baseUrl}${PROJECTS}/${t.projectId}/environments`,
    );
    expect(res.status).toBe(401);
    expect(errorSchema.parse(await res.json()).code).toBe("UNAUTHORIZED");
  });
});
