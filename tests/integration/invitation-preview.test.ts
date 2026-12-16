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

/** Inserts an invitation of the tenant, sent by the inviter, and returns its id. */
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
