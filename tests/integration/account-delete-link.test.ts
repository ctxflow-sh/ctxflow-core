import postgres from "postgres";
import { afterAll, beforeAll, describe, expect, inject, it } from "vitest";
import {
  getRaw,
  sendJson,
  startServer,
  type RunningServer,
} from "./harness.ts";
import { seedSession, seedTenant, type Tenant } from "./seed.ts";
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

const AUTH = "/api/v1/auth";

/** A member of the tenant with `role`: its session cookie, user id and member id. */
async function seedMember(
  t: Tenant,
  role: OrgRole,
): Promise<{ cookie: string; userId: string; memberId: string }> {
  const cookie = await seedSession(admin, t, undefined, role);
  const res = await getRaw(server, cookie, `${AUTH}/session`);
  const { user } = (await res.json()) as { user: { id: string } };
  const [row] = await admin<{ id: string }[]>`
    select id from member where user_id = ${user.id} and organization_id = ${t.tenantId}`;
  if (!row) throw new Error("member row missing");
  return { cookie, userId: user.id, memberId: row.id };
}

/** Requests the account delete mail and returns the token of its link (read from the verification row). */
async function requestLink(cookie: string, userId: string): Promise<string> {
  const requested = await sendJson(
    server,
    cookie,
    "POST",
    `${AUTH}/delete-user`,
    {},
  );
  expect(requested.status, await requested.clone().text()).toBe(200);
  const [row] = await admin<{ identifier: string }[]>`
    select identifier from verification
    where identifier like 'delete-account-%' and value = ${userId}
    order by created_at desc limit 1`;
  if (!row) throw new Error("no delete-account verification row");
  return row.identifier.replace("delete-account-", "");
}

const openLink = (cookie: string, token: string): Promise<Response> =>
  getRaw(server, cookie, `/api/auth/delete-user/callback?token=${token}`);

const userExists = async (userId: string): Promise<boolean> =>
  (await admin`select 1 from "user" where id = ${userId}`).length > 0;

const linkRows = async (token: string): Promise<number> =>
  (
    await admin`select 1 from verification where identifier = ${`delete-account-${token}`}`
  ).length;

const setRole = (cookie: string, memberId: string, role: OrgRole) =>
  sendJson(server, cookie, "POST", `${AUTH}/organization/update-member-role`, {
    memberId,
    role,
  });

describe("account delete by link", () => {
  it("a link refused because the user is the last owner of an organization with members stays valid until the block is gone", async () => {
    const t = await seedTenant(admin, "adl-blocked");
    const owner = await seedMember(t, "owner");
    const other = await seedMember(t, "member");

    // With a co-owner the request is accepted and a link is issued.
    expect((await setRole(owner.cookie, other.memberId, "owner")).status).toBe(
      200,
    );
    const token = await requestLink(owner.cookie, owner.userId);
    expect(await linkRows(token)).toBe(1);

    // The co-owner steps down: the user is now the last owner of an organization with other members.
    expect((await setRole(owner.cookie, other.memberId, "member")).status).toBe(
      200,
    );
    const refused = await openLink(owner.cookie, token);
    expect(refused.status).toBe(409);
    // Nothing is deleted and the link is not burnt.
    expect(await userExists(owner.userId)).toBe(true);
    expect(await linkRows(token)).toBe(1);
    expect(
      await admin`select 1 from organization_deletion where tenant_id = ${t.tenantId}`,
    ).toHaveLength(0);
    // A second try is refused the same way (not "invalid token").
    expect((await openLink(owner.cookie, token)).status).toBe(409);

    // The block goes away: the same link now deletes the account.
    expect((await setRole(owner.cookie, other.memberId, "owner")).status).toBe(
      200,
    );
    const deleted = await openLink(owner.cookie, token);
    expect(deleted.status, await deleted.clone().text()).toBe(200);
    expect(await userExists(owner.userId)).toBe(false);
    expect(await linkRows(token)).toBe(0);
    // The session of the deleted user is gone, and the organization stays.
    expect(
      (await getRaw(server, owner.cookie, "/api/v1/projects")).status,
    ).toBe(401);
    expect(
      await admin`select 1 from organization where id = ${t.tenantId}`,
    ).toHaveLength(1);
  }, 120_000);

  it("a link issued to user A and used by user B is refused and stays usable by A", async () => {
    const ta = await seedTenant(admin, "adl-a");
    const tb = await seedTenant(admin, "adl-b");
    const a = await seedMember(ta, "owner");
    const b = await seedMember(tb, "owner");
    const token = await requestLink(a.cookie, a.userId);

    const stolen = await openLink(b.cookie, token);
    expect(stolen.status).toBeGreaterThanOrEqual(400);
    expect(stolen.status).toBeLessThan(500);
    // Neither user is deleted and the link is not burnt.
    expect(await userExists(a.userId)).toBe(true);
    expect(await userExists(b.userId)).toBe(true);
    expect(await linkRows(token)).toBe(1);

    const deleted = await openLink(a.cookie, token);
    expect(deleted.status, await deleted.clone().text()).toBe(200);
    expect(await userExists(a.userId)).toBe(false);
    expect(await userExists(b.userId)).toBe(true);
    expect((await getRaw(server, a.cookie, "/api/v1/projects")).status).toBe(
      401,
    );
  }, 120_000);
});
