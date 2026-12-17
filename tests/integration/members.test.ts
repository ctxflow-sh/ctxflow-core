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
import {
  allCredentials,
  api,
  seedWorld,
  snapshotTenant,
  type World,
} from "./world.ts";

let admin: postgres.Sql;
let server: RunningServer;
let world: World;

beforeAll(async () => {
  admin = postgres(inject("adminUrl"));
  server = await startServer();
  world = await seedWorld(admin, server);
});

afterAll(async () => {
  server?.process.kill("SIGTERM");
  await admin.end();
});

const AUTH = "/api/auth/organization";

/** `code` of a Better Auth error body (`{ code, message }`). */
function codeOf(body: unknown): unknown {
  return typeof body === "object" && body !== null && "code" in body
    ? body.code
    : undefined;
}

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
  it("never removes, demotes or lets the last owner leave: 409 CONFLICT, nothing changes (§14, §15, §16)", async () => {
    const t = await seedTenant(admin, "l4-last");
    const owner = await seedSession(admin, t);
    await seedSession(admin, t, undefined, "member");
    const ownerMember = await memberId(t, owner);
    const before = await snapshotTenant(admin, t.tenantId);

    for (const [route, body] of [
      ["update-member-role", { memberId: ownerMember, role: "admin" }],
      ["remove-member", { memberIdOrEmail: ownerMember }],
      ["leave", { organizationId: t.tenantId }],
    ] as const) {
      const res = await api(
        server,
        { cookie: owner },
        "POST",
        `${AUTH}/${route}`,
        body,
      );
      expectDomainRefused(res, 409, "needs at least one owner");
    }
    const [row] =
      await admin`select role from member where id = ${ownerMember}`;
    expect(row?.role).toBe("owner");
    expect(await snapshotTenant(admin, t.tenantId)).toEqual(before);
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

// Catalogue: organization-members-auth.md §14 (update role), §15 (remove), §16 (leave), §17 (set-active).

/**
 * A refusal raised by ctxflow's own rules (a `DomainError`) on a `/api/auth` route: the body has the
 * status and the catalogue message (`{ message }`) and no `code` field, so the message is the identifier.
 */
function expectDomainRefused(
  res: { status: number; body: unknown },
  status: number,
  message: string,
): void {
  expect(res.status, JSON.stringify(res.body)).toBe(status);
  const text =
    typeof res.body === "object" && res.body !== null && "message" in res.body
      ? res.body.message
      : undefined;
  expect(String(text), JSON.stringify(res.body)).toContain(message);
}

const roleOf = async (id: string): Promise<string | undefined> =>
  (await admin<{ role: string }[]>`select role from member where id = ${id}`)[0]
    ?.role;

const activeOrgOf = async (cookie: string): Promise<unknown> => {
  const res = await api(server, { cookie }, "GET", "/api/auth/get-session");
  const body = res.body;
  if (typeof body === "object" && body !== null && "session" in body) {
    const session = body.session;
    if (typeof session === "object" && session !== null) {
      return "activeOrganizationId" in session
        ? session.activeOrganizationId
        : undefined;
    }
  }
  return undefined;
};

/** A user with a seeded member row and session in `tenant`, with its email, user id and member id. */
async function addMember(
  tenant: Tenant,
  role: "owner" | "admin" | "member" | "viewer",
): Promise<{
  cookie: string;
  userId: string;
  memberId: string;
  email: string;
}> {
  const email = `m-${randomUUID()}@example.test`;
  const cookie = await seedSession(admin, tenant, undefined, role, email);
  const [row] = await admin<
    { id: string; user_id: string }[]
  >`select m.id, m.user_id from member m join "user" u on u.id = m.user_id where u.email = ${email} and m.organization_id = ${tenant.tenantId}`;
  if (row === undefined) throw new Error("member not seeded");
  return { cookie, userId: row.user_id, memberId: row.id, email };
}

describe("member lifecycle (catalogue §14, §15, §16)", () => {
  it("changes a role, removes a member, and lets another member leave, with side effects", async () => {
    const t = await seedTenant(admin, "m-life");
    const owner = await addMember(t, "owner");
    const target = await addMember(t, "viewer");
    const leaver = await addMember(t, "member");
    const bBefore = await snapshotTenant(admin, world.B.tenant.tenantId);
    const sessionOfTarget =
      await admin`select id, active_organization_id from session where user_id = ${target.userId}`;

    // Update role: response, row, other members untouched, read back.
    const changed = await api(
      server,
      { cookie: owner.cookie },
      "POST",
      `${AUTH}/update-member-role`,
      { memberId: target.memberId, role: "admin" },
    );
    expect(changed.status).toBe(200);
    expect(changed.body).toMatchObject({
      id: target.memberId,
      userId: target.userId,
      role: "admin",
    });
    expect(await roleOf(target.memberId)).toBe("admin");
    expect(await roleOf(leaver.memberId)).toBe("member");
    expect(await roleOf(owner.memberId)).toBe("owner");
    const active = await api(
      server,
      { cookie: target.cookie },
      "GET",
      `${AUTH}/get-active-member-role`,
    );
    expect(active.body).toMatchObject({ role: "admin" });
    // The new admin manages members at once (role is re-read per request).
    expect(
      (
        await api(
          server,
          { cookie: target.cookie },
          "GET",
          `${AUTH}/list-members`,
        )
      ).status,
    ).toBe(200);

    // Leave: the member row and this session's active org go; other members stay.
    const left = await api(
      server,
      { cookie: leaver.cookie },
      "POST",
      `${AUTH}/leave`,
      { organizationId: t.tenantId },
    );
    expect(left.status).toBe(200);
    expect(await roleOf(leaver.memberId)).toBeUndefined();
    expect(
      await admin`select active_organization_id from session where user_id = ${leaver.userId}`,
    ).toEqual([{ active_organization_id: null }]);
    expect(await roleOf(target.memberId)).toBe("admin");
    expect(
      JSON.stringify(
        (await api(server, { cookie: leaver.cookie }, "GET", `${AUTH}/list`))
          .body,
      ),
    ).not.toContain(t.tenantId);
    expect(await activeOrgOf(leaver.cookie)).toBeNull();

    // Remove (by email): row gone; target's session keeps its stale active org until the next tenant request.
    const removed = await api(
      server,
      { cookie: owner.cookie },
      "POST",
      `${AUTH}/remove-member`,
      { memberIdOrEmail: target.email },
    );
    expect(removed.status).toBe(200);
    expect(removed.body).toMatchObject({
      member: { id: target.memberId, userId: target.userId },
    });
    expect(await roleOf(target.memberId)).toBeUndefined();
    expect(await roleOf(owner.memberId)).toBe("owner");
    expect(
      await admin`select id, active_organization_id from session where user_id = ${target.userId}`,
    ).toEqual(sessionOfTarget);
    const gone = await api(
      server,
      { cookie: target.cookie },
      "GET",
      "/api/v1/projects",
    );
    expect(gone.status).toBe(403);
    // The refused tenant request clears the stale active org (catalogue §15 "Effects on other resources").
    expect(
      await admin`select active_organization_id from session where user_id = ${target.userId}`,
    ).toEqual([{ active_organization_id: null }]);
    expect(
      JSON.stringify(
        (
          await api(
            server,
            { cookie: owner.cookie },
            "GET",
            `${AUTH}/list-members`,
          )
        ).body,
      ),
    ).not.toContain(target.userId);
    expect(await snapshotTenant(admin, world.B.tenant.tenantId)).toEqual(
      bBefore,
    );
  });

  it("an admin removes a member and keeps their own role", async () => {
    const t = await seedTenant(admin, "m-admin-remove");
    const adminUser = await addMember(t, "admin");
    const plain = await addMember(t, "member");
    await addMember(t, "owner");
    const res = await api(
      server,
      { cookie: adminUser.cookie },
      "POST",
      `${AUTH}/remove-member`,
      { memberIdOrEmail: plain.memberId },
    );
    expect(res.status).toBe(200);
    expect(await roleOf(plain.memberId)).toBeUndefined();
    expect(await roleOf(adminUser.memberId)).toBe("admin");
  });
});

/** Digests of A and B, for "nothing changed" in both organizations. */
const bothSnapshots = async () => [
  await snapshotTenant(admin, world.A.tenant.tenantId),
  await snapshotTenant(admin, world.B.tenant.tenantId),
];

/** Status and error code of a refused call. */
function expectRefused(
  res: { status: number; body: unknown },
  status: number,
  code: string,
): void {
  expect(res.status, JSON.stringify(res.body)).toBe(status);
  expect(codeOf(res.body), JSON.stringify(res.body)).toBe(code);
}

describe("member errors (catalogue §14, §15, §16)", () => {
  it.each([
    ["update-member-role", "member"],
    ["update-member-role", "viewer"],
    ["remove-member", "member"],
    ["remove-member", "viewer"],
  ] as const)(
    "%s by %s gets 403 Forbidden and A and B are unchanged",
    async (route, actor) => {
      const before = await bothSnapshots();
      const [target] = await admin<
        { id: string }[]
      >`select id from member where organization_id = ${world.A.tenant.tenantId} and user_id = ${world.A.userIds.viewer}`;
      const res = await api(
        server,
        { cookie: world.A.cookies[actor] },
        "POST",
        `${AUTH}/${route}`,
        route === "update-member-role"
          ? { memberId: target?.id, role: "admin" }
          : { memberIdOrEmail: target?.id },
      );
      expectDomainRefused(res, 403, "Forbidden");
      expect(await bothSnapshots()).toEqual(before);
    },
  );

  it.each([
    ["update-member-role", { memberId: "x", role: "admin" }],
    ["remove-member", { memberIdOrEmail: "x" }],
    ["leave", { organizationId: "A" }],
    ["set-active", { organizationId: "A" }],
  ] as const)(
    "%s with no session gets 401 UNAUTHORIZED and A and B are unchanged",
    async (route, body) => {
      const before = await bothSnapshots();
      const res = await api(
        server,
        { cookie: "" },
        "POST",
        `${AUTH}/${route}`,
        "organizationId" in body
          ? { organizationId: world.A.tenant.tenantId }
          : body,
      );
      expectRefused(res, 401, "UNAUTHORIZED");
      expect(await bothSnapshots()).toEqual(before);
    },
  );

  it("update-member-role on a member of another organization gets 403 YOU_ARE_NOT_ALLOWED_TO_UPDATE_THIS_MEMBER (§14) and both organizations are unchanged", async () => {
    const [foreign] = await admin<
      { id: string }[]
    >`select id from member where organization_id = ${world.B.tenant.tenantId} and user_id = ${world.B.userIds.member}`;
    const before = await bothSnapshots();
    const res = await api(
      server,
      { cookie: world.A.cookies.owner },
      "POST",
      `${AUTH}/update-member-role`,
      { memberId: foreign?.id, role: "admin" },
    );
    expectRefused(res, 403, "YOU_ARE_NOT_ALLOWED_TO_UPDATE_THIS_MEMBER");
    expect(await roleOf(foreign?.id ?? "")).toBe("member");
    expect(await bothSnapshots()).toEqual(before);
  });

  it("remove-member on a member of another organization gets 400 MEMBER_NOT_FOUND (§15) and both organizations are unchanged", async () => {
    const [foreign] = await admin<
      { id: string }[]
    >`select id from member where organization_id = ${world.B.tenant.tenantId} and user_id = ${world.B.userIds.member}`;
    const before = await bothSnapshots();
    const res = await api(
      server,
      { cookie: world.A.cookies.owner },
      "POST",
      `${AUTH}/remove-member`,
      { memberIdOrEmail: foreign?.id },
    );
    expectRefused(res, 400, "MEMBER_NOT_FOUND");
    expect(await roleOf(foreign?.id ?? "")).toBe("member");
    expect(await bothSnapshots()).toEqual(before);
  });

  it("leave of an organization the caller is not in gets 400 MEMBER_NOT_FOUND", async () => {
    const before = await bothSnapshots();
    const res = await api(
      server,
      { cookie: world.A.cookies.member },
      "POST",
      `${AUTH}/leave`,
      { organizationId: world.B.tenant.tenantId },
    );
    expectRefused(res, 400, "MEMBER_NOT_FOUND");
    expect(await bothSnapshots()).toEqual(before);
  });

  // Session-only routes: a Bearer credential has no session (invite-member and cancel-invitation
  // are in invitations.test.ts, which varies the client address).
  it.each([
    ["update-member-role", { memberId: "x", role: "admin" }],
    ["remove-member", { memberIdOrEmail: "x" }],
    ["set-active", { organizationId: "x" }],
  ] as const)(
    "%s with a Bearer credential gets 401 UNAUTHORIZED and A and B are unchanged",
    async (route, body) => {
      const bearers = allCredentials(world.A).filter(
        (c) => !c.name.startsWith("cookie:"),
      );
      expect(bearers).toHaveLength(5);
      const before = await bothSnapshots();
      for (const { name, credential } of bearers) {
        const res = await api(
          server,
          credential,
          "POST",
          `${AUTH}/${route}`,
          body,
        );
        expect(res.status, `${route} ${name}`).toBe(401);
        expect(codeOf(res.body), `${route} ${name}`).toBe("UNAUTHORIZED");
      }
      expect(await bothSnapshots()).toEqual(before);
    },
  );
});

/** Roles of the members of an organization (a switch of session must not touch them). */
async function roleOfUserIn(tenantId: string): Promise<string[]> {
  return (
    await admin<
      { role: string }[]
    >`select role from member where organization_id = ${tenantId}`
  ).map((r) => r.role);
}

describe("set-active (catalogue §17)", () => {
  it("switches this session only, clears it with null, and serves the tenant reads of the new org", async () => {
    const tA = await seedTenant(admin, "sa-a");
    const tB = await seedTenant(admin, "sa-b");
    const tC = await seedTenant(admin, "sa-c");
    const email = `sa-${randomUUID()}@example.test`;
    const inA = await seedSession(admin, tA, undefined, "member", email);
    const inB = await seedSession(admin, tB, undefined, "viewer", email);
    await seedSession(admin, tC, undefined, "member", email);

    // Switch the session of A to C: the session of B stays where it was.
    const switched = await api(
      server,
      { cookie: inA },
      "POST",
      `${AUTH}/set-active`,
      { organizationId: tC.tenantId },
    );
    expect(switched.status).toBe(200);
    expect(switched.body).toMatchObject({ id: tC.tenantId });
    expect(await activeOrgOf(inA)).toBe(tC.tenantId);
    expect(await activeOrgOf(inB)).toBe(tB.tenantId);
    expect(
      (await api(server, { cookie: inA }, "GET", "/api/v1/projects")).status,
    ).toBe(200);
    expect(await roleOfUserIn(tB.tenantId)).toEqual(["viewer"]);

    // Clear: this session only.
    const cleared = await api(
      server,
      { cookie: inA },
      "POST",
      `${AUTH}/set-active`,
      { organizationId: null },
    );
    expect(cleared.status).toBe(200);
    expect(await activeOrgOf(inA)).toBeNull();
    expect(await activeOrgOf(inB)).toBe(tB.tenantId);
    expect(await roleOfUserIn(tB.tenantId)).toEqual(["viewer"]);
  });

  it.each([
    [
      "unknown id",
      { organizationId: "org-does-not-exist" },
      403,
      "USER_IS_NOT_A_MEMBER_OF_THE_ORGANIZATION",
      "cleared",
    ],
    [
      "organization of another tenant",
      { organizationId: "B" },
      403,
      "USER_IS_NOT_A_MEMBER_OF_THE_ORGANIZATION",
      "cleared",
    ],
    [
      "unknown slug",
      { organizationSlug: "slug-does-not-exist" },
      400,
      "ORGANIZATION_NOT_FOUND",
      "kept",
    ],
  ] as const)(
    "%s gets %s %s and the session active org is %s",
    async (_name, body, status, code, after) => {
      const t = await seedTenant(admin, "sa-refused");
      const cookie = await seedSession(admin, t, undefined, "member");
      const bBefore = await snapshotTenant(admin, world.B.tenant.tenantId);
      const res = await api(server, { cookie }, "POST", `${AUTH}/set-active`, {
        ...("organizationId" in body && body.organizationId === "B"
          ? { organizationId: world.B.tenant.tenantId }
          : body),
      });
      expectRefused(res, status, code);
      // BA writes a null active org on a non-member refusal (the write the catalogue names).
      expect(await activeOrgOf(cookie)).toBe(
        after === "cleared" ? null : t.tenantId,
      );
      expect(await snapshotTenant(admin, world.B.tenant.tenantId)).toEqual(
        bBefore,
      );
    },
  );
});
