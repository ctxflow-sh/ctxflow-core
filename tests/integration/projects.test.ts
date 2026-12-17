/**
 * Projects: the life of a project through the API (create, read, rename, settings, delete, restore,
 * "Delete now", purge sweep) and the error tables (roles, another organization, invalid input).
 * Written from `catalogue/projects-environments.md` and the contract (`shared/contract/projects.ts`).
 */
import postgres from "postgres";
import { z } from "zod";
import { afterAll, beforeAll, describe, expect, inject, it } from "vitest";
import { postTraces, runTaskUntil, startServer } from "./harness.ts";
import type { RunningServer } from "./harness.ts";
import {
  allCredentials,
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
import { projectSettingsSchema } from "../../shared/tenancy";
import { environmentRowSchema } from "../../shared/environment-status";

const DAY_MS = 86_400_000;

let admin: postgres.Sql;
let server: RunningServer;
/** Server with `projects.max` 2 and `retention.max_days` 20. */
let limited: RunningServer;
let world: World;
let limitedWorld: World;

beforeAll(async () => {
  admin = postgres(inject("adminUrl"));
  server = await startServer();
  limited = await startServer({
    CTXFLOW_LIMITS_PROJECTS_MAX: "2",
    CTXFLOW_LIMITS_RETENTION_MAX_DAYS: "20",
  });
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
  expect(body.status, label).toBe(status);
  return body;
}

const ownerOf = (w: World): Credential => ({ cookie: w.A.cookies.owner });
const adminOf = (w: World): Credential => ({ cookie: w.A.cookies.admin });
const PROJECTS = "/api/v1/projects";

interface ProjectRow {
  id: string;
  tenant_id: string;
  name: string;
  slug: string;
  kind: string;
  store_text: boolean;
  text_retention_days: number;
  created_at: Date;
  deleted_at: Date | null;
}

interface EnvRow {
  id: string;
  name: string;
  slug: string;
  project_id: string;
  tenant_id: string;
  created_at: Date;
  deleted_at: Date | null;
  ledger_retention_days: number | null;
  ignored_attributes: unknown;
}

interface KeyRow {
  id: string;
  environment_id: string;
  revoked_at: Date | null;
}

interface AuditRow {
  event: string;
  scope: string;
  project_id: string | null;
  environment_id: string | null;
  requested_by: string | null;
  requested_at: Date | null;
  purged_at: Date | null;
  complete: boolean;
  row_counts: Record<string, number>;
}

const projectRow = async (id: string): Promise<ProjectRow | undefined> =>
  (
    await admin<
      ProjectRow[]
    >`select id, tenant_id, name, slug, kind, store_text, text_retention_days, created_at, deleted_at from project where id = ${id}`
  )[0];

const envRows = (projectId: string): Promise<EnvRow[]> =>
  admin<
    EnvRow[]
  >`select id, name, slug, project_id, tenant_id, created_at, deleted_at, ledger_retention_days, ignored_attributes from environment where project_id = ${projectId} order by created_at`;

const keyRows = (projectId: string): Promise<KeyRow[]> =>
  admin<
    KeyRow[]
  >`select id, environment_id, revoked_at from api_key where project_id = ${projectId} order by id`;

const auditRows = (
  tenantId: string,
  projectId: string,
  event?: string,
): Promise<AuditRow[]> =>
  admin<AuditRow[]>`
    select event, scope, project_id, environment_id, requested_by, requested_at, purged_at, complete, row_counts
    from purge_audit
    where tenant_id = ${tenantId} and project_id = ${projectId}
      and (${event ?? null}::text is null or event = ${event ?? ""})
    order by coalesce(purged_at, requested_at), event`;

const countProjects = async (tenantId: string): Promise<number> =>
  (
    await admin<
      { n: number }[]
    >`select count(*)::int as n from project where tenant_id = ${tenantId}`
  )[0]?.n ?? -1;

const ONE_SPAN = {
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
              name: "projects-it",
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

const ingest = async (secret: string, body: unknown): Promise<number> =>
  (await postTraces(server, secret, body)).status;

const keySchema = z.object({ id: z.string(), secret: z.string() });

async function mintKey(
  projectId: string,
  environmentId: string,
  name: string,
): Promise<{ id: string; secret: string }> {
  const res = await api(
    server,
    ownerOf(world),
    "POST",
    `${PROJECTS}/${projectId}/environments/${environmentId}/api-keys`,
    { name },
  );
  expect(res.status, JSON.stringify(res.body)).toBe(200);
  return keySchema.parse(res.body);
}

describe("project lifecycle", () => {
  it("create -> rename -> settings -> delete -> restore -> delete -> Delete now -> purge sweep", async () => {
    const A = world.A.tenant;
    const B = world.B.tenant;
    const owner = ownerOf(world);
    const ownerId = world.A.userIds.owner;
    const bBefore = await snapshotTenant(admin, B.tenantId);
    const seedBefore = await projectRow(A.projectId);

    // --- create: response, rows, read back
    const auditBefore = (
      await admin<
        { n: number }[]
      >`select count(*)::int as n from purge_audit where tenant_id = ${A.tenantId}`
    )[0]?.n;
    const created = await api(server, owner, "POST", PROJECTS, {
      name: "  Alpha Project  ",
    });
    expect(created.status, JSON.stringify(created.body)).toBe(200);
    const project = projectSchema.parse(created.body);
    expect(project).toMatchObject({
      tenantId: A.tenantId,
      name: "Alpha Project",
      slug: "alpha-project",
      kind: "standard",
      storeText: true,
      deletedAt: null,
    });
    const P = project.id;
    const row = await projectRow(P);
    expect(row).toMatchObject({
      tenant_id: A.tenantId,
      name: "Alpha Project",
      slug: "alpha-project",
      kind: "standard",
      store_text: true,
      deleted_at: null,
    });
    expect(row?.created_at.toISOString()).toBe(project.createdAt);
    // No plan limit: the default text retention is 30 days.
    expect(row?.text_retention_days).toBe(30);
    expect(project.textRetentionDays).toBe(30);
    const envs = await envRows(P);
    expect(envs.map((e) => [e.name, e.slug])).toEqual([
      ["Development", "dev"],
      ["Staging", "staging"],
      ["Production", "prod"],
    ]);
    for (const e of envs) {
      expect(e).toMatchObject({
        tenant_id: A.tenantId,
        deleted_at: null,
        ledger_retention_days: null,
        ignored_attributes: {},
      });
    }
    expect(new Set(envs.map((e) => e.created_at.getTime())).size).toBe(3);
    expect(await keyRows(P)).toEqual([]);
    expect(
      (
        await admin<
          { n: number }[]
        >`select count(*)::int as n from purge_audit where tenant_id = ${A.tenantId}`
      )[0]?.n,
    ).toBe(auditBefore);
    // other projects, other tenants unchanged
    expect(await projectRow(A.projectId)).toEqual(seedBefore);
    expect(await snapshotTenant(admin, B.tenantId)).toEqual(bBefore);

    const listed = z
      .array(projectSchema)
      .parse((await api(server, owner, "GET", PROJECTS)).body);
    expect(listed[0]).toEqual(project);
    expect(listed.map((p) => p.id)).toContain(A.projectId);
    expect(
      projectSchema.parse(
        (await api(server, owner, "GET", `${PROJECTS}/${P}`)).body,
      ),
    ).toEqual(project);
    const envList = z
      .array(environmentRowSchema)
      .parse(
        (await api(server, owner, "GET", `${PROJECTS}/${P}/environments`)).body,
      );
    expect(envList.map((e) => e.slug)).toEqual(["dev", "staging", "prod"]);
    expect(envList.map((e) => e.id)).toEqual(envs.map((e) => e.id));
    const [dev, staging, prod] = envs;
    if (dev === undefined || staging === undefined || prod === undefined) {
      throw new Error("three environments expected");
    }
    for (const e of envs) {
      const s = await api(
        server,
        owner,
        "GET",
        `${PROJECTS}/${P}/environments/${e.id}/settings`,
      );
      expect(s.body).toEqual({ ledgerRetentionDays: null });
    }

    // --- name conflict: nothing is written
    const conflictBefore = await countProjects(A.tenantId);
    expectError(
      await api(server, owner, "POST", PROJECTS, { name: "Alpha Project" }),
      409,
      "CONFLICT",
    );
    expect(await countProjects(A.tenantId)).toBe(conflictBefore);

    // --- rename: the slug is stable; no uniqueness check on rename
    const renamed = await api(server, owner, "PATCH", `${PROJECTS}/${P}`, {
      name: "  Alpha Renamed ",
    });
    expect(renamed.status, JSON.stringify(renamed.body)).toBe(200);
    expect(projectSchema.parse(renamed.body)).toEqual({
      ...project,
      name: "Alpha Renamed",
    });
    const afterRename = await projectRow(P);
    expect(afterRename).toEqual({ ...row, name: "Alpha Renamed" });
    expect((await envRows(P)).map((e) => [e.id, e.deleted_at, e.name])).toEqual(
      envs.map((e) => [e.id, null, e.name]),
    );
    // another project may already hold the name: the rename succeeds
    const dup = await api(server, owner, "PATCH", `${PROJECTS}/${P}`, {
      name: "world-a",
    });
    expect(projectSchema.parse(dup.body)).toMatchObject({
      name: "world-a",
      slug: "alpha-project",
    });
    expect(
      projectSchema.parse(
        (
          await api(server, owner, "PATCH", `${PROJECTS}/${P}`, {
            name: "Alpha Renamed",
          })
        ).body,
      ).slug,
    ).toBe("alpha-project");
    expect(
      projectSchema.parse(
        (await api(server, owner, "GET", `${PROJECTS}/${P}`)).body,
      ),
    ).toMatchObject({ name: "Alpha Renamed", slug: "alpha-project" });

    // --- settings: only the fields given change
    const s1 = await api(server, owner, "PATCH", `${PROJECTS}/${P}/settings`, {
      storeText: false,
      textRetentionDays: 10,
    });
    expect(projectSettingsSchema.parse(s1.body)).toEqual({
      storeText: false,
      textRetentionDays: 10,
    });
    expect(await projectRow(P)).toMatchObject({
      store_text: false,
      text_retention_days: 10,
      name: "Alpha Renamed",
      slug: "alpha-project",
    });
    const s2 = await api(server, owner, "PATCH", `${PROJECTS}/${P}/settings`, {
      storeText: true,
    });
    expect(projectSettingsSchema.parse(s2.body)).toEqual({
      storeText: true,
      textRetentionDays: 10,
    });
    expect(
      projectSchema.parse(
        (await api(server, owner, "GET", `${PROJECTS}/${P}`)).body,
      ),
    ).toMatchObject({ storeText: true, textRetentionDays: 10 });
    expect(await envRows(P)).toHaveLength(3);

    // --- keys and data: dev has an active key and a key revoked by hand, prod has one key
    const devKey = await mintKey(P, dev.id, "dev-key");
    const handKey = await mintKey(P, dev.id, "dev-hand");
    const prodKey = await mintKey(P, prod.id, "prod-key");
    const stagingKey = await mintKey(P, staging.id, "staging-key");
    const revokedByHand = await api(
      server,
      owner,
      "POST",
      `${PROJECTS}/${P}/environments/${dev.id}/api-keys/${handKey.id}/revoke`,
      {},
    );
    expect(revokedByHand.status).toBe(200);
    expect(await ingest(prodKey.secret, ONE_SPAN)).toBe(200);
    const handRevokedAt = (await keyRows(P)).find(
      (k) => k.id === handKey.id,
    )?.revoked_at;
    expect(handRevokedAt).not.toBeNull();

    // --- delete impact (live project), then delete `staging` on its own first
    const impact = deleteImpactSchema.parse(
      (await api(server, owner, "GET", `${PROJECTS}/${P}/delete-impact`)).body,
    );
    expect(impact).toMatchObject({
      projects: null,
      environments: 3,
      activeApiKeys: 3,
    });
    expect(impact.spans).toBeGreaterThan(0);
    expect(impact.lastIngestAt).not.toBeNull();
    const earlyDelete = await api(
      server,
      owner,
      "DELETE",
      `${PROJECTS}/${P}/environments/${staging.id}`,
    );
    expect(earlyDelete.status).toBe(200);
    const stagingDeletedAt = (await envRows(P)).find(
      (e) => e.id === staging.id,
    )?.deleted_at;
    expect(stagingDeletedAt).toBeInstanceOf(Date);

    // --- delete the project
    const deleted = await api(server, owner, "DELETE", `${PROJECTS}/${P}`);
    expect(deleted.status, JSON.stringify(deleted.body)).toBe(200);
    const result = deleteResultSchema.parse(deleted.body);
    expect(result.graceDays).toBe(7);
    const delRow = await projectRow(P);
    const T = delRow?.deleted_at;
    if (!T) throw new Error("project not marked deleted");
    expect(Date.parse(result.purgeAfter)).toBe(T.getTime() + 7 * DAY_MS);
    // environments: the ones live take T, the one deleted earlier keeps its time
    const envsDeleted = await envRows(P);
    expect(envsDeleted.find((e) => e.id === dev.id)?.deleted_at).toEqual(T);
    expect(envsDeleted.find((e) => e.id === prod.id)?.deleted_at).toEqual(T);
    expect(envsDeleted.find((e) => e.id === staging.id)?.deleted_at).toEqual(
      stagingDeletedAt,
    );
    // keys: revoked at T, except the one revoked by hand and the one of `staging`
    const keysDeleted = await keyRows(P);
    const revokedOf = (id: string): Date | null | undefined =>
      keysDeleted.find((k) => k.id === id)?.revoked_at;
    expect(revokedOf(devKey.id)).toEqual(T);
    expect(revokedOf(prodKey.id)).toEqual(T);
    expect(revokedOf(handKey.id)).toEqual(handRevokedAt);
    expect(revokedOf(stagingKey.id)).toEqual(stagingDeletedAt);
    // audit: one `requested` row of the project, by the owner
    const requested = await auditRows(A.tenantId, P, "requested");
    const projectRequested = requested.filter((r) => r.scope === "project");
    expect(projectRequested).toHaveLength(1);
    expect(projectRequested[0]).toMatchObject({
      environment_id: null,
      requested_by: ownerId,
    });
    expect(projectRequested[0]?.requested_at).toEqual(T);
    // not changed: the other project of the organization and the other tenant
    expect(await projectRow(A.projectId)).toEqual(seedBefore);
    expect(await snapshotTenant(admin, B.tenantId)).toEqual(bBefore);
    expect(await ingest(A.secret, ONE_SPAN)).toBe(200);

    // read back
    expectError(
      await api(server, owner, "GET", `${PROJECTS}/${P}`),
      404,
      "NOT_FOUND",
    );
    const listAfterDelete = z
      .array(projectSchema)
      .parse((await api(server, owner, "GET", PROJECTS)).body);
    expect(listAfterDelete.map((p) => p.id)).not.toContain(P);
    expectError(
      await api(server, owner, "GET", `${PROJECTS}/${P}/environments`),
      404,
      "NOT_FOUND",
    );
    expectError(
      await api(server, owner, "GET", `${PROJECTS}/${P}/delete-impact`),
      404,
      "NOT_FOUND",
    );
    expect(await ingest(devKey.secret, ONE_SPAN)).toBe(401);
    expect(await ingest(prodKey.secret, ONE_SPAN)).toBe(401);
    const pendingEnvs = z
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
    expect(new Set(pendingEnvs.map((e) => e.id))).toEqual(
      new Set([dev.id, staging.id, prod.id]),
    );
    expect(pendingEnvs.at(-1)).toMatchObject({
      id: staging.id,
      deletedAt: stagingDeletedAt?.toISOString(),
      purging: false,
    });
    for (const e of pendingEnvs) {
      expect(Date.parse(e.purgeAfter)).toBe(
        Date.parse(e.deletedAt) + 7 * DAY_MS,
      );
    }
    const pendingImpact = deleteImpactSchema.parse(
      (await api(server, owner, "GET", `${PROJECTS}/${P}/pending-impact`)).body,
    );
    // every deleted environment counts; the keys are those revoked at the project's own time
    expect(pendingImpact).toMatchObject({
      projects: null,
      environments: 3,
      activeApiKeys: 2,
    });
    // a second delete is a 404 and writes no audit row
    expectError(
      await api(server, owner, "DELETE", `${PROJECTS}/${P}`),
      404,
      "NOT_FOUND",
    );
    expect(
      (await auditRows(A.tenantId, P, "requested")).filter(
        (r) => r.scope === "project",
      ),
    ).toHaveLength(1);

    // --- restore: what this delete took comes back, nothing else
    const restored = await api(
      server,
      adminOf(world),
      "POST",
      `${PROJECTS}/${P}/restore`,
      {},
    );
    expect(restoreResultSchema.parse(restored.body)).toEqual({
      restored: true,
    });
    expect((await projectRow(P))?.deleted_at).toBeNull();
    const envsRestored = await envRows(P);
    expect(envsRestored.find((e) => e.id === dev.id)?.deleted_at).toBeNull();
    expect(envsRestored.find((e) => e.id === prod.id)?.deleted_at).toBeNull();
    expect(envsRestored.find((e) => e.id === staging.id)?.deleted_at).toEqual(
      stagingDeletedAt,
    );
    const keysRestored = await keyRows(P);
    const revokedNow = (id: string): Date | null | undefined =>
      keysRestored.find((k) => k.id === id)?.revoked_at;
    expect(revokedNow(devKey.id)).toBeNull();
    expect(revokedNow(prodKey.id)).toBeNull();
    expect(revokedNow(handKey.id)).toEqual(handRevokedAt);
    expect(revokedNow(stagingKey.id)).toEqual(stagingDeletedAt);
    const cancelled = await auditRows(A.tenantId, P, "cancelled");
    expect(cancelled).toHaveLength(1);
    expect(cancelled[0]).toMatchObject({
      scope: "project",
      environment_id: null,
      requested_by: world.A.userIds.admin,
    });
    expect(
      (await auditRows(A.tenantId, P, "requested")).filter(
        (r) => r.scope === "project",
      ),
    ).toHaveLength(1);
    // read back
    expect(
      projectSchema.parse(
        (await api(server, owner, "GET", `${PROJECTS}/${P}`)).body,
      ),
    ).toMatchObject({ id: P, deletedAt: null });
    expect(
      z
        .array(projectSchema)
        .parse((await api(server, owner, "GET", PROJECTS)).body)
        .map((p) => p.id),
    ).toContain(P);
    expect(
      z
        .array(environmentRowSchema)
        .parse(
          (await api(server, owner, "GET", `${PROJECTS}/${P}/environments`))
            .body,
        )
        .map((e) => e.id),
    ).toEqual([dev.id, prod.id]);
    expect(
      z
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
        )
        .map((e) => e.id),
    ).toEqual([staging.id]);
    expect(await ingest(prodKey.secret, ONE_SPAN)).toBe(200);
    expect(await ingest(devKey.secret, ONE_SPAN)).toBe(200);
    expect(await ingest(handKey.secret, ONE_SPAN)).toBe(401);
    expect(await ingest(stagingKey.secret, ONE_SPAN)).toBe(401);
    // restoring again: no longer pending, nothing is written
    expectError(
      await api(server, owner, "POST", `${PROJECTS}/${P}/restore`, {}),
      404,
      "NOT_FOUND",
    );
    expect(await auditRows(A.tenantId, P, "cancelled")).toHaveLength(1);

    // --- delete again, then "Delete now"
    expect(
      (await api(server, owner, "DELETE", `${PROJECTS}/${P}`)).status,
    ).toBe(200);
    const purge = await api(
      server,
      adminOf(world),
      "POST",
      `${PROJECTS}/${P}/purge`,
      {},
    );
    expect(purgeNowResultSchema.parse(purge.body)).toEqual({ purging: true });
    const expedited = await auditRows(A.tenantId, P, "expedited");
    expect(expedited).toHaveLength(1);
    expect(expedited[0]).toMatchObject({
      scope: "project",
      environment_id: null,
      requested_by: world.A.userIds.admin,
    });
    // cannot be undone. The purge runs in the background: while the project exists the restore is
    // refused (409) and its environments say `purging`; once the sweep removed it, it is a 404.
    // The purge runs in the background (`kickPurgeSweep`) and may finish before this read. Only
    // when the target still exists is the 409 branch below exercised; if the sweep won the race the
    // lenient branch runs (404 or 409). The sweep itself is asserted afterwards in any case.
    const lateRestore = await api(
      server,
      owner,
      "POST",
      `${PROJECTS}/${P}/restore`,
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
    const latePendingImpact = await api(
      server,
      owner,
      "GET",
      `${PROJECTS}/${P}/pending-impact`,
    );
    if ((await projectRow(P)) !== undefined) {
      expectError(lateRestore, 409, "CONFLICT");
      expect(latePending.every((e) => e.purging)).toBe(true);
      expect(latePendingImpact.status).toBe(200);
    } else {
      expect([404, 409]).toContain(lateRestore.status);
    }
    expectError(
      await api(server, owner, "GET", `${PROJECTS}/${P}`),
      404,
      "NOT_FOUND",
    );

    // --- the sweep removes it
    await runTaskUntil(
      server,
      "purge:sweep",
      async () => (await projectRow(P)) === undefined,
    );
    expect(await projectRow(P)).toBeUndefined();
    expect(await envRows(P)).toEqual([]);
    expect(await keyRows(P)).toEqual([]);
    const purged = await auditRows(A.tenantId, P, "purged");
    expect(purged.length).toBeGreaterThan(0);
    expect(purged.some((r) => r.scope === "project" && r.complete)).toBe(true);
    for (const e of [dev, staging, prod]) {
      const envPurged = purged.filter((r) => r.environment_id === e.id);
      expect(envPurged.at(-1)?.complete, e.slug).toBe(true);
      expect(envPurged.every((r) => r.requested_by === ownerId)).toBe(true);
    }
    const spanEvents = purged.reduce(
      (n, r) => n + (r.row_counts.evidence_event ?? 0),
      0,
    );
    expect(spanEvents).toBeGreaterThan(0);
    // the audit of the earlier steps stays
    // `staging` on its own, the project, and the project again after the restore
    expect(await auditRows(A.tenantId, P, "requested")).toHaveLength(3);
    expect(await auditRows(A.tenantId, P, "cancelled")).toHaveLength(1);
    expect(await auditRows(A.tenantId, P, "expedited")).toHaveLength(1);
    // read back: every route of the project is a 404
    for (const [method, path] of [
      ["GET", ""],
      ["GET", "/pending-impact"],
      ["POST", "/purge"],
      ["POST", "/restore"],
    ] as const) {
      expectError(
        await api(
          server,
          owner,
          method,
          `${PROJECTS}/${P}${path}`,
          method === "POST" ? {} : undefined,
        ),
        404,
        "NOT_FOUND",
        `${method} ${path}`,
      );
    }
    // others untouched
    expect(await projectRow(A.projectId)).toEqual(seedBefore);
    expect(await snapshotTenant(admin, B.tenantId)).toEqual(bBefore);
    expect(await ingest(A.secret, ONE_SPAN)).toBe(200);
  }, 240_000);

  it("limits: projects.max counts live and pending projects, retention.max_days caps the text retention", async () => {
    const A = limitedWorld.A.tenant;
    const owner = ownerOf(limitedWorld);
    const call = (
      method: "GET" | "POST" | "PATCH" | "DELETE",
      path: string,
      body?: unknown,
    ) => api(limited, owner, method, path, body);
    // seeded project + one created = the limit of 2
    const second = await call("POST", PROJECTS, { name: "Second" });
    expect(second.status, JSON.stringify(second.body)).toBe(200);
    const secondProject = projectSchema.parse(second.body);
    // the default text retention (30) is capped by the plan limit (20)
    expect(secondProject.textRetentionDays).toBe(20);
    const refused = expectError(
      await call("POST", PROJECTS, { name: "Third" }),
      409,
      "LIMIT_EXCEEDED",
    );
    expect(refused.data).toEqual({
      code: "limit_reached",
      limit: "projects.max",
      max: 2,
    });
    expect(await countProjects(A.tenantId)).toBe(2);
    // a project in its grace period still counts
    expect(
      (await call("DELETE", `${PROJECTS}/${secondProject.id}`)).status,
    ).toBe(200);
    expectError(
      await call("POST", PROJECTS, { name: "Third" }),
      409,
      "LIMIT_EXCEEDED",
    );
    expect(await countProjects(A.tenantId)).toBe(2);
    // restoring it never goes over the limit
    expect(
      (await call("POST", `${PROJECTS}/${secondProject.id}/restore`, {}))
        .status,
    ).toBe(200);
    // retention above the limit is refused and writes nothing
    const before = await projectRow(secondProject.id);
    const over = expectError(
      await call("PATCH", `${PROJECTS}/${secondProject.id}/settings`, {
        textRetentionDays: 21,
      }),
      409,
      "LIMIT_EXCEEDED",
    );
    expect(over.data).toEqual({
      code: "limit_reached",
      limit: "retention.max_days",
      max: 20,
    });
    expect(await projectRow(secondProject.id)).toEqual(before);
    const ok = await call("PATCH", `${PROJECTS}/${secondProject.id}/settings`, {
      textRetentionDays: 20,
    });
    expect(projectSettingsSchema.parse(ok.body).textRetentionDays).toBe(20);
    // the environments of a new project take the ledger retention capped at the limit
    const envs = await envRows(secondProject.id);
    expect(envs.map((e) => e.ledger_retention_days)).toEqual([20, 20, 20]);
  }, 120_000);
});

describe("projects: roles", () => {
  const readers = (): ApiCase[] => [
    { label: "list", method: "GET", path: () => PROJECTS },
    { label: "get", method: "GET", path: (p) => `${PROJECTS}/${p}` },
    {
      label: "environments",
      method: "GET",
      path: (p) => `${PROJECTS}/${p}/environments`,
    },
  ];

  interface ApiCase {
    label: string;
    method: "GET" | "POST" | "PATCH" | "DELETE";
    path: (projectId: string) => string;
    body?: unknown;
  }

  it("every credential of the organization reads; the ingest key is refused (401)", async () => {
    const A = world.A;
    for (const c of readers()) {
      for (const { name, credential } of apiCredentials(A)) {
        const res = await api(
          server,
          credential,
          c.method,
          c.path(A.tenant.projectId),
        );
        expect(res.status, `${c.label} ${name}`).toBe(200);
      }
      for (const { name, credential } of allCredentials(A).filter(
        (x) => x.name === "ingest-key",
      )) {
        const res = await api(
          server,
          credential,
          c.method,
          c.path(A.tenant.projectId),
        );
        expectError(res, 401, "UNAUTHORIZED", `${c.label} ${name}`);
      }
    }
  });

  const DENIED = [
    "cookie:member",
    "cookie:viewer",
    "service-key:member",
    "service-key:viewer",
  ];
  const WRITES: ApiCase[] = [
    {
      label: "create",
      method: "POST",
      path: () => PROJECTS,
      body: { name: "Denied Create" },
    },
    {
      label: "rename",
      method: "PATCH",
      path: (p) => `${PROJECTS}/${p}`,
      body: { name: "Denied" },
    },
    {
      label: "settings",
      method: "PATCH",
      path: (p) => `${PROJECTS}/${p}/settings`,
      body: { storeText: false },
    },
  ];

  it.each(WRITES.map((w) => [w.label, w] as const))(
    "%s: member and viewer (cookie or key) get 403 and nothing changes",
    async (_label, c) => {
      const A = world.A;
      const before = await snapshotTenant(admin, A.tenant.tenantId);
      for (const { name, credential } of apiCredentials(A).filter((x) =>
        DENIED.includes(x.name),
      )) {
        const res = await api(
          server,
          credential,
          c.method,
          c.path(A.tenant.projectId),
          c.body,
        );
        expectError(res, 403, "FORBIDDEN", name);
      }
      expect(await snapshotTenant(admin, A.tenant.tenantId)).toEqual(before);
    },
  );

  it("an admin service key and a personal token may create, rename and change the settings", async () => {
    const A = world.A;
    for (const name of ["service-key:admin", "personal-token:owner"]) {
      const credential = apiCredentials(A).find(
        (c) => c.name === name,
      )?.credential;
      if (!credential) throw new Error(name);
      const created = await api(server, credential, "POST", PROJECTS, {
        name: `By ${name}`,
      });
      expect(created.status, `${name} ${JSON.stringify(created.body)}`).toBe(
        200,
      );
      const p = projectSchema.parse(created.body);
      expect(
        (
          await api(server, credential, "PATCH", `${PROJECTS}/${p.id}`, {
            name: `Renamed ${name}`,
          })
        ).status,
        name,
      ).toBe(200);
      expect(
        (
          await api(
            server,
            credential,
            "PATCH",
            `${PROJECTS}/${p.id}/settings`,
            { textRetentionDays: 5 },
          )
        ).status,
        name,
      ).toBe(200);
      expect(await projectRow(p.id)).toMatchObject({
        name: `Renamed ${name}`,
        text_retention_days: 5,
      });
    }
  });

  // Routes of audience `internal`: a session of owner or admin only, every key gets 403.
  const INTERNAL: ApiCase[] = [
    { label: "delete", method: "DELETE", path: (p) => `${PROJECTS}/${p}` },
    {
      label: "delete-impact",
      method: "GET",
      path: (p) => `${PROJECTS}/${p}/delete-impact`,
    },
    {
      label: "pending-impact",
      method: "GET",
      path: (p) => `${PROJECTS}/${p}/pending-impact`,
    },
    {
      label: "deleted-environments",
      method: "GET",
      path: (p) => `${PROJECTS}/${p}/deleted-environments`,
    },
    {
      label: "restore",
      method: "POST",
      path: (p) => `${PROJECTS}/${p}/restore`,
      body: {},
    },
    {
      label: "purge",
      method: "POST",
      path: (p) => `${PROJECTS}/${p}/purge`,
      body: {},
    },
  ];

  it.each(INTERNAL.map((c) => [c.label, c] as const))(
    "%s: member, viewer and every key get 403 and nothing changes",
    async (_label, c) => {
      const A = world.A;
      // a project pending deletion, so the lifecycle routes have a target
      const made = await api(server, ownerOf(world), "POST", PROJECTS, {
        name: `Pending ${c.label}`,
      });
      const p = projectSchema.parse(made.body);
      expect(
        (await api(server, ownerOf(world), "DELETE", `${PROJECTS}/${p.id}`))
          .status,
      ).toBe(200);
      const before = await snapshotTenant(admin, A.tenant.tenantId);
      const rowsBefore = await envRows(p.id);
      const target =
        c.label === "delete" || c.label === "delete-impact"
          ? A.tenant.projectId
          : p.id;
      for (const { name, credential } of apiCredentials(A).filter(
        (x) => x.name !== "cookie:owner" && x.name !== "cookie:admin",
      )) {
        const res = await api(
          server,
          credential,
          c.method,
          c.path(target),
          c.body,
        );
        expectError(res, 403, "FORBIDDEN", name);
      }
      expect(await snapshotTenant(admin, A.tenant.tenantId)).toEqual(before);
      expect(await envRows(p.id)).toEqual(rowsBefore);
    },
  );
});

describe("projects: another organization", () => {
  const targets = (
    p: string,
  ): [string, "GET" | "POST" | "PATCH" | "DELETE", string, unknown][] => [
    ["get", "GET", `${PROJECTS}/${p}`, undefined],
    ["rename", "PATCH", `${PROJECTS}/${p}`, { name: "Hijack" }],
    ["settings", "PATCH", `${PROJECTS}/${p}/settings`, { storeText: false }],
    ["delete", "DELETE", `${PROJECTS}/${p}`, undefined],
    ["delete-impact", "GET", `${PROJECTS}/${p}/delete-impact`, undefined],
    ["pending-impact", "GET", `${PROJECTS}/${p}/pending-impact`, undefined],
    ["restore", "POST", `${PROJECTS}/${p}/restore`, {}],
    ["purge", "POST", `${PROJECTS}/${p}/purge`, {}],
    ["environments", "GET", `${PROJECTS}/${p}/environments`, undefined],
    [
      "create-environment",
      "POST",
      `${PROJECTS}/${p}/environments`,
      { name: "Hijack" },
    ],
  ];

  it.each(targets("x").map((t) => [t[0]] as const))(
    "%s on a project of B answers 404 for the owner of A and changes nothing in A or B",
    async (label) => {
      const t = targets(world.B.tenant.projectId).find((x) => x[0] === label);
      if (!t) throw new Error(label);
      const [, method, path, body] = t;
      const aBefore = await snapshotTenant(admin, world.A.tenant.tenantId);
      const bBefore = await snapshotTenant(admin, world.B.tenant.tenantId);
      const res = await api(server, ownerOf(world), method, path, body);
      expectError(res, 404, "NOT_FOUND", label);
      expect(await snapshotTenant(admin, world.A.tenant.tenantId)).toEqual(
        aBefore,
      );
      expect(await snapshotTenant(admin, world.B.tenant.tenantId)).toEqual(
        bBefore,
      );
    },
  );

  it("deleted-environments of B's project answers 200 [] (the id is not checked) and the list of A omits B's project", async () => {
    const res = await api(
      server,
      ownerOf(world),
      "GET",
      `${PROJECTS}/${world.B.tenant.projectId}/deleted-environments`,
    );
    expect(res.status).toBe(200);
    expect(res.body).toEqual([]);
    const listed = z
      .array(projectSchema)
      .parse((await api(server, ownerOf(world), "GET", PROJECTS)).body);
    expect(listed.every((p) => p.tenantId === world.A.tenant.tenantId)).toBe(
      true,
    );
  });
});

describe("projects: invalid input", () => {
  const long = "x".repeat(81);
  it.each([
    ["create: empty name", "POST", "", { name: "" }],
    ["create: blank name", "POST", "", { name: "   " }],
    ["create: 81 characters", "POST", "", { name: long }],
    ["create: no letters or digits", "POST", "", { name: "!!! ???" }],
    ["create: wrong type", "POST", "", { name: 5 }],
    ["create: missing name", "POST", "", {}],
    ["rename: empty name", "PATCH", "/{p}", { name: "" }],
    ["rename: 81 characters", "PATCH", "/{p}", { name: long }],
    ["rename: wrong type", "PATCH", "/{p}", { name: null }],
    ["settings: nothing to change", "PATCH", "/{p}/settings", {}],
    [
      "settings: retention 0",
      "PATCH",
      "/{p}/settings",
      { textRetentionDays: 0 },
    ],
    [
      "settings: retention 3651",
      "PATCH",
      "/{p}/settings",
      { textRetentionDays: 3651 },
    ],
    [
      "settings: retention 1.5",
      "PATCH",
      "/{p}/settings",
      { textRetentionDays: 1.5 },
    ],
    [
      "settings: retention string",
      "PATCH",
      "/{p}/settings",
      { textRetentionDays: "7" },
    ],
    [
      "settings: storeText string",
      "PATCH",
      "/{p}/settings",
      { storeText: "yes" },
    ],
  ] as const)(
    "%s answers 400 VALIDATION and changes nothing",
    async (label, method, suffix, body) => {
      const A = world.A.tenant;
      const before = await snapshotTenant(admin, A.tenantId);
      const res = await api(
        server,
        ownerOf(world),
        method,
        `${PROJECTS}${suffix.replace("{p}", A.projectId)}`,
        body,
      );
      expectError(res, 400, "VALIDATION", label);
      expect(await snapshotTenant(admin, A.tenantId)).toEqual(before);
    },
  );

  it("a project id that is not a uuid is an opaque string (contract: idSchema, non-empty string): the environment list answers 404 NOT_FOUND", async () => {
    const res = await api(
      server,
      ownerOf(world),
      "GET",
      `${PROJECTS}/not-a-uuid/environments`,
    );
    expectError(res, 404, "NOT_FOUND");
  });

  it("unauthenticated and no-organization callers", async () => {
    const res = await fetch(`${server.baseUrl}${PROJECTS}`);
    expect(res.status).toBe(401);
    expect(errorSchema.parse(await res.json()).code).toBe("UNAUTHORIZED");
    const bad = await api(server, { bearer: "ctx_not-a-key" }, "GET", PROJECTS);
    expectError(bad, 401, "UNAUTHORIZED");
  });
});
