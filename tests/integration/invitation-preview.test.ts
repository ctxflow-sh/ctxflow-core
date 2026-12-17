import { randomUUID } from "node:crypto";
import postgres from "postgres";
import { afterAll, beforeAll, describe, expect, inject, it } from "vitest";
import { startServer, type RunningServer } from "./harness.ts";
import { seedSession, seedTenant, type Tenant } from "./seed.ts";

let admin: postgres.Sql;
let server: RunningServer;
let tenant: Tenant;
const INVITER = `inviter-${randomUUID()}@example.test`;

beforeAll(async () => {
  admin = postgres(inject("adminUrl"));
  server = await startServer();
  tenant = await seedTenant(admin, "invitation-preview");
  await seedSession(admin, tenant, undefined, "owner", INVITER);
});

afterAll(async () => {
  server?.process.kill("SIGTERM");
  await admin.end();
});

/**
 * Inserts an invitation of the tenant, sent by the inviter, and returns its id. SQL, because the API
 * gives every invitation a 48 h expiry and the status `pending`: an expired or answered row cannot be made.
 */
async function invite(
  email: string,
  status = "pending",
  expires = "1 day",
): Promise<string> {
  const id = randomUUID().replaceAll("-", "");
  await admin`insert into invitation (id, organization_id, email, role, status, expires_at, inviter_id)
    values (${id}, ${tenant.tenantId}, ${email}, 'member', ${status}, now() + ${expires}::interval,
      (select id from "user" where email = ${INVITER}))`;
  return id;
}

const preview = (id: string) =>
  fetch(`${server.baseUrl}/api/v1/invitation-preview/${id}`);

describe("invitation preview", () => {
  it("tells the holder of a pending id what the invitation says, and whether the account exists", async () => {
    const stranger = `stranger-${randomUUID()}@example.test`;
    const res = await preview(await invite(stranger));
    expect(res.status).toBe(200);
    expect(await res.json()).toEqual({
      organizationName: "invitation-preview",
      inviterEmail: INVITER,
      role: "member",
      email: stranger,
      accountExists: false,
    });

    // An account with that email (the invitation is in another case): the person signs in.
    const known = `known-${randomUUID()}@example.test`;
    await admin`insert into "user" (id, name, email, email_verified) values (${`usr-${randomUUID()}`}, 'Known', ${known}, true)`;
    const second = await preview(await invite(known.toUpperCase()));
    expect(await second.json()).toMatchObject({ accountExists: true });
  });

  it("returns nothing for an unknown, expired, cancelled or answered invitation", async () => {
    const email = `gone-${randomUUID()}@example.test`;
    const ids = [
      "no-such-invitation-id",
      "x",
      await invite(email, "pending", "-1 hour"),
      await invite(email, "canceled"),
      await invite(email, "accepted"),
    ];
    for (const id of ids) {
      const res = await preview(id);
      expect(res.status, id).toBe(404);
      expect(await res.text(), id).not.toContain(email);
    }
  });
});

describe("invitation preview, catalogue §1", () => {
  it("is read only, answers a null role as member, and 404s a deleted organization and a malformed id", async () => {
    const email = `ro-${randomUUID()}@example.test`;
    const id = await invite(email);
    await admin`update invitation set role = null where id = ${id}`;
    const rows = async () =>
      admin`select * from invitation where organization_id = ${tenant.tenantId} order by id`;
    const before = await rows();
    const ok = await preview(id);
    expect(ok.status).toBe(200);
    expect(await ok.json()).toMatchObject({ role: "member", email });
    expect(await rows()).toEqual(before);

    // The id shape is ^[A-Za-z0-9_-]{16,64}$: a short id and a long one are the same 404.
    for (const bad of ["a".repeat(15), "a".repeat(65), `${"a".repeat(16)}.x`]) {
      const res = await preview(bad);
      expect(res.status, bad).toBe(404);
    }

    // SQL: the marker is what the owner's delete writes (that flow is another block); the row is
    // removed again to show the preview is served once the marker is gone.
    await admin`insert into organization_deletion (tenant_id) values (${tenant.tenantId})`;
    try {
      expect((await preview(id)).status).toBe(404);
    } finally {
      await admin`delete from organization_deletion where tenant_id = ${tenant.tenantId}`;
    }
    expect((await preview(id)).status).toBe(200);
  });
});
