/**
 * Organization deletion lifecycle (delete, impact, restore, "Delete now", purge sweep), the effect
 * on the keys of the organization (R3), the transfer of ownership and the account delete.
 * Written from `catalogue/organization-members-auth.md` (entries 2-10, 18, 19, 26), the contract
 * (`shared/contract/org.ts`) and `catalogue/README.md` (precedence, R3, R7).
 */
import postgres from "postgres";
import { z } from "zod";
import { afterAll, beforeAll, describe, expect, inject, it } from "vitest";
import { postTraces, runTaskUntil, startServer } from "./harness.ts";
import type { RunningServer } from "./harness.ts";
import { seedSession, seedTenant, seedUser } from "./seed.ts";
import {
  api,
  apiCredentials,
  seedWorld,
  snapshotTenant,
  type ApiResponse,
  type Credential,
  type TenantSnapshot,
  type World,
  type WorldOrg,
} from "./world.ts";
import type { OrgRole } from "../../shared/access";
import {
  accountDeleteImpactSchema,
  deleteImpactSchema,
  deleteOrganizationResultSchema,
  pendingOrganizationSchema,
  purgeNowResultSchema,
  restoreResultSchema,
} from "../../shared/purge";
import { projectSchema } from "../../shared/contract/projects";

const DAY_MS = 86_400_000;
const ORG = "/api/v1/organization";
const AUTH = "/api/auth";
const PROJECTS = "/api/v1/projects";

let admin: postgres.Sql;
let server: RunningServer;
let shared: World;

beforeAll(async () => {
  admin = postgres(inject("adminUrl"));
  server = await startServer();
  shared = await seedWorld(admin, server);
}, 120_000);

afterAll(async () => {
  server?.process.kill("SIGTERM");
  await admin.end();
});

const errorSchema = z.object({
  defined: z.boolean(),
  code: z.string(),
  status: z.number(),
  message: z.string(),
  data: z.unknown().optional(),
});

function expectError(
  res: ApiResponse,
  status: number,
  code: string,
  label = "",
): void {
  expect(res.status, `${label} ${JSON.stringify(res.body)}`).toBe(status);
  expect(errorSchema.parse(res.body).code, label).toBe(code);
}

const cookieOf = (org: WorldOrg, role: OrgRole): Credential => ({
  cookie: org.cookies[role],
});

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
              name: "organization-it",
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
  (await postTraces(server, secret, ONE_SPAN)).status;

interface Dated {
  deleted_at: Date | null;
}
const projectsOf = (tenantId: string) =>
  admin<
    (Dated & { id: string })[]
  >`select id, deleted_at from project where tenant_id = ${tenantId} order by id`;
const envsOf = (tenantId: string) =>
  admin<
    (Dated & { id: string; project_id: string })[]
  >`select id, project_id, deleted_at from environment where tenant_id = ${tenantId} order by id`;
const keysOf = (tenantId: string) =>
  admin<
    { id: string; revoked_at: Date | null }[]
  >`select id, revoked_at from api_key where tenant_id = ${tenantId} order by id`;
const markerOf = async (tenantId: string) =>
  (
    await admin<
      { requested_at: Date; requested_by: string | null }[]
    >`select requested_at, requested_by from organization_deletion where tenant_id = ${tenantId}`
  )[0];
const sessionOrgs = async (userId: string): Promise<(string | null)[]> =>
  (
    await admin<
      { active_organization_id: string | null }[]
    >`select active_organization_id from session where user_id = ${userId} order by active_organization_id nulls last`
  ).map((s) => s.active_organization_id);

interface OrgAudit {
  event: string;
  scope: string;
  project_id: string | null;
  requested_by: string | null;
  requested_at: Date | null;
  complete: boolean;
}
const orgAudit = (tenantId: string, event: string) =>
  admin<OrgAudit[]>`
    select event, scope, project_id, requested_by, requested_at, complete from purge_audit
    where tenant_id = ${tenantId} and scope = 'organization' and event = ${event}
    order by coalesce(purged_at, requested_at)`;

/** Tables whose digest differs between two snapshots. */
function changed(before: TenantSnapshot, after: TenantSnapshot): string[] {
  return [...new Set([...Object.keys(before), ...Object.keys(after)])]
    .filter((t) => before[t] !== after[t])
    .sort();
}

async function organizationIds(cookie: string): Promise<string[]> {
  const res = await api(server, { cookie }, "GET", `${AUTH}/organization/list`);
  return z
    .array(z.object({ id: z.string() }))
    .parse(res.body)
    .map((o) => o.id);
}

describe("organization lifecycle", () => {
  it("delete -> impact, lists, keys (R3) -> restore -> delete -> Delete now -> purge sweep", async () => {
    const w = await seedWorld(admin, server);
    const A = w.A.tenant;
    const t = A.tenantId;
    const owner = cookieOf(w.A, "owner");
    const ownerId = w.A.userIds.owner;
    const bBefore = await snapshotTenant(admin, w.B.tenant.tenantId);
    // the owner has a second, newer organization: their session moves to it
    const other = await seedTenant(admin, "org-c");
    const [ownerUser] = await admin<
      { email: string }[]
    >`select email from "user" where id = ${ownerId}`;
    await seedSession(admin, other, undefined, "owner", ownerUser?.email);

    // data and keys: a second project deleted on its own first, and a key revoked by hand
    const q = projectSchema.parse(
      (await api(server, owner, "POST", PROJECTS, { name: "Deleted Early" }))
        .body,
    );
    expect(
      (await api(server, owner, "DELETE", `${PROJECTS}/${q.id}`)).status,
    ).toBe(200);
    const qDeletedAt = (await projectsOf(t)).find(
      (p) => p.id === q.id,
    )?.deleted_at;
    expect(qDeletedAt).toBeInstanceOf(Date);
    const handKeyRes = z
      .object({ id: z.string() })
      .parse(
        (
          await api(
            server,
            owner,
            "POST",
            `${PROJECTS}/${A.projectId}/environments/${A.environmentId}/api-keys`,
            { name: "hand" },
          )
        ).body,
      );
    expect(
      (
        await api(
          server,
          owner,
          "POST",
          `${PROJECTS}/${A.projectId}/environments/${A.environmentId}/api-keys/${handKeyRes.id}/revoke`,
          {},
        )
      ).status,
    ).toBe(200);
    const handRevokedAt = (await keysOf(t)).find(
      (k) => k.id === handKeyRes.id,
    )?.revoked_at;
    expect(await ingest(w.A.ingestKey)).toBe(200);
    const invited = z.object({ id: z.string() }).parse(
      (
        await api(server, owner, "POST", `${AUTH}/organization/invite-member`, {
          email: "invitee-org-lifecycle@example.test",
          role: "member",
        })
      ).body,
    );

    // --- impact (live)
    const impact = deleteImpactSchema.parse(
      (await api(server, owner, "GET", `${ORG}/delete-impact`)).body,
    );
    expect(impact).toMatchObject({
      projects: 1,
      environments: 1,
      activeApiKeys: 1,
      membersLosingAccess: { owner: 1, admin: 1, member: 1, viewer: 1 },
      pendingInvitations: 1,
    });
    expect(impact.spans).toBeGreaterThan(0);
    expect(impact.lastIngestAt).not.toBeNull();

    // --- the owner's sessions before: A and the other organization
    expect(await sessionOrgs(ownerId)).toEqual([other.tenantId, t].sort());
    const membersBefore =
      await admin`select id, user_id, role from member where organization_id = ${t} order by id`;
    const apikeysBefore =
      await admin`select * from apikey where reference_id = ${t} order by id`;
    const otherBefore = await snapshotTenant(admin, other.tenantId);

    // --- delete
    const deleted = await api(server, owner, "DELETE", ORG);
    expect(deleted.status, JSON.stringify(deleted.body)).toBe(200);
    const result = deleteOrganizationResultSchema.parse(deleted.body);
    expect(result.graceDays).toBe(7);
    expect(result.activeOrganizationId).toBe(other.tenantId);
    const marker = await markerOf(t);
    if (!marker) throw new Error("no organization_deletion row");
    expect(marker.requested_by).toBe(ownerId);
    expect(Date.parse(result.purgeAfter)).toBe(
      marker.requested_at.getTime() + 7 * DAY_MS,
    );
    const T = marker.requested_at;
    // projects and environments: live ones take T, the early one keeps its time
    const projects = await projectsOf(t);
    expect(projects.find((p) => p.id === A.projectId)?.deleted_at).toEqual(T);
    expect(projects.find((p) => p.id === q.id)?.deleted_at).toEqual(qDeletedAt);
    expect(
      (await envsOf(t))
        .filter((e) => e.project_id === A.projectId)
        .every((e) => e.deleted_at?.getTime() === T.getTime()),
    ).toBe(true);
    const keys = await keysOf(t);
    expect(keys.find((k) => k.id === A.keyId)?.revoked_at).toEqual(T);
    expect(keys.find((k) => k.id === handKeyRes.id)?.revoked_at).toEqual(
      handRevokedAt,
    );
    // audit
    const requested = await orgAudit(t, "requested");
    expect(requested).toHaveLength(1);
    expect(requested[0]).toMatchObject({
      project_id: null,
      requested_by: ownerId,
    });
    expect(requested[0]?.requested_at).toEqual(T);
    // invitation cancelled; members, roles and service-key rows kept
    expect(
      (await admin`select status from invitation where id = ${invited.id}`)[0]
        ?.status,
    ).toBe("canceled");
    expect(
      await admin`select id, user_id, role from member where organization_id = ${t} order by id`,
    ).toEqual(membersBefore);
    expect(
      await admin`select * from apikey where reference_id = ${t} order by id`,
    ).toEqual(apikeysBefore);
    // sessions: the owner's moved to the other organization, everyone else's cleared
    expect(await sessionOrgs(ownerId)).toEqual([
      other.tenantId,
      other.tenantId,
    ]);
    for (const role of ["admin", "member", "viewer"] as const) {
      expect(await sessionOrgs(w.A.userIds[role]), role).toEqual([null]);
    }
    // not changed: other organizations
    expect(await snapshotTenant(admin, w.B.tenant.tenantId)).toEqual(bBefore);
    expect(
      changed(otherBefore, await snapshotTenant(admin, other.tenantId)),
    ).toEqual(["session"]);

    // --- read back after the delete
    const deletedList = z
      .array(pendingOrganizationSchema)
      .parse((await api(server, owner, "GET", `${ORG}/deleted`)).body);
    expect(deletedList).toEqual([
      {
        id: t,
        name: expect.any(String),
        requestedAt: T.toISOString(),
        purgeAfter: new Date(T.getTime() + 7 * DAY_MS).toISOString(),
        purging: false,
      },
    ]);
    expect(
      (await api(server, cookieOf(w.A, "admin"), "GET", `${ORG}/deleted`)).body,
    ).toEqual([]);
    const pendingUrl = `${ORG}/pending-impact?organizationId=${t}`;
    const pending = deleteImpactSchema.parse(
      (await api(server, owner, "GET", pendingUrl)).body,
    );
    // "Delete now" takes every project of the organization, the one deleted earlier included (3 + 1 environments)
    expect(pending).toMatchObject({
      projects: 2,
      environments: 4,
      membersLosingAccess: { owner: 1, admin: 1, member: 1, viewer: 1 },
    });
    expectError(
      await api(server, cookieOf(w.A, "admin"), "GET", pendingUrl),
      403,
      "FORBIDDEN",
      "admin",
    );
    expectError(
      await api(server, cookieOf(w.B, "owner"), "GET", pendingUrl),
      404,
      "NOT_FOUND",
      "stranger",
    );
    expect(await organizationIds(w.A.cookies.owner)).not.toContain(t);
    expect(await organizationIds(w.A.cookies.member)).not.toContain(t);
    // A session that still points at the deleted organization (a stale session): the delete moves
    // every session, so the API cannot reach this state and the test sets it by SQL. The request
    // is refused (403) and, as the catalogue says (entries 4, 5, 7), `requireTenant` clears the
    // session's active organization.
    await admin`update session set active_organization_id = ${t} where user_id = ${w.A.userIds.viewer}`;
    expectError(
      await api(server, cookieOf(w.A, "viewer"), "GET", PROJECTS),
      403,
      "FORBIDDEN",
    );
    expect(await sessionOrgs(w.A.userIds.viewer)).toEqual([null]);
    // Deleting it again from such a session: 403 "This organization was deleted", nothing is
    // written (one `requested` row, the marker is the same).
    await admin`update session set active_organization_id = ${t} where user_id = ${ownerId} and active_organization_id = ${other.tenantId}`;
    expectError(await api(server, owner, "DELETE", ORG), 403, "FORBIDDEN");
    expect(await markerOf(t)).toEqual(marker);
    // only the session of this request is cleared; the owner's other session still points at it
    expect(await sessionOrgs(ownerId)).toEqual([t, null]);
    expect(await ingest(w.A.ingestKey)).toBe(401);
    expect(await orgAudit(t, "requested")).toHaveLength(1);

    // --- restore: refused to non-owners and strangers, nothing written
    const restoreBody = { organizationId: t };
    const cancelledBefore = await orgAudit(t, "cancelled");
    expectError(
      await api(
        server,
        cookieOf(w.A, "admin"),
        "POST",
        `${ORG}/restore`,
        restoreBody,
      ),
      403,
      "FORBIDDEN",
      "admin",
    );
    expectError(
      await api(
        server,
        cookieOf(w.B, "owner"),
        "POST",
        `${ORG}/restore`,
        restoreBody,
      ),
      403,
      "FORBIDDEN",
      "stranger",
    );
    expectError(
      await api(server, owner, "POST", `${ORG}/restore`, {
        organizationId: "org-missing",
      }),
      403,
      "FORBIDDEN",
      "unknown",
    );
    expect(await markerOf(t)).toEqual(marker);
    expect(await orgAudit(t, "cancelled")).toEqual(cancelledBefore);
    // the owner restores
    const sessionsBefore =
      await admin`select id, active_organization_id from session where user_id in (select user_id from member where organization_id = ${t}) order by id`;
    const restored = await api(
      server,
      owner,
      "POST",
      `${ORG}/restore`,
      restoreBody,
    );
    expect(restoreResultSchema.parse(restored.body)).toEqual({
      restored: true,
    });
    expect(await markerOf(t)).toBeUndefined();
    const projectsRestored = await projectsOf(t);
    expect(
      projectsRestored.find((p) => p.id === A.projectId)?.deleted_at,
    ).toBeNull();
    // the project deleted on its own stays deleted
    expect(projectsRestored.find((p) => p.id === q.id)?.deleted_at).toEqual(
      qDeletedAt,
    );
    expect(
      (await envsOf(t))
        .filter((e) => e.project_id === A.projectId)
        .every((e) => e.deleted_at === null),
    ).toBe(true);
    const keysRestored = await keysOf(t);
    expect(keysRestored.find((k) => k.id === A.keyId)?.revoked_at).toBeNull();
    expect(
      keysRestored.find((k) => k.id === handKeyRes.id)?.revoked_at,
    ).toEqual(handRevokedAt);
    const cancelled = await orgAudit(t, "cancelled");
    expect(cancelled).toHaveLength(1);
    expect(cancelled[0]).toMatchObject({
      requested_by: ownerId,
      project_id: null,
    });
    expect(await orgAudit(t, "requested")).toHaveLength(1);
    // invitations stay cancelled, sessions stay where they moved
    expect(
      (await admin`select status from invitation where id = ${invited.id}`)[0]
        ?.status,
    ).toBe("canceled");
    expect(
      await admin`select id, active_organization_id from session where user_id in (select user_id from member where organization_id = ${t}) order by id`,
    ).toEqual(sessionsBefore);
    // read back
    expect((await api(server, owner, "GET", `${ORG}/deleted`)).body).toEqual(
      [],
    );
    expect(await organizationIds(w.A.cookies.owner)).toContain(t);
    expect(await ingest(w.A.ingestKey)).toBe(200);
    for (const { name, credential } of apiCredentials(w.A).filter(
      (c) => c.name.startsWith("service-key") || c.name.startsWith("personal"),
    )) {
      expect(
        (await api(server, credential, "GET", PROJECTS)).status,
        name,
      ).toBe(200);
    }
    expect(
      (
        await api(server, owner, "POST", `${AUTH}/organization/set-active`, {
          organizationId: t,
        })
      ).status,
    ).toBe(200);
    expect(
      (await api(server, owner, "GET", `${PROJECTS}/${A.projectId}`)).status,
    ).toBe(200);
    // the early project is still hidden
    expectError(
      await api(server, owner, "GET", `${PROJECTS}/${q.id}`),
      404,
      "NOT_FOUND",
    );
    expectError(
      await api(server, owner, "POST", `${ORG}/restore`, restoreBody),
      404,
      "NOT_FOUND",
    );

    // --- delete again, then "Delete now"
    expect((await api(server, owner, "DELETE", ORG)).status).toBe(200);
    expect(await orgAudit(t, "requested")).toHaveLength(2);
    expectError(
      await api(
        server,
        cookieOf(w.A, "admin"),
        "POST",
        `${ORG}/purge`,
        restoreBody,
      ),
      403,
      "FORBIDDEN",
      "admin",
    );
    expectError(
      await api(
        server,
        cookieOf(w.B, "owner"),
        "POST",
        `${ORG}/purge`,
        restoreBody,
      ),
      404,
      "NOT_FOUND",
      "stranger",
    );
    expect(await orgAudit(t, "expedited")).toEqual([]);
    const purge = await api(server, owner, "POST", `${ORG}/purge`, restoreBody);
    expect(purgeNowResultSchema.parse(purge.body)).toEqual({ purging: true });
    const expedited = await orgAudit(t, "expedited");
    expect(expedited).toHaveLength(1);
    expect(expedited[0]).toMatchObject({
      requested_by: ownerId,
      project_id: null,
    });
    // The purge runs in the background: while the organization exists the restore is refused (409)
    // and the list says `purging`; once the sweep removed it, it is a 404 and an empty list.
    // The purge runs in the background (`kickPurgeSweep`) and may finish before this read. Only
    // when the target still exists is the 409 branch below exercised; if the sweep won the race the
    // lenient branch runs (404 or 409). The sweep itself is asserted afterwards in any case.
    const lateRestore = await api(
      server,
      owner,
      "POST",
      `${ORG}/restore`,
      restoreBody,
    );
    const latePending = z
      .array(pendingOrganizationSchema)
      .parse((await api(server, owner, "GET", `${ORG}/deleted`)).body);
    if ((await admin`select id from organization where id = ${t}`).length > 0) {
      expectError(lateRestore, 409, "CONFLICT");
      expect(latePending).toMatchObject([{ id: t, purging: true }]);
    } else {
      expect([404, 409]).toContain(lateRestore.status);
    }

    // --- the sweep: projects first, the organization last
    await runTaskUntil(server, "purge:sweep", async () => {
      const [row] = await admin<
        { n: number }[]
      >`select count(*)::int as n from organization where id = ${t}`;
      return row?.n === 0;
    });
    for (const table of [
      "project",
      "environment",
      "api_key",
      "organization_deletion",
    ]) {
      const [row] = await admin<
        { n: number }[]
      >`select count(*)::int as n from ${admin(table)} where tenant_id = ${t}`;
      expect(row?.n, table).toBe(0);
    }
    for (const table of ["member", "invitation"]) {
      const [row] = await admin<
        { n: number }[]
      >`select count(*)::int as n from ${admin(table)} where organization_id = ${t}`;
      expect(row?.n, table).toBe(0);
    }
    const purged = await orgAudit(t, "purged");
    expect(purged.length).toBeGreaterThan(0);
    expect(purged.at(-1)?.complete).toBe(true);
    expect(await orgAudit(t, "requested")).toHaveLength(2);
    expect(await orgAudit(t, "cancelled")).toHaveLength(1);
    expect(await orgAudit(t, "expedited")).toHaveLength(1);
    // users stay; the other organizations are as they were
    expect(
      await admin`select id from "user" where id = ${ownerId}`,
    ).toHaveLength(1);
    expect(await snapshotTenant(admin, w.B.tenant.tenantId)).toEqual(bBefore);
    expect(
      changed(otherBefore, await snapshotTenant(admin, other.tenantId)),
    ).toEqual(["session"]);
    expectError(
      await api(server, owner, "POST", `${ORG}/purge`, restoreBody),
      404,
      "NOT_FOUND",
    );
    expect((await api(server, owner, "GET", `${ORG}/deleted`)).body).toEqual(
      [],
    );
  }, 300_000);
});

describe("keys of a deleted organization (R3)", () => {
  const keyCredentials = (org: WorldOrg) =>
    apiCredentials(org).filter((c) => !c.name.startsWith("cookie:"));

  it("service keys and personal tokens answer 401 while the organization is deleted, and work again after the restore", async () => {
    const w = await seedWorld(admin, server);
    const owner = cookieOf(w.A, "owner");
    for (const { name, credential } of keyCredentials(w.A)) {
      expect(
        (await api(server, credential, "GET", PROJECTS)).status,
        name,
      ).toBe(200);
    }
    expect((await api(server, owner, "DELETE", ORG)).status).toBe(200);
    for (const { name, credential } of keyCredentials(w.A)) {
      const res = await api(server, credential, "GET", PROJECTS);
      expect(res.status, `R3 ${name} ${JSON.stringify(res.body)}`).toBe(401);
    }
    expect(
      (
        await api(server, owner, "POST", `${ORG}/restore`, {
          organizationId: w.A.tenant.tenantId,
        })
      ).status,
    ).toBe(200);
    for (const { name, credential } of keyCredentials(w.A)) {
      expect(
        (await api(server, credential, "GET", PROJECTS)).status,
        `restored ${name}`,
      ).toBe(200);
    }
  }, 120_000);

  it("they still answer 401 after the sweep removed the organization", async () => {
    const w = await seedWorld(admin, server);
    const t = w.A.tenant.tenantId;
    const owner = cookieOf(w.A, "owner");
    expect((await api(server, owner, "DELETE", ORG)).status).toBe(200);
    expect(
      (await api(server, owner, "POST", `${ORG}/purge`, { organizationId: t }))
        .status,
    ).toBe(200);
    await runTaskUntil(server, "purge:sweep", async () => {
      const [row] = await admin<
        { n: number }[]
      >`select count(*)::int as n from organization where id = ${t}`;
      return row?.n === 0;
    });
    for (const { name, credential } of keyCredentials(w.A)) {
      const res = await api(server, credential, "GET", PROJECTS);
      expect(res.status, `R3 purged ${name} ${JSON.stringify(res.body)}`).toBe(
        401,
      );
    }
  }, 120_000);
});

describe("organization delete: errors", () => {
  const A = (): WorldOrg => shared.A;

  it.each([
    ["delete", "DELETE", ORG, undefined],
    ["delete-impact", "GET", `${ORG}/delete-impact`, undefined],
    [
      "transfer-ownership",
      "POST",
      `${ORG}/transfer-ownership`,
      { memberId: "x" },
    ],
  ] as const)(
    "%s: admin, member, viewer and every key get 403 and nothing changes",
    async (label, method, path, body) => {
      const before = await snapshotTenant(admin, A().tenant.tenantId);
      for (const { name, credential } of apiCredentials(A()).filter(
        (c) => c.name !== "cookie:owner",
      )) {
        expectError(
          await api(server, credential, method, path, body),
          403,
          "FORBIDDEN",
          `${label} ${name}`,
        );
      }
      expect(await snapshotTenant(admin, A().tenant.tenantId)).toEqual(before);
      expect(await ingest(A().ingestKey)).toBe(200);
    },
  );

  it.each([["deleted-projects", "GET", `${ORG}/deleted-projects`]] as const)(
    "%s: member, viewer and every key get 403",
    async (label, method, path) => {
      for (const { name, credential } of apiCredentials(A()).filter(
        (c) => c.name !== "cookie:owner" && c.name !== "cookie:admin",
      )) {
        expectError(
          await api(server, credential, method, path),
          403,
          "FORBIDDEN",
          `${label} ${name}`,
        );
      }
    },
  );

  it("restore: a non-owner gets 403 before the marker is looked at, the owner gets 404 on a live organization", async () => {
    const before = await snapshotTenant(admin, A().tenant.tenantId);
    const body = { organizationId: A().tenant.tenantId };
    expectError(
      await api(server, cookieOf(A(), "admin"), "POST", `${ORG}/restore`, body),
      403,
      "FORBIDDEN",
    );
    expectError(
      await api(server, cookieOf(A(), "owner"), "POST", `${ORG}/restore`, body),
      404,
      "NOT_FOUND",
    );
    expectError(
      await api(server, cookieOf(A(), "owner"), "POST", `${ORG}/purge`, body),
      404,
      "NOT_FOUND",
    );
    expectError(
      await api(
        server,
        cookieOf(A(), "owner"),
        "GET",
        `${ORG}/pending-impact?organizationId=${A().tenant.tenantId}`,
      ),
      404,
      "NOT_FOUND",
    );
    expect(await snapshotTenant(admin, A().tenant.tenantId)).toEqual(before);
  });

  it("another organization's id in the body or the query changes nothing in either organization", async () => {
    const aBefore = await snapshotTenant(admin, shared.A.tenant.tenantId);
    const bBefore = await snapshotTenant(admin, shared.B.tenant.tenantId);
    const owner = cookieOf(shared.A, "owner");
    const body = { organizationId: shared.B.tenant.tenantId };
    expectError(
      await api(server, owner, "POST", `${ORG}/restore`, body),
      403,
      "FORBIDDEN",
      "restore",
    );
    expectError(
      await api(server, owner, "POST", `${ORG}/purge`, body),
      404,
      "NOT_FOUND",
      "purge",
    );
    expectError(
      await api(
        server,
        owner,
        "GET",
        `${ORG}/pending-impact?organizationId=${shared.B.tenant.tenantId}`,
      ),
      404,
      "NOT_FOUND",
      "pending-impact",
    );
    expect(await snapshotTenant(admin, shared.A.tenant.tenantId)).toEqual(
      aBefore,
    );
    expect(await snapshotTenant(admin, shared.B.tenant.tenantId)).toEqual(
      bBefore,
    );
  });

  it.each([
    ["restore: missing organizationId", `${ORG}/restore`, {}],
    ["restore: empty organizationId", `${ORG}/restore`, { organizationId: "" }],
    ["purge: missing organizationId", `${ORG}/purge`, {}],
    ["purge: wrong type", `${ORG}/purge`, { organizationId: 5 }],
    ["transfer: missing memberId", `${ORG}/transfer-ownership`, {}],
    ["transfer: empty memberId", `${ORG}/transfer-ownership`, { memberId: "" }],
  ] as const)(
    "%s answers 400 VALIDATION and changes nothing",
    async (label, path, body) => {
      const before = await snapshotTenant(admin, shared.A.tenant.tenantId);
      expectError(
        await api(server, cookieOf(shared.A, "owner"), "POST", path, body),
        400,
        "VALIDATION",
        label,
      );
      expect(await snapshotTenant(admin, shared.A.tenant.tenantId)).toEqual(
        before,
      );
    },
  );

  it("pending-impact without the query parameter answers 400 VALIDATION", async () => {
    expectError(
      await api(
        server,
        cookieOf(shared.A, "owner"),
        "GET",
        `${ORG}/pending-impact`,
      ),
      400,
      "VALIDATION",
    );
  });

  it("a session without an active organization gets 409 NO_ACTIVE_ORGANIZATION on the tenant routes, and empty lists elsewhere", async () => {
    const user = await seedUser(admin);
    const c: Credential = { cookie: user.cookie };
    for (const [method, path, body] of [
      ["DELETE", ORG, undefined],
      ["GET", `${ORG}/delete-impact`, undefined],
      ["GET", `${ORG}/deleted-projects`, undefined],
      ["POST", `${ORG}/transfer-ownership`, { memberId: "x" }],
    ] as const) {
      expectError(
        await api(server, c, method, path, body),
        409,
        "NO_ACTIVE_ORGANIZATION",
        `${method} ${path}`,
      );
    }
    expect((await api(server, c, "GET", `${ORG}/deleted`)).body).toEqual([]);
    const impact = accountDeleteImpactSchema.parse(
      (await api(server, c, "GET", "/api/v1/account/delete-impact")).body,
    );
    expect(impact.blockedBy).toEqual([]);
  });

  it.each([
    ["GET", `${ORG}/deleted`, undefined],
    ["GET", `${ORG}/deleted-projects`, undefined],
    ["GET", `${ORG}/delete-impact`, undefined],
    ["GET", `${ORG}/pending-impact?organizationId=x`, undefined],
    ["GET", "/api/v1/account/delete-impact", undefined],
    ["DELETE", ORG, undefined],
    ["POST", `${ORG}/restore`, { organizationId: "x" }],
    ["POST", `${ORG}/purge`, { organizationId: "x" }],
    ["POST", `${ORG}/transfer-ownership`, { memberId: "x" }],
  ] as const)(
    "%s %s without a session answers 401",
    async (method, path, body) => {
      const res = await fetch(`${server.baseUrl}${path}`, {
        method,
        headers: { origin: server.baseUrl, "content-type": "application/json" },
        ...(body === undefined ? {} : { body: JSON.stringify(body) }),
      });
      expect(res.status).toBe(401);
      expect(errorSchema.parse(await res.json()).code).toBe("UNAUTHORIZED");
    },
  );
});

describe("transfer ownership", () => {
  it("refuses the edge cases without a trace, then hands the owner role over", async () => {
    const w = await seedWorld(admin, server);
    const t = w.A.tenant.tenantId;
    const owner = cookieOf(w.A, "owner");
    const memberIdOf = async (userId: string): Promise<string> => {
      const [row] = await admin<
        { id: string }[]
      >`select id from member where user_id = ${userId} and organization_id in (${w.A.tenant.tenantId}, ${w.B.tenant.tenantId}) limit 1`;
      if (!row) throw new Error("no member");
      return row.id;
    };
    const roles = async (): Promise<Record<string, string>> =>
      Object.fromEntries(
        (
          await admin<
            { user_id: string; role: string }[]
          >`select user_id, role from member where organization_id = ${t}`
        ).map((m) => [m.user_id, m.role]),
      );
    const transfer = (cookie: Credential, memberId: string) =>
      api(server, cookie, "POST", `${ORG}/transfer-ownership`, { memberId });
    const bBefore = await snapshotTenant(admin, w.B.tenant.tenantId);

    const before = await snapshotTenant(admin, t);
    const ownerMember = await memberIdOf(w.A.userIds.owner);
    const viewerMember = await memberIdOf(w.A.userIds.viewer);
    const bMember = await memberIdOf(w.B.userIds.member);
    expectError(await transfer(owner, ownerMember), 404, "NOT_FOUND", "self");
    expectError(
      await transfer(owner, "member-missing"),
      404,
      "NOT_FOUND",
      "unknown",
    );
    expectError(
      await transfer(owner, bMember),
      404,
      "NOT_FOUND",
      "other organization",
    );
    expectError(
      await transfer(cookieOf(w.A, "admin"), viewerMember),
      403,
      "FORBIDDEN",
      "admin",
    );
    expectError(
      await transfer(cookieOf(w.A, "member"), viewerMember),
      403,
      "FORBIDDEN",
      "member",
    );
    expectError(
      await transfer(cookieOf(w.A, "viewer"), viewerMember),
      403,
      "FORBIDDEN",
      "viewer",
    );
    // already an owner (a co-owner set by SQL, the API has no other way in this block)
    await admin`update member set role = 'owner' where id = ${viewerMember}`;
    const withCoOwner = await snapshotTenant(admin, t);
    expectError(
      await transfer(owner, viewerMember),
      409,
      "CONFLICT",
      "already owner",
    );
    expect(await snapshotTenant(admin, t)).toEqual(withCoOwner);
    await admin`update member set role = 'viewer' where id = ${viewerMember}`;
    expect(await snapshotTenant(admin, t)).toEqual(before);

    // success: member -> owner, owner -> admin, nobody else changes
    const memberMember = await memberIdOf(w.A.userIds.member);
    const done = await transfer(owner, memberMember);
    expect(done.status, JSON.stringify(done.body)).toBe(200);
    expect(done.body).toEqual({ ok: true });
    expect(await roles()).toEqual({
      [w.A.userIds.owner]: "admin",
      [w.A.userIds.admin]: "admin",
      [w.A.userIds.member]: "owner",
      [w.A.userIds.viewer]: "viewer",
    });
    expect(changed(before, await snapshotTenant(admin, t))).toEqual(["member"]);
    expect(await snapshotTenant(admin, w.B.tenant.tenantId)).toEqual(bBefore);
    // read back: the roles at once, and the former owner cannot delete the organization
    const roleOf = async (c: Credential): Promise<unknown> =>
      z
        .object({ role: z.string() })
        .parse(
          (
            await api(
              server,
              c,
              "GET",
              `${AUTH}/organization/get-active-member-role`,
            )
          ).body,
        ).role;
    expect(await roleOf(owner)).toBe("admin");
    expect(await roleOf(cookieOf(w.A, "member"))).toBe("owner");
    expectError(
      await api(server, owner, "DELETE", ORG),
      403,
      "FORBIDDEN",
      "former owner",
    );
    expect(await ingest(w.A.ingestKey)).toBe(200);
    // the new owner is an owner (impact answers 200)
    expect(
      (
        await api(
          server,
          cookieOf(w.A, "member"),
          "GET",
          `${ORG}/delete-impact`,
        )
      ).status,
    ).toBe(200);
  }, 120_000);
});

describe("account delete", () => {
  it("request -> link marks the sole-member organization and removes the user", async () => {
    const solo = await seedTenant(admin, "acct-solo");
    const shared2 = await seedTenant(admin, "acct-shared");
    const email = `acct-${solo.tenantId}@example.test`;
    const cookie = await seedSession(admin, solo, undefined, "owner", email);
    const [user] = await admin<
      { id: string }[]
    >`select id from "user" where email = ${email}`;
    if (!user) throw new Error("no user");
    const userId = user.id;
    // also a plain member of an organization that has its own owner
    await seedSession(admin, shared2, undefined, "member", email);
    await seedSession(admin, shared2, undefined, "owner");
    const c: Credential = { cookie };
    const token = z.object({ id: z.string() }).parse(
      (
        await api(server, c, "POST", "/api/v1/account/personal-tokens", {
          name: "acct",
          expiresInDays: 30,
        })
      ).body,
    );
    const soloBefore = await snapshotTenant(admin, solo.tenantId);
    const sharedBefore = await snapshotTenant(admin, shared2.tenantId);

    const impact = accountDeleteImpactSchema.parse(
      (await api(server, c, "GET", "/api/v1/account/delete-impact")).body,
    );
    expect(impact.blockedBy).toEqual([]);
    expect(impact.impact.alsoDeletesOrganizations).toEqual(["acct-solo"]);
    expect(impact.impact).toMatchObject({
      projects: 1,
      environments: 1,
      activeApiKeys: 1,
    });

    // request: a verification row, no other change
    const requested = await api(server, c, "POST", `${AUTH}/delete-user`, {});
    expect(requested.status, JSON.stringify(requested.body)).toBe(200);
    const rows = await admin<{ identifier: string; expires_at: Date }[]>`
      select identifier, expires_at from verification where identifier like 'delete-account-%' and value = ${userId}`;
    expect(rows).toHaveLength(1);
    const linkToken = (rows[0]?.identifier ?? "").replace(
      "delete-account-",
      "",
    );
    const ttl = (rows[0]?.expires_at.getTime() ?? 0) - Date.now();
    expect(ttl).toBeGreaterThan(23 * 3_600_000);
    expect(ttl).toBeLessThanOrEqual(24 * 3_600_000);
    expect(
      await admin`select id from "user" where id = ${userId}`,
    ).toHaveLength(1);
    expect(await markerOf(solo.tenantId)).toBeUndefined();
    expect(await snapshotTenant(admin, solo.tenantId)).toEqual(soloBefore);
    expect(await snapshotTenant(admin, shared2.tenantId)).toEqual(sharedBefore);

    // the user opens it
    const done = await api(
      server,
      c,
      "GET",
      `${AUTH}/delete-user/callback?token=${linkToken}`,
    );
    expect(done.status, JSON.stringify(done.body)).toBe(200);
    expect(done.body).toMatchObject({ success: true });
    expect(
      await admin`select 1 from verification where identifier = ${`delete-account-${linkToken}`}`,
    ).toEqual([]);
    expect(await admin`select id from "user" where id = ${userId}`).toEqual([]);
    expect(
      await admin`select id from session where user_id = ${userId}`,
    ).toEqual([]);
    expect(
      await admin`select id from member where user_id = ${userId}`,
    ).toEqual([]);
    // the sole-member organization is marked, with everything under it
    const marker = await markerOf(solo.tenantId);
    expect(marker?.requested_by).toBe(userId);
    expect(
      (await projectsOf(solo.tenantId)).every(
        (p) => p.deleted_at?.getTime() === marker?.requested_at.getTime(),
      ),
    ).toBe(true);
    expect(
      (await envsOf(solo.tenantId)).every(
        (e) => e.deleted_at?.getTime() === marker?.requested_at.getTime(),
      ),
    ).toBe(true);
    expect(
      (await keysOf(solo.tenantId)).every(
        (k) => k.revoked_at?.getTime() === marker?.requested_at.getTime(),
      ),
    ).toBe(true);
    const audit = await orgAudit(solo.tenantId, "requested");
    expect(audit).toHaveLength(1);
    expect(audit[0]).toMatchObject({ requested_by: userId, project_id: null });
    expect(await ingest(solo.secret)).toBe(401);
    // not removed: the personal token row; the other organization keeps its data and its owner
    expect(
      await admin`select id from apikey where id = ${token.id}`,
    ).toHaveLength(1);
    expect(await markerOf(shared2.tenantId)).toBeUndefined();
    expect(
      await admin`select id from organization where id = ${shared2.tenantId}`,
    ).toHaveLength(1);
    expect(
      (await projectsOf(shared2.tenantId)).every((p) => p.deleted_at === null),
    ).toBe(true);
    expect(await ingest(shared2.secret)).toBe(200);
    expect(
      await admin`select id from member where organization_id = ${shared2.tenantId}`,
    ).toHaveLength(1);
    // read back: the session is gone
    expectError(
      await api(server, c, "GET", "/api/v1/account/delete-impact"),
      401,
      "UNAUTHORIZED",
    );
  }, 120_000);

  it("a link opened by another user answers 404 and leaves the token (catalogue 19: a wrong value leaves it)", async () => {
    const t = await seedTenant(admin, "acct-foreign");
    const email = `acct-foreign-${t.tenantId}@example.test`;
    const cookie = await seedSession(admin, t, undefined, "owner", email);
    const [user] = await admin<
      { id: string }[]
    >`select id from "user" where email = ${email}`;
    if (!user) throw new Error("no user");
    const userId = user.id;
    const stranger = await seedSession(
      admin,
      await seedTenant(admin, "acct-stranger"),
    );
    const before = await snapshotTenant(admin, t.tenantId);
    expect(
      (await api(server, { cookie }, "POST", `${AUTH}/delete-user`, {})).status,
    ).toBe(200);
    const [row] = await admin<
      { identifier: string }[]
    >`select identifier from verification where identifier like 'delete-account-%' and value = ${userId}`;
    const linkToken = (row?.identifier ?? "").replace("delete-account-", "");
    const foreign = await api(
      server,
      { cookie: stranger },
      "GET",
      `${AUTH}/delete-user/callback?token=${linkToken}`,
    );
    expect(foreign.status, JSON.stringify(foreign.body)).toBe(404);
    expect(
      await admin`select 1 from verification where identifier = ${`delete-account-${linkToken}`}`,
    ).toHaveLength(1);
    expect(
      await admin`select id from "user" where id = ${userId}`,
    ).toHaveLength(1);
    expect(await markerOf(t.tenantId)).toBeUndefined();
    expect(await snapshotTenant(admin, t.tenantId)).toEqual(before);
  }, 60_000);

  it("a link with an unknown token answers 404 and changes nothing", async () => {
    const t = await seedTenant(admin, "acct-bad-token");
    const cookie = await seedSession(admin, t);
    const before = await snapshotTenant(admin, t.tenantId);
    const res = await api(
      server,
      { cookie },
      "GET",
      `${AUTH}/delete-user/callback?token=nope`,
    );
    expect(res.status, JSON.stringify(res.body)).toBe(404);
    expect(await snapshotTenant(admin, t.tenantId)).toEqual(before);
  });
});
