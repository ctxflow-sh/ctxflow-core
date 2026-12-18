import { createHash, randomBytes, randomUUID } from "node:crypto";
import postgres from "postgres";
import { afterAll, beforeAll, describe, expect, inject, it } from "vitest";
import {
  getRaw,
  ingestFixture,
  ingestFixtureInto,
  postTraces,
  sendJson,
  runTaskUntil,
  startServer,
  type RunningServer,
} from "./harness.ts";
import type { CatalogPage } from "../../shared/catalog";
import {
  seedEnvironment,
  seedSession,
  seedTenant,
  seedUser,
  type Tenant,
} from "./seed.ts";
import type {
  AnalyticsCatalogChunk as CatalogChunk,
  AnalyticsCatalogDocumentsBody as DocumentsPage,
} from "../../app/src/generated/api/types.gen";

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

/** Posts one span with an input text, so the environment has `span_text` rows. */
async function ingestText(t: Tenant, spanId: string): Promise<void> {
  const res = await postTraces(server, t.secret, {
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
                name: "purge-it",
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
}

/**
 * What the project-wide catalog (no `?environment=`) counts: the retrievals of its documents and
 * of the chunks of the most retrieved source. A deleted environment must not add to either.
 */
async function catalogTotals(
  cookie: string,
  projectId: string,
  environment?: string,
): Promise<{ documents: number; chunks: number }> {
  const base = `/api/v1/projects/${projectId}/catalog`;
  const filter = environment === undefined ? "" : `environment=${environment}`;
  const docs = (await (
    await getRaw(server, cookie, `${base}/documents?${filter}`)
  ).json()) as DocumentsPage;
  const top = docs.items.find((d) => d.sourceId !== null);
  const chunks =
    top?.sourceId == null
      ? 0
      : (
          (await (
            await getRaw(
              server,
              cookie,
              `${base}/chunks?source=${encodeURIComponent(top.sourceId)}&${filter}`,
            )
          ).json()) as CatalogPage<CatalogChunk>
        ).items.reduce((sum, c) => sum + c.retrieved, 0);
  return {
    documents: docs.items.reduce((sum, d) => sum + d.retrieved, 0),
    chunks,
  };
}

/**
 * Row count of every table that has an `environment_id` column, for one environment. The audit is
 * left out: it outlives what it describes (checked apart).
 */
async function rowsOf(environmentId: string): Promise<Record<string, number>> {
  const tables = await admin<{ table_name: string }[]>`
    select c.table_name from information_schema.columns c
    join information_schema.tables t
      on t.table_schema = c.table_schema and t.table_name = c.table_name and t.table_type = 'BASE TABLE'
    where c.table_schema = 'public' and c.column_name = 'environment_id'
      and c.table_name <> 'purge_audit'
    order by c.table_name`;
  const counts: Record<string, number> = {};
  for (const { table_name } of tables) {
    const [row] = await admin<{ n: number }[]>`
      select count(*)::int as n from ${admin(table_name)} where environment_id = ${environmentId}`;
    counts[table_name] = row?.n ?? 0;
  }
  // The environment itself has no `environment_id`: its own row counts as one.
  const [env] = await admin<{ n: number }[]>`
    select count(*)::int as n from environment where id = ${environmentId}`;
  counts.environment = env?.n ?? 0;
  return counts;
}

describe("purge: delete an environment with data", () => {
  it("hides it at once, purges it after the grace period and leaves the others alone", async () => {
    // E1 and E2 of one project, both with data.
    const e1 = await ingestFixture(admin, server, "ctxobs");
    const e2 = await seedEnvironment(admin, e1, "e2");
    await ingestFixtureInto(admin, server, e2, "ctxobs");
    await ingestText(e1, "00f067aa0ba902b7");
    await ingestText(e2, "00f067aa0ba902b8");
    const cookie = await seedSession(admin, e1);

    const e1Before = await rowsOf(e1.environmentId);
    const e2Before = await rowsOf(e2.environmentId);
    for (const table of [
      "evidence_event",
      "evidence_chain_head",
      "api_key",
      "span",
      "span_document",
      "span_text",
    ]) {
      expect(e1Before[table], table).toBeGreaterThan(0);
    }

    // Both environments retrieved the same fixture: the project-wide catalog counts both.
    const catalogBoth = await catalogTotals(cookie, e1.projectId);
    const catalogE2 = await catalogTotals(
      cookie,
      e1.projectId,
      e2.environmentId,
    );
    expect(catalogE2.documents).toBeGreaterThan(0);
    expect(catalogE2.chunks).toBeGreaterThan(0);
    expect(catalogBoth.documents).toBeGreaterThan(catalogE2.documents);

    // Delete E1.
    const base = `/api/v1/projects/${e1.projectId}/environments`;
    const deleted = await sendJson(
      server,
      cookie,
      "DELETE",
      `${base}/${e1.environmentId}`,
      undefined,
    );
    expect(deleted.status, await deleted.clone().text()).toBe(200);

    // At once: its key stops (401), it is a 404, it is not in the list; E2 is untouched.
    const body = { resourceSpans: [] };
    expect((await postTraces(server, e1.secret, body)).status).toBe(401);
    expect((await postTraces(server, e2.secret, body)).status).toBe(200);
    expect(
      (
        await getRaw(
          server,
          cookie,
          `/api/v1/environments/${e1.environmentId}/status`,
        )
      ).status,
    ).toBe(404);
    expect(
      (
        await getRaw(
          server,
          cookie,
          `/api/v1/environments/${e2.environmentId}/status`,
        )
      ).status,
    ).toBe(200);
    const listed = (await (await getRaw(server, cookie, base)).json()) as {
      id: string;
    }[];
    expect(listed.map((e) => e.id)).toEqual([e2.environmentId]);
    expect(
      (
        await sendJson(
          server,
          cookie,
          "DELETE",
          `${base}/${e1.environmentId}`,
          undefined,
        )
      ).status,
    ).toBe(404);
    // Project-wide reads (no `?environment=`) no longer count E1 although its rows still exist.
    expect(await catalogTotals(cookie, e1.projectId)).toEqual(catalogE2);
    // Nothing is deleted yet.
    expect(await rowsOf(e1.environmentId)).toEqual(e1Before);

    // Past the grace period (the test sets the time; the 7 days are in the database).
    await admin`update environment set deleted_at = now() - interval '8 days' where id = ${e1.environmentId}`;
    await runTaskUntil(server, "purge:sweep", async () => {
      const [row] = await admin<{ n: number }[]>`
        select count(*)::int as n from environment where id = ${e1.environmentId}`;
      return row?.n === 0;
    });

    // Every table is empty for E1, E2 is as it was, and the audit says what happened.
    const e1After = await rowsOf(e1.environmentId);
    expect(Object.values(e1After).every((n) => n === 0)).toBe(true);
    expect(await rowsOf(e2.environmentId)).toEqual(e2Before);
    const audit = await admin<
      {
        event: string;
        scope: string;
        requested_by: string | null;
        complete: boolean;
        row_counts: Record<string, number>;
      }[]
    >`
      select event, scope, requested_by, complete, row_counts from purge_audit
      where tenant_id = ${e1.tenantId} and environment_id = ${e1.environmentId}
      order by event desc, purged_at`;
    expect(audit.map((a) => a.event)).toContain("requested");
    const purged = audit.filter((a) => a.event === "purged");
    expect(purged.length).toBeGreaterThan(0);
    expect(purged.at(-1)?.complete).toBe(true);
    expect(purged.every((a) => a.requested_by !== null)).toBe(true);
    const ledgerRows = purged.reduce(
      (sum, a) => sum + (a.row_counts.evidence_event ?? 0),
      0,
    );
    expect(ledgerRows).toBe(e1Before.evidence_event);

    // The app role still cannot delete from the ledger.
    const app = postgres(inject("appUrl"));
    try {
      await expect(
        app.begin(async (tx) => {
          await tx`select set_config('app.tenant_id', ${e2.tenantId}, true), set_config('app.project_id', ${e2.projectId}, true)`;
          await tx`delete from evidence_event where environment_id = ${e2.environmentId}`;
        }),
      ).rejects.toThrow(/permission denied/);
    } finally {
      await app.end();
    }
    expect(await rowsOf(e2.environmentId)).toEqual(e2Before);
  }, 300_000);

  it("keeps the app role from writing deleted_at (no grace bypass)", async () => {
    const t = await ingestFixture(admin, server, "ctxobs");
    const app = postgres(inject("appUrl"));
    const asApp = async <T>(
      fn: (tx: postgres.TransactionSql) => Promise<T>,
    ): Promise<T> =>
      app.begin(async (tx) => {
        await tx`select set_config('app.tenant_id', ${t.tenantId}, true), set_config('app.project_id', ${t.projectId}, true)`;
        return fn(tx);
      }) as Promise<T>;
    try {
      // A bare UPDATE (no WHERE) that sets deleted_at fails the WITH CHECK, on both tables.
      await expect(
        asApp(
          (tx) =>
            tx`update environment set deleted_at = now() - interval '30 days'`,
        ),
      ).rejects.toThrow(/row-level security/);
      await expect(
        asApp(
          (tx) =>
            tx`update project set deleted_at = now() - interval '30 days'`,
        ),
      ).rejects.toThrow(/row-level security/);
      // An INSERT with deleted_at set fails too.
      await expect(
        asApp(
          (tx) =>
            tx`insert into environment (id, tenant_id, project_id, name, slug, deleted_at)
              values (${`env-bypass-${t.environmentId}`}, ${t.tenantId}, ${t.projectId}, 'x', 'x', now() - interval '30 days')`,
        ),
      ).rejects.toThrow(/row-level security/);
      await expect(
        asApp(
          (tx) =>
            tx`insert into project (id, tenant_id, name, slug, deleted_at)
              values (${`prj-bypass-${t.projectId}`}, ${t.tenantId}, 'x', 'x', now() - interval '30 days')`,
        ),
      ).rejects.toThrow(/row-level security/);
    } finally {
      await app.end();
    }
    const [row] = await admin<{ n: number }[]>`
      select count(*)::int as n from (
        select 1 from environment where tenant_id = ${t.tenantId} and deleted_at is not null
        union all
        select 1 from project where tenant_id = ${t.tenantId} and deleted_at is not null) x`;
    expect(row?.n).toBe(0);
  }, 60_000);
});

const AUTH = "/api/auth";
const EMPTY_TRACES = { resourceSpans: [] };

/** Adds an API key to the environment of `t`; `revokedBy` is 'hand' for a key revoked 3 days ago. */
async function addKey(
  t: Tenant,
  environmentId: string,
  revokedByHand: boolean,
): Promise<string> {
  const prefix = `ctx_${randomBytes(4).toString("hex")}`;
  const secret = `${prefix}_${randomBytes(32).toString("base64url")}`;
  const hash = createHash("sha256").update(secret).digest("hex");
  await admin`insert into api_key (id, tenant_id, project_id, environment_id, name, prefix, hash, revoked_at)
    values (${`key-${randomUUID()}`}, ${t.tenantId}, ${t.projectId}, ${environmentId}, 'it', ${prefix}, ${hash},
      ${revokedByHand ? admin`now() - interval '3 days'` : null})`;
  return secret;
}

const ingestStatus = async (secret: string): Promise<number> =>
  (await postTraces(server, secret, EMPTY_TRACES)).status;

/** The `cancelled` rows of the audit of a tenant. */
const cancelledRows = (tenantId: string) =>
  admin<
    {
      scope: string;
      project_id: string | null;
      environment_id: string | null;
      requested_by: string | null;
      requested_at: Date | null;
    }[]
  >`select scope, project_id, environment_id, requested_by, requested_at from purge_audit
    where tenant_id = ${tenantId} and event = 'cancelled' order by requested_at`;

/** What `purge_step` leaves when it has deleted something: a `purged` row of the scope. */
async function markPurgeStarted(
  scope: "environment" | "project" | "organization",
  t: Tenant,
  environmentId: string | null,
): Promise<void> {
  await admin`insert into purge_audit (id, event, scope, tenant_id, project_id, environment_id, purged_at, row_counts)
    values (${`pa-${randomUUID()}`}, 'purged', ${scope}, ${t.tenantId},
      ${scope === "organization" ? null : t.projectId}, ${environmentId}, now(), '{"evidence_event": 1}'::jsonb)`;
}

describe("cancel a deletion: restore", () => {
  it("restores an environment with the keys its delete revoked, and nothing else", async () => {
    const t = await seedTenant(admin, "restore-env");
    const owner = await seedSession(admin, t);
    const member = await seedSession(admin, t, undefined, "member");
    const handKey = await addKey(t, t.environmentId, true);
    const base = `/api/v1/projects/${t.projectId}/environments`;
    const envPath = `${base}/${t.environmentId}`;

    // Not pending: 404.
    expect(
      (await sendJson(server, owner, "POST", `${envPath}/restore`, {})).status,
    ).toBe(404);

    expect(
      (await sendJson(server, owner, "DELETE", envPath, undefined)).status,
    ).toBe(200);
    expect(await ingestStatus(t.secret)).toBe(401);
    expect(
      (
        await getRaw(
          server,
          owner,
          `/api/v1/environments/${t.environmentId}/status`,
        )
      ).status,
    ).toBe(404);

    // The owner lists it with its purge time; a member cannot list or restore.
    const pending = (await (
      await getRaw(
        server,
        owner,
        `/api/v1/projects/${t.projectId}/deleted-environments`,
      )
    ).json()) as { id: string; deletedAt: string; purgeAfter: string }[];
    expect(pending.map((e) => e.id)).toEqual([t.environmentId]);
    expect(
      Date.parse(pending[0]?.purgeAfter ?? "") -
        Date.parse(pending[0]?.deletedAt ?? ""),
    ).toBe(7 * 86_400_000);
    expect(
      (
        await getRaw(
          server,
          member,
          `/api/v1/projects/${t.projectId}/deleted-environments`,
        )
      ).status,
    ).toBe(403);
    expect(
      (await sendJson(server, member, "POST", `${envPath}/restore`, {})).status,
    ).toBe(403);

    const restored = await sendJson(
      server,
      owner,
      "POST",
      `${envPath}/restore`,
      {},
    );
    expect(restored.status, await restored.clone().text()).toBe(200);
    expect(await ingestStatus(t.secret)).toBe(200);
    expect(await ingestStatus(handKey)).toBe(401);
    expect(
      (
        await getRaw(
          server,
          owner,
          `/api/v1/environments/${t.environmentId}/status`,
        )
      ).status,
    ).toBe(200);
    expect(
      (await (
        await getRaw(
          server,
          owner,
          `/api/v1/projects/${t.projectId}/deleted-environments`,
        )
      ).json()) as unknown[],
    ).toEqual([]);
    const audit = await cancelledRows(t.tenantId);
    expect(audit).toHaveLength(1);
    expect(audit[0]).toMatchObject({
      scope: "environment",
      project_id: t.projectId,
      environment_id: t.environmentId,
    });
    expect(audit[0]?.requested_by).toMatch(/^usr-/);
    expect(audit[0]?.requested_at).not.toBeNull();
    // The `requested` row of the delete stays next to the `cancelled` one.
    const requestedRows = await admin`select 1 from purge_audit
      where tenant_id = ${t.tenantId} and event = 'requested' and environment_id = ${t.environmentId}`;
    expect(requestedRows).toHaveLength(1);
    // Restoring twice: it is no longer pending.
    expect(
      (await sendJson(server, owner, "POST", `${envPath}/restore`, {})).status,
    ).toBe(404);

    // Once the purge has started (a `purged` row), 409 and the environment stays deleted.
    await sendJson(server, owner, "DELETE", envPath, undefined);
    await markPurgeStarted("environment", t, t.environmentId);
    expect(
      (await sendJson(server, owner, "POST", `${envPath}/restore`, {})).status,
    ).toBe(409);
    const [row] = await admin<{ deleted_at: Date | null }[]>`
      select deleted_at from environment where id = ${t.environmentId}`;
    expect(row?.deleted_at).not.toBeNull();
    expect(await cancelledRows(t.tenantId)).toHaveLength(1);
  }, 60_000);

  it("does not restore an environment whose project is deleted (409)", async () => {
    const t = await seedTenant(admin, "restore-env-parent");
    const owner = await seedSession(admin, t);
    const envPath = `/api/v1/projects/${t.projectId}/environments/${t.environmentId}`;
    await sendJson(server, owner, "DELETE", envPath, undefined);
    await admin`update project set deleted_at = now() where id = ${t.projectId}`;
    expect(
      (await sendJson(server, owner, "POST", `${envPath}/restore`, {})).status,
    ).toBe(409);
  }, 60_000);

  it("restores a project with the environments deleted with it, not the one deleted before", async () => {
    const t = await seedTenant(admin, "restore-prj");
    const early = await seedEnvironment(admin, t, "early");
    const owner = await seedSession(admin, t);
    const adminCookie = await seedSession(admin, t, undefined, "admin");
    const viewer = await seedSession(admin, t, undefined, "viewer");
    const handKey = await addKey(t, t.environmentId, true);
    const base = `/api/v1/projects/${t.projectId}`;

    expect(
      (await sendJson(server, owner, "POST", `${base}/restore`, {})).status,
    ).toBe(404);
    // `early` is deleted on its own first, then the project.
    expect(
      (
        await sendJson(
          server,
          owner,
          "DELETE",
          `${base}/environments/${early.environmentId}`,
          undefined,
        )
      ).status,
    ).toBe(200);
    expect(
      (await sendJson(server, owner, "DELETE", base, undefined)).status,
    ).toBe(200);
    expect(await ingestStatus(t.secret)).toBe(401);
    expect((await getRaw(server, owner, base)).status).toBe(404);

    const pending = (await (
      await getRaw(server, adminCookie, "/api/v1/organization/deleted-projects")
    ).json()) as { id: string }[];
    expect(pending.map((p) => p.id)).toEqual([t.projectId]);
    expect(
      (await getRaw(server, viewer, "/api/v1/organization/deleted-projects"))
        .status,
    ).toBe(403);
    expect(
      (await sendJson(server, viewer, "POST", `${base}/restore`, {})).status,
    ).toBe(403);

    // Purge started on the environment deleted with the project: 409.
    await markPurgeStarted("environment", t, t.environmentId);
    expect(
      (await sendJson(server, adminCookie, "POST", `${base}/restore`, {}))
        .status,
    ).toBe(409);
    await admin`delete from purge_audit where tenant_id = ${t.tenantId} and event = 'purged'`;

    const restored = await sendJson(
      server,
      adminCookie,
      "POST",
      `${base}/restore`,
      {},
    );
    expect(restored.status, await restored.clone().text()).toBe(200);
    expect((await getRaw(server, owner, base)).status).toBe(200);
    expect(await ingestStatus(t.secret)).toBe(200);
    expect(await ingestStatus(handKey)).toBe(401);
    // The environment deleted earlier stays deleted, with its key revoked.
    expect(await ingestStatus(early.secret)).toBe(401);
    const listed = (await (
      await getRaw(server, owner, `${base}/environments`)
    ).json()) as { id: string }[];
    expect(listed.map((e) => e.id)).toEqual([t.environmentId]);
    const pendingEnvs = (await (
      await getRaw(server, owner, `${base}/deleted-environments`)
    ).json()) as { id: string }[];
    expect(pendingEnvs.map((e) => e.id)).toEqual([early.environmentId]);
    const audit = await cancelledRows(t.tenantId);
    expect(audit.map((a) => a.scope)).toEqual(["project"]);
    expect(audit[0]?.project_id).toBe(t.projectId);
    expect(
      (await sendJson(server, owner, "POST", `${base}/restore`, {})).status,
    ).toBe(404);
  }, 60_000);

  it("restores an organization for its owner only, and the owner can switch back to it", async () => {
    const t = await seedTenant(admin, "restore-org");
    const owner = await seedSession(admin, t);
    const adminCookie = await seedSession(admin, t, undefined, "admin");
    const outsider = await seedUser(admin);
    const handKey = await addKey(t, t.environmentId, true);
    const restore = (cookie: string, organizationId: string) =>
      sendJson(server, cookie, "POST", "/api/v1/organization/restore", {
        organizationId,
      });

    // Not deleted: 404 for the owner.
    expect((await restore(owner, t.tenantId)).status).toBe(404);
    expect(
      (
        await sendJson(
          server,
          owner,
          "DELETE",
          "/api/v1/organization",
          undefined,
        )
      ).status,
    ).toBe(200);
    expect(await ingestStatus(t.secret)).toBe(401);

    // Only the owner lists and restores it: an admin and a user outside get 403.
    const listed = (await (
      await getRaw(server, owner, "/api/v1/organization/deleted")
    ).json()) as { id: string; requestedAt: string; purgeAfter: string }[];
    expect(listed.map((o) => o.id)).toEqual([t.tenantId]);
    expect(
      (await (
        await getRaw(server, adminCookie, "/api/v1/organization/deleted")
      ).json()) as unknown[],
    ).toEqual([]);
    expect((await restore(adminCookie, t.tenantId)).status).toBe(403);
    expect((await restore(outsider.cookie, t.tenantId)).status).toBe(403);

    await markPurgeStarted("project", t, null);
    expect((await restore(owner, t.tenantId)).status).toBe(409);
    await admin`delete from purge_audit where tenant_id = ${t.tenantId} and event = 'purged'`;

    const restored = await restore(owner, t.tenantId);
    expect(restored.status, await restored.clone().text()).toBe(200);
    const [marker] = await admin<{ n: number }[]>`
      select count(*)::int as n from organization_deletion where tenant_id = ${t.tenantId}`;
    expect(marker?.n).toBe(0);
    expect(await ingestStatus(t.secret)).toBe(200);
    expect(await ingestStatus(handKey)).toBe(401);
    // The organization answers again: the owner switches back to it and reads its project.
    const active = await sendJson(
      server,
      owner,
      "POST",
      `${AUTH}/organization/set-active`,
      { organizationId: t.tenantId },
    );
    expect(active.status, await active.clone().text()).toBe(200);
    expect(
      (await getRaw(server, owner, `/api/v1/projects/${t.projectId}`)).status,
    ).toBe(200);
    expect(
      (await (
        await getRaw(server, owner, "/api/v1/organization/deleted")
      ).json()) as unknown[],
    ).toEqual([]);
    const audit = await cancelledRows(t.tenantId);
    expect(audit).toHaveLength(1);
    expect(audit[0]).toMatchObject({ scope: "organization", project_id: null });
    expect((await restore(owner, t.tenantId)).status).toBe(404);
  }, 60_000);

  it("is not blocked by an older, unrelated purge, and refuses past the grace period", async () => {
    const t = await seedTenant(admin, "restore-old-purge");
    const old = await seedEnvironment(admin, t, "old");
    const owner = await seedSession(admin, t);
    // A co-owner whose role is stored comma-separated.
    const co = await seedSession(admin, t, undefined, "viewer");
    await admin`update member set role = 'admin,owner' where organization_id = ${t.tenantId} and role = 'viewer'`;
    const base = `/api/v1/projects/${t.projectId}`;
    // `old` was deleted on its own and its purge ran a day ago (a `purged` row before this delete).
    await sendJson(
      server,
      owner,
      "DELETE",
      `${base}/environments/${old.environmentId}`,
      undefined,
    );
    await admin`insert into purge_audit (id, event, scope, tenant_id, project_id, environment_id, purged_at, row_counts)
      values (${`pa-${randomUUID()}`}, 'purged', 'environment', ${t.tenantId}, ${t.projectId}, ${old.environmentId},
        now(), '{"evidence_event": 1}'::jsonb)`;
    await admin`update purge_audit set requested_at = now() - interval '2 days'
      where tenant_id = ${t.tenantId} and event = 'requested' and environment_id = ${old.environmentId}`;

    expect(
      (await sendJson(server, owner, "DELETE", base, undefined)).status,
    ).toBe(200);
    const pending = (await (
      await getRaw(server, owner, "/api/v1/organization/deleted-projects")
    ).json()) as { id: string }[];
    expect(pending.map((p) => p.id)).toEqual([t.projectId]);
    const restored = await sendJson(
      server,
      owner,
      "POST",
      `${base}/restore`,
      {},
    );
    expect(restored.status, await restored.clone().text()).toBe(200);

    // The same for the organization, restored by the co-owner (role "admin,owner").
    expect(
      (
        await sendJson(
          server,
          owner,
          "DELETE",
          "/api/v1/organization",
          undefined,
        )
      ).status,
    ).toBe(200);
    const listed = (await (
      await getRaw(server, co, "/api/v1/organization/deleted")
    ).json()) as { id: string }[];
    expect(listed.map((o) => o.id)).toEqual([t.tenantId]);
    const orgRestored = await sendJson(
      server,
      co,
      "POST",
      "/api/v1/organization/restore",
      { organizationId: t.tenantId },
    );
    expect(orgRestored.status, await orgRestored.clone().text()).toBe(200);

    // Past the grace period nothing is restored, even before the sweep has purged it.
    const late = await seedTenant(admin, "restore-late");
    const lateOwner = await seedSession(admin, late);
    const lateEnv = `/api/v1/projects/${late.projectId}/environments/${late.environmentId}`;
    await sendJson(server, lateOwner, "DELETE", lateEnv, undefined);
    await admin`update environment set deleted_at = now() - interval '8 days' where id = ${late.environmentId}`;
    expect(
      (await sendJson(server, lateOwner, "POST", `${lateEnv}/restore`, {}))
        .status,
    ).toBe(409);
  }, 60_000);
});
