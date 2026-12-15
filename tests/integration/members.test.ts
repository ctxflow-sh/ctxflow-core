import { randomUUID } from "node:crypto";
import postgres from "postgres";
import { afterAll, beforeAll, describe, expect, inject, it } from "vitest";
import {
  getRaw,
  postTraces,
  sendJson,
  startServer,
  type RunningServer,
} from "./harness.ts";
import { seedSession, seedTenant, seedUser, type Tenant } from "./seed.ts";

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

const AUTH = "/api/auth/organization";

/** Member row id of the session's user in the tenant. */
async function memberId(t: Tenant, cookie: string): Promise<string> {
  const res = await getRaw(server, cookie, `${AUTH}/get-active-member`);
  expect(res.status).toBe(200);
  return ((await res.json()) as { id: string }).id;
}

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
              name: "members-it",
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

describe("L1 invite, accept, remove", () => {
  it("removes the member's access and keeps the environment's key ingesting", async () => {
    const t = await seedTenant(admin, "l1");
    const owner = await seedSession(admin, t);
    const invitee = await seedUser(admin);

    const invited = await sendJson(
      server,
      owner,
      "POST",
      `${AUTH}/invite-member`,
      {
        email: invitee.email,
        role: "member",
      },
    );
    expect(invited.status).toBe(200);
    const { id: invitationId } = (await invited.json()) as { id: string };

    const accepted = await sendJson(
      server,
      invitee.cookie,
      "POST",
      `${AUTH}/accept-invitation`,
      {
        invitationId,
      },
    );
    expect(accepted.status).toBe(200);

    const listed = await getRaw(server, owner, `${AUTH}/list-members`);
    const { members } = (await listed.json()) as {
      members: { id: string; userId: string; role: string }[];
    };
    const added = members.find((m) => m.userId === invitee.userId);
    expect(added?.role).toBe("member");

    // The invitee works in the organization (the session became active on accept).
    expect(
      (await getRaw(server, invitee.cookie, "/api/v1/projects")).status,
    ).toBe(200);
    // A key the member creates belongs to the environment, not to the member.
    const createdKey = await sendJson(
      server,
      invitee.cookie,
      "POST",
      `/api/v1/projects/${t.projectId}/environments/${t.environmentId}/api-keys`,
      { name: "by-member" },
    );
    expect(createdKey.status).toBe(200);
    const { secret: memberKey } = (await createdKey.json()) as {
      secret: string;
    };
    expect((await postTraces(server, memberKey, OTLP)).status).toBe(200);

    const removed = await sendJson(
      server,
      owner,
      "POST",
      `${AUTH}/remove-member`,
      {
        memberIdOrEmail: added?.id,
      },
    );
    expect(removed.status).toBe(200);

    expect(
      (await getRaw(server, invitee.cookie, "/api/v1/projects")).status,
    ).toBe(403);
    expect((await postTraces(server, t.secret, OTLP)).status).toBe(200);
    expect((await postTraces(server, memberKey, OTLP)).status).toBe(200);
  });
});

describe("L4 roles and the last owner", () => {
  it("never removes, demotes or lets the last owner leave (409)", async () => {
    const t = await seedTenant(admin, "l4-last");
    const owner = await seedSession(admin, t);
    const ownerMember = await memberId(t, owner);

    const demote = await sendJson(
      server,
      owner,
      "POST",
      `${AUTH}/update-member-role`,
      {
        memberId: ownerMember,
        role: "admin",
      },
    );
    expect(demote.status).toBe(409);
    const remove = await sendJson(
      server,
      owner,
      "POST",
      `${AUTH}/remove-member`,
      {
        memberIdOrEmail: ownerMember,
      },
    );
    expect(remove.status).toBe(409);
    const leave = await sendJson(server, owner, "POST", `${AUTH}/leave`, {
      organizationId: t.tenantId,
    });
    expect(leave.status).toBe(409);
    const [row] =
      await admin`select role from member where id = ${ownerMember}`;
    expect(row?.role).toBe("owner");
  });

  it("an admin gets 403 on an owner and on granting owner; an owner can grant owner", async () => {
    const t = await seedTenant(admin, "l4-admin");
    const owner = await seedSession(admin, t);
    const adminCookie = await seedSession(admin, t, undefined, "admin");
    const memberCookie = await seedSession(admin, t, undefined, "member");
    const ownerMember = await memberId(t, owner);
    const adminMember = await memberId(t, adminCookie);
    const plainMember = await memberId(t, memberCookie);

    const change = (cookie: string, id: string, role: string) =>
      sendJson(server, cookie, "POST", `${AUTH}/update-member-role`, {
        memberId: id,
        role,
      });

    expect((await change(adminCookie, ownerMember, "member")).status).toBe(403);
    expect((await change(adminCookie, plainMember, "owner")).status).toBe(403);
    expect((await change(adminCookie, adminMember, "owner")).status).toBe(403);
    const removeOwner = await sendJson(
      server,
      adminCookie,
      "POST",
      `${AUTH}/remove-member`,
      {
        memberIdOrEmail: ownerMember,
      },
    );
    expect(removeOwner.status).toBe(403);
    const rolesNow = async () =>
      Object.fromEntries(
        (
          await admin`select id, role from member where organization_id = ${t.tenantId}`
        ).map((r) => [r.id, r.role]),
      );
    expect(await rolesNow()).toEqual({
      [ownerMember]: "owner",
      [adminMember]: "admin",
      [plainMember]: "member",
    });

    // The owner makes a co-owner; with two owners one can then be demoted.
    expect((await change(owner, plainMember, "owner")).status).toBe(200);
    expect((await change(owner, plainMember, "viewer")).status).toBe(200);
  });

  it("transfers ownership: target becomes owner, caller becomes admin", async () => {
    const t = await seedTenant(admin, "l4-transfer");
    const owner = await seedSession(admin, t);
    const target = await seedSession(admin, t, undefined, "member");
    const ownerMember = await memberId(t, owner);
    const targetMember = await memberId(t, target);

    const res = await sendJson(
      server,
      owner,
      "POST",
      "/api/v1/organization/transfer-ownership",
      {
        memberId: targetMember,
      },
    );
    expect(res.status).toBe(200);
    const rows =
      await admin`select id, role from member where organization_id = ${t.tenantId}`;
    expect(Object.fromEntries(rows.map((r) => [r.id, r.role]))).toEqual({
      [ownerMember]: "admin",
      [targetMember]: "owner",
    });
    const again = await sendJson(
      server,
      owner,
      "POST",
      "/api/v1/organization/transfer-ownership",
      {
        memberId: targetMember,
      },
    );
    expect(again.status).toBe(403);
  });
});

describe("members part: member and viewer", () => {
  it.each(["member", "viewer"] as const)(
    "%s gets 403 on role change and removal",
    async (role) => {
      const t = await seedTenant(admin, `d4-${role}`);
      const owner = await seedSession(admin, t);
      const actor = await seedSession(admin, t, undefined, role);
      const other = await seedSession(admin, t, undefined, "viewer");
      const otherMember = await memberId(t, other);
      void owner;

      const change = await sendJson(
        server,
        actor,
        "POST",
        `${AUTH}/update-member-role`,
        {
          memberId: otherMember,
          role: "admin",
        },
      );
      expect(change.status).toBe(403);
      const remove = await sendJson(
        server,
        actor,
        "POST",
        `${AUTH}/remove-member`,
        {
          memberIdOrEmail: otherMember,
        },
      );
      expect(remove.status).toBe(403);
      const transfer = await sendJson(
        server,
        actor,
        "POST",
        "/api/v1/organization/transfer-ownership",
        {
          memberId: otherMember,
        },
      );
      expect(transfer.status).toBe(403);
      const [after] =
        await admin`select role from member where id = ${otherMember}`;
      expect(after?.role).toBe("viewer");
      const [still] =
        await admin`select id from member where id = ${otherMember}`;
      expect(still?.id).toBe(otherMember);
    },
  );
});

/** The sign-in link that the log transport wrote for `email`, once it shows in the server output. */
async function loggedMagicLink(email: string): Promise<string> {
  for (let i = 0; i < 40; i++) {
    const line = server
      .output()
      .split("\n")
      .find((l) => l.includes(`mail: to ${email}: Your ctxflow sign-in link`));
    const url = line === undefined ? null : /https?:\/\/[^\s"\\]+/.exec(line);
    if (url !== null) return url[0];
    await new Promise((r) => setTimeout(r, 100));
  }
  throw new Error(`no sign-in link was logged for ${email}`);
}

/** Asks for a magic link for `email`, follows it and returns where the server sends the browser. */
async function signUpByMagicLink(email: string): Promise<string> {
  const asked = await sendJson(
    server,
    "",
    "POST",
    "/api/auth/sign-in/magic-link",
    {
      email,
    },
  );
  expect(asked.status).toBe(200);
  const link = await fetch(await loggedMagicLink(email), {
    redirect: "manual",
  });
  return link.headers.get("location") ?? "";
}

describe("closed sign-up (default)", () => {
  it("refuses a new uninvited email and lets an invited one create an account", async () => {
    const t = await seedTenant(admin, "signup");
    const owner = await seedSession(admin, t);
    const id = randomUUID();
    const invited = `invited-${id}@example.test`;
    const stranger = `stranger-${id}@example.test`;

    const invite = await sendJson(
      server,
      owner,
      "POST",
      `${AUTH}/invite-member`,
      {
        email: invited,
        role: "member",
      },
    );
    expect(invite.status).toBe(200);

    expect(await signUpByMagicLink(stranger)).toContain("error=signup_closed");
    expect(
      await admin`select id from "user" where email = ${stranger}`,
    ).toHaveLength(0);

    expect(await signUpByMagicLink(invited)).not.toContain("error=");
    expect(
      await admin`select id from "user" where email = ${invited}`,
    ).toHaveLength(1);
  });
});
