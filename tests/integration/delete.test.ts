import postgres from "postgres";
import { afterAll, beforeAll, describe, expect, inject, it } from "vitest";
import {
  getRaw,
  postTraces,
  sendJson,
  runTaskUntil,
  startServer,
  type RunningServer,
} from "./harness.ts";
import { seedSession, seedTenant, type Tenant } from "./seed.ts";
import { snapshotTenant } from "./world.ts";
import type { OrgRole } from "../../shared/access";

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

const AUTH = "/api/auth";
const OTLP = {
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
              name: "delete-it",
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

/** User id and email behind a session cookie. */
async function whoami(cookie: string): Promise<{ id: string; email: string }> {
  const res = await getRaw(server, cookie, `${AUTH}/get-session`);
  const body = (await res.json()) as { user: { id: string; email: string } };
  return body.user;
}

/** A member of the tenant with `role`: its cookie and its user id. */
async function seedMember(
  t: Tenant,
  role: OrgRole,
): Promise<{ cookie: string; userId: string }> {
  const cookie = await seedSession(admin, t, undefined, role);
  return { cookie, userId: (await whoami(cookie)).id };
}

/** Starts an account delete and returns the status of the request step. */
async function requestAccountDelete(cookie: string): Promise<Response> {
  return sendJson(server, cookie, "POST", `${AUTH}/delete-user`, {});
}

/** The token of the delete-account email, read from the verification row (the mail goes to the log). */
async function deleteToken(userId: string): Promise<string> {
  const [row] = await admin<{ identifier: string }[]>`
    select identifier from verification
    where identifier like 'delete-account-%' and value = ${userId}
    order by created_at desc limit 1`;
  if (!row) throw new Error("no delete-account verification row");
  return row.identifier.replace("delete-account-", "");
}

/** The whole flow: request, read the token, open the link as the user. Returns the link's response. */
async function deleteAccount(
  cookie: string,
  userId: string,
): Promise<Response> {
  const requested = await requestAccountDelete(cookie);
  expect(requested.status, await requested.clone().text()).toBe(200);
  const token = await deleteToken(userId);
  return getRaw(server, cookie, `${AUTH}/delete-user/callback?token=${token}`);
}

const userExists = async (userId: string): Promise<boolean> =>
  (await admin`select 1 from "user" where id = ${userId}`).length > 0;

describe("L2 co-owners and the account delete", () => {
  it("an owner makes a co-owner; one owner deletes their account; the org and the environment stay", async () => {
    const t = await seedTenant(admin, "l2");
    const first = await seedMember(t, "owner");
    const second = await seedMember(t, "member");
    const secondMember = (
      await admin<
        { id: string }[]
      >`select id from member where user_id = ${second.userId}`
    )[0]?.id;

    // The owner grants owner to the member.
    const granted = await sendJson(
      server,
      first.cookie,
      "POST",
      `${AUTH}/organization/update-member-role`,
      { memberId: secondMember, role: "owner" },
    );
    expect(granted.status).toBe(200);

    const deleted = await deleteAccount(first.cookie, first.userId);
    expect(deleted.status, await deleted.clone().text()).toBe(200);
    expect(await userExists(first.userId)).toBe(false);

    // The organization, its environment and its key are untouched, and ingestion works.
    const [org] =
      await admin`select id from organization where id = ${t.tenantId}`;
    expect(org?.id).toBe(t.tenantId);
    const marked =
      await admin`select 1 from organization_deletion where tenant_id = ${t.tenantId}`;
    expect(marked).toHaveLength(0);
    expect((await postTraces(server, t.secret, OTLP)).status).toBe(200);
    expect(
      (await getRaw(server, second.cookie, "/api/v1/projects")).status,
    ).toBe(200);
    // The session of the deleted user is gone.
    expect(
      (await getRaw(server, first.cookie, "/api/v1/projects")).status,
    ).toBe(401);
  });

  it("deletes the organization of a sole member with the account", async () => {
    const t = await seedTenant(admin, "l2-alone");
    const only = await seedMember(t, "owner");

    const impact = await getRaw(
      server,
      only.cookie,
      "/api/v1/account/delete-impact",
    );
    const body = (await impact.json()) as {
      impact: { alsoDeletesOrganizations: string[]; activeApiKeys: number };
      blockedBy: unknown[];
    };
    expect(body.blockedBy).toEqual([]);
    expect(body.impact.alsoDeletesOrganizations).toEqual(["l2-alone"]);
    expect(body.impact.activeApiKeys).toBe(1);

    const deleted = await deleteAccount(only.cookie, only.userId);
    expect(deleted.status, await deleted.clone().text()).toBe(200);
    expect(await userExists(only.userId)).toBe(false);
    // The organization is marked (purged after the grace period) and its key stops at once.
    const marked =
      await admin`select requested_by from organization_deletion where tenant_id = ${t.tenantId}`;
    expect(marked).toHaveLength(1);
    expect((await postTraces(server, t.secret, OTLP)).status).toBe(401);
  });
});

describe("L3 sole owner with other members", () => {
  it("answers 409 on the request and on the link until ownership moves", async () => {
    const t = await seedTenant(admin, "l3");
    const owner = await seedMember(t, "owner");
    await seedMember(t, "viewer");
    await seedMember(t, "viewer");

    const impact = await getRaw(
      server,
      owner.cookie,
      "/api/v1/account/delete-impact",
    );
    const info = (await impact.json()) as {
      blockedBy: {
        id: string;
        organization: string;
        members: number;
        others: Record<string, number>;
      }[];
    };
    expect(info.blockedBy).toEqual([
      { id: t.tenantId, organization: "l3", members: 3, others: { viewer: 2 } },
    ]);

    const snapshotBefore = await snapshotTenant(admin, t.tenantId);
    const requested = await requestAccountDelete(owner.cookie);
    expect(requested.status).toBe(409);
    // A refused request stores no token and changes nothing (catalogue 18: no trace).
    expect(
      await admin`select 1 from verification where identifier like 'delete-account-%' and value = ${owner.userId}`,
    ).toHaveLength(0);
    expect(await snapshotTenant(admin, t.tenantId)).toEqual(snapshotBefore);
    // Even with a valid link the delete stops (the check also runs before the user is removed).
    await admin`insert into verification (id, identifier, value, expires_at)
      values (${`ver-${t.tenantId}`}, 'delete-account-l3token', ${owner.userId}, now() + interval '1 hour')`;
    const link = await getRaw(
      server,
      owner.cookie,
      `${AUTH}/delete-user/callback?token=l3token`,
    );
    expect(link.status).toBe(409);
    expect(await userExists(owner.userId)).toBe(true);
    expect(await snapshotTenant(admin, t.tenantId)).toEqual(snapshotBefore);
    expect(
      await admin`select 1 from organization_deletion where tenant_id = ${t.tenantId}`,
    ).toHaveLength(0);

    // Hand the owner role to a viewer: the account can go and the organization stays.
    const [target] = await admin<{ id: string }[]>`
      select id from member where organization_id = ${t.tenantId} and role = 'viewer' limit 1`;
    const transfer = await sendJson(
      server,
      owner.cookie,
      "POST",
      "/api/v1/organization/transfer-ownership",
      { memberId: target?.id },
    );
    expect(transfer.status).toBe(200);
    // The former owner is an admin now and can leave.
    const deleted = await deleteAccount(owner.cookie, owner.userId);
    expect(deleted.status, await deleted.clone().text()).toBe(200);
    expect(await userExists(owner.userId)).toBe(false);
    const [still] =
      await admin`select id from organization where id = ${t.tenantId}`;
    expect(still?.id).toBe(t.tenantId);
    expect((await postTraces(server, t.secret, OTLP)).status).toBe(200);
  });
});

/** Rows of every table that carries `tenant_id` (the audit outlives what it describes), plus the Better Auth ones. */
async function rowsOfTenant(tenantId: string): Promise<Record<string, number>> {
  const tables = await admin<{ table_name: string }[]>`
    select c.table_name from information_schema.columns c
    join information_schema.tables t
      on t.table_schema = c.table_schema and t.table_name = c.table_name and t.table_type = 'BASE TABLE'
    where c.table_schema = 'public' and c.column_name = 'tenant_id' and c.table_name <> 'purge_audit'
    order by c.table_name`;
  const counts: Record<string, number> = {};
  for (const { table_name } of tables) {
    const [row] = await admin<{ n: number }[]>`
      select count(*)::int as n from ${admin(table_name)} where tenant_id = ${tenantId}`;
    counts[table_name] = row?.n ?? 0;
  }
  for (const table of ["member", "invitation"]) {
    const [row] = await admin<{ n: number }[]>`
      select count(*)::int as n from ${admin(table)} where organization_id = ${tenantId}`;
    counts[table] = row?.n ?? 0;
  }
  const [org] = await admin<{ n: number }[]>`
    select count(*)::int as n from organization where id = ${tenantId}`;
  counts.organization = org?.n ?? 0;
  return counts;
}

/** The rows of a tenant that no background job changes (background jobs add derived ones). */
async function stableRows(tenantId: string): Promise<Record<string, number>> {
  const all = await rowsOfTenant(tenantId);
  return Object.fromEntries(
    [
      "organization",
      "member",
      "project",
      "environment",
      "api_key",
      "evidence_event",
      "evidence_chain_head",
    ].map((table) => [table, all[table]]),
  );
}

describe("L5 delete the organization", () => {
  it("members lose access at once, keys stop, and after the grace period nothing is left", async () => {
    const a = await seedTenant(admin, "l5-a");
    const b = await seedTenant(admin, "l5-b");
    const ownerA = await seedMember(a, "owner");
    const adminA = await seedMember(a, "admin");
    const memberA = await seedMember(a, "member");
    const viewerA = await seedMember(a, "viewer");
    const ownerB = await seedMember(b, "owner");
    expect((await postTraces(server, a.secret, OTLP)).status).toBe(200);
    expect((await postTraces(server, b.secret, OTLP)).status).toBe(200);
    const bBefore = await stableRows(b.tenantId);

    // A pending invitation.
    const invited = await sendJson(
      server,
      ownerA.cookie,
      "POST",
      `${AUTH}/organization/invite-member`,
      { email: "invitee-l5@example.test", role: "member" },
    );
    expect(invited.status).toBe(200);
    const { id: invitationId } = (await invited.json()) as { id: string };

    // The impact shows real counts.
    const impactRes = await getRaw(
      server,
      ownerA.cookie,
      "/api/v1/organization/delete-impact",
    );
    expect(impactRes.status).toBe(200);
    const impact = (await impactRes.json()) as {
      membersLosingAccess: Record<string, number>;
      projects: number;
      environments: number;
      spans: number;
      activeApiKeys: number;
      lastIngestAt: string | null;
    };
    expect(impact.membersLosingAccess).toEqual({
      owner: 1,
      admin: 1,
      member: 1,
      viewer: 1,
    });
    expect(impact.projects).toBe(1);
    expect(impact.environments).toBe(1);
    expect(impact.spans).toBeGreaterThan(0);
    expect(impact.activeApiKeys).toBe(1);
    expect(impact.lastIngestAt).not.toBeNull();

    // An admin cannot delete the organization; nothing changes.
    expect(
      (
        await sendJson(
          server,
          adminA.cookie,
          "DELETE",
          "/api/v1/organization",
          undefined,
        )
      ).status,
    ).toBe(403);
    expect((await postTraces(server, a.secret, OTLP)).status).toBe(200);

    const deleted = await sendJson(
      server,
      ownerA.cookie,
      "DELETE",
      "/api/v1/organization",
      undefined,
    );
    expect(deleted.status, await deleted.clone().text()).toBe(200);
    expect(
      ((await deleted.json()) as { activeOrganizationId: string | null })
        .activeOrganizationId,
    ).toBeNull();

    // At once: every member loses access, the key stops, the invitation is cancelled.
    // Their only organization is gone, so their session has no active organization (409).
    for (const m of [ownerA, adminA, memberA, viewerA]) {
      const status = (await getRaw(server, m.cookie, "/api/v1/projects"))
        .status;
      expect(status).toBe(409);
    }
    // A member whose session still points at the deleted organization gets 403, not data.
    await admin`update session set active_organization_id = ${a.tenantId} where user_id = ${viewerA.userId}`;
    expect(
      (await getRaw(server, viewerA.cookie, "/api/v1/projects")).status,
    ).toBe(403);
    // An admin whose session still points at it cannot create a project in it either.
    await admin`update session set active_organization_id = ${a.tenantId} where user_id = ${adminA.userId}`;
    expect(
      (
        await sendJson(server, adminA.cookie, "POST", "/api/v1/projects", {
          name: "late",
        })
      ).status,
    ).toBe(403);
    expect((await postTraces(server, a.secret, OTLP)).status).toBe(401);
    const [inv] =
      await admin`select status from invitation where id = ${invitationId}`;
    expect(inv?.status).toBe("canceled");
    // The organization endpoints of Better Auth are closed for it, and its list hides it.
    const members = await getRaw(
      server,
      memberA.cookie,
      `${AUTH}/organization/list-members?organizationId=${a.tenantId}`,
    );
    expect(members.status).toBe(403);
    // By slug too: Better Auth resolves `organizationSlug` as well as the id.
    const bySlug = await getRaw(
      server,
      memberA.cookie,
      `${AUTH}/organization/get-full-organization?organizationSlug=${a.tenantId}`,
    );
    expect(bySlug.status).toBe(403);
    const activeBySlug = await sendJson(
      server,
      memberA.cookie,
      "POST",
      `${AUTH}/organization/set-active`,
      { organizationSlug: a.tenantId },
    );
    expect(activeBySlug.status).toBe(403);
    const listed = (await (
      await getRaw(server, memberA.cookie, `${AUTH}/organization/list`)
    ).json()) as { id: string }[];
    expect(listed.map((o) => o.id)).not.toContain(a.tenantId);
    // Better Auth's own organization delete is off.
    const own = await sendJson(
      server,
      ownerB.cookie,
      "POST",
      `${AUTH}/organization/delete`,
      { organizationId: b.tenantId },
    );
    expect(own.status).toBe(404);
    // Deleting it again is refused (403) for whoever still reaches it: the organization is marked.
    await admin`update session set active_organization_id = ${a.tenantId} where user_id = ${ownerA.userId}`;
    expect(
      (
        await sendJson(
          server,
          ownerA.cookie,
          "DELETE",
          "/api/v1/organization",
          undefined,
        )
      ).status,
    ).toBe(403);

    // The other organization is untouched.
    expect((await postTraces(server, b.secret, OTLP)).status).toBe(200);
    expect(
      (await getRaw(server, ownerB.cookie, "/api/v1/projects")).status,
    ).toBe(200);
    // Its own ingest after the delete adds one span event (the resource and scope are deduplicated).
    expect(await stableRows(b.tenantId)).toEqual({
      ...bBefore,
      evidence_event: (bBefore.evidence_event ?? 0) + 1,
    });

    // Past the grace period (the test sets the time; the 7 days are in the database), the sweep
    // purges the organization: nothing of it is left in any table.
    await admin`update organization_deletion set requested_at = now() - interval '8 days' where tenant_id = ${a.tenantId}`;
    await admin`update environment set deleted_at = now() - interval '8 days' where tenant_id = ${a.tenantId}`;
    await admin`update project set deleted_at = now() - interval '8 days' where tenant_id = ${a.tenantId}`;
    await runTaskUntil(server, "purge:sweep", async () => {
      const [row] = await admin<{ n: number }[]>`
        select count(*)::int as n from organization where id = ${a.tenantId}`;
      return row?.n === 0;
    });
    const after = await rowsOfTenant(a.tenantId);
    expect(
      Object.values(after).every((n) => n === 0),
      JSON.stringify(after),
    ).toBe(true);
    expect(await stableRows(b.tenantId)).toEqual({
      ...bBefore,
      evidence_event: (bBefore.evidence_event ?? 0) + 1,
    });
  }, 360_000);
});

describe("delete and rename permissions", () => {
  it.each(["member", "viewer"] as const)(
    "%s gets 403 on rename, delete and the impact of a project and an environment",
    async (role) => {
      const t = await seedTenant(admin, `d4-del-${role}`);
      const actor = await seedMember(t, role);
      const project = `/api/v1/projects/${t.projectId}`;
      const env = `${project}/environments/${t.environmentId}`;
      for (const [method, path, body] of [
        ["PATCH", project, { name: "x" }],
        ["DELETE", project, undefined],
        ["PATCH", env, { name: "x" }],
        ["DELETE", env, undefined],
      ] as const) {
        const res = await sendJson(server, actor.cookie, method, path, body);
        expect(res.status, `${method} ${path}`).toBe(403);
      }
      for (const path of [`${project}/delete-impact`, `${env}/delete-impact`]) {
        expect((await getRaw(server, actor.cookie, path)).status).toBe(403);
      }
      expect(
        (
          await getRaw(
            server,
            actor.cookie,
            "/api/v1/organization/delete-impact",
          )
        ).status,
      ).toBe(403);
      expect((await postTraces(server, t.secret, OTLP)).status).toBe(200);
      const [row] =
        await admin`select name, slug, deleted_at from project where id = ${t.projectId}`;
      expect(row?.name).toBe("d4-del-" + role);
      expect(row?.deleted_at).toBeNull();
    },
  );

  it("owner and admin rename (the slug stays) and delete a project and an environment", async () => {
    const t = await seedTenant(admin, "d4-ok");
    const owner = await seedMember(t, "owner");
    const adminUser = await seedMember(t, "admin");
    const project = `/api/v1/projects/${t.projectId}`;
    const env = `${project}/environments/${t.environmentId}`;

    const renamedProject = await sendJson(
      server,
      owner.cookie,
      "PATCH",
      project,
      {
        name: "Renamed project",
      },
    );
    expect(renamedProject.status).toBe(200);
    const renamedEnv = await sendJson(server, adminUser.cookie, "PATCH", env, {
      name: "Renamed env",
    });
    expect(renamedEnv.status).toBe(200);
    const [p] =
      await admin`select name, slug from project where id = ${t.projectId}`;
    const [e] =
      await admin`select name, slug from environment where id = ${t.environmentId}`;
    expect(p).toEqual({ name: "Renamed project", slug: "d4-ok" });
    expect(e).toEqual({ name: "Renamed env", slug: "prod" });
    expect(
      (await sendJson(server, owner.cookie, "PATCH", project, { name: "  " }))
        .status,
    ).toBe(400);

    // Admin deletes the project: it is gone at once, its key stops.
    const impact = await getRaw(
      server,
      adminUser.cookie,
      `${project}/delete-impact`,
    );
    expect(impact.status).toBe(200);
    expect(
      ((await impact.json()) as { environments: number }).environments,
    ).toBe(1);
    const deleted = await sendJson(
      server,
      adminUser.cookie,
      "DELETE",
      project,
      undefined,
    );
    expect(deleted.status, await deleted.clone().text()).toBe(200);
    expect((await getRaw(server, owner.cookie, project)).status).toBe(404);
    expect((await postTraces(server, t.secret, OTLP)).status).toBe(401);
    expect(
      (await sendJson(server, owner.cookie, "DELETE", project, undefined))
        .status,
    ).toBe(404);
    expect(
      (await getRaw(server, owner.cookie, `${env}/delete-impact`)).status,
    ).toBe(404);
  });
});
