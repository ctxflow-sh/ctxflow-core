import { randomUUID } from "node:crypto";
import postgres from "postgres";
import { afterAll, beforeAll, describe, expect, inject, it } from "vitest";
import { startServer, type RunningServer } from "./harness.ts";
import { seedSession, seedTenant, seedUser, type Tenant } from "./seed.ts";
import {
  allCredentials,
  type ApiResponse,
  type Credential,
  seedWorld,
  snapshotTenant,
  type TenantSnapshot,
  type World,
} from "./world.ts";

// Catalogue: organization-members-auth.md §11 (invite), §12 (accept), §13 (cancel), §1 (preview).

let admin: postgres.Sql;
let server: RunningServer;
let world: World;

beforeAll(async () => {
  admin = postgres(inject("adminUrl"));
  // Every request comes from a new client address: invite-member is rate limited per address.
  server = await startServer({ CTXFLOW_TRUSTED_IP_HEADER: "x-test-client-ip" });
  world = await seedWorld(admin, server);
});

afterAll(async () => {
  server?.process.kill("SIGTERM");
  await admin.end();
});

const AUTH = "/api/auth/organization";

let clients = 0;
/** `api` of `world.ts` from a new client address each time (or from `fixedIp`). */
async function api(
  srv: Pick<RunningServer, "baseUrl">,
  credential: Credential,
  method: "GET" | "POST",
  path: string,
  body?: unknown,
  fixedIp?: string,
): Promise<ApiResponse> {
  const ip =
    fixedIp ?? `10.8.${Math.floor(clients / 250)}.${(clients++ % 250) + 1}`;
  const headers: Record<string, string> = {
    "x-test-client-ip": ip,
    origin: srv.baseUrl,
  };
  if ("cookie" in credential) headers.cookie = credential.cookie;
  else headers.authorization = `Bearer ${credential.bearer}`;
  if (body !== undefined) headers["content-type"] = "application/json";
  const res = await fetch(`${srv.baseUrl}${path}`, {
    method,
    headers,
    ...(body === undefined ? {} : { body: JSON.stringify(body) }),
  });
  const text = await res.text();
  const isJson = (res.headers.get("content-type") ?? "").includes("json");
  return {
    status: res.status,
    body: text === "" ? null : isJson ? (JSON.parse(text) as unknown) : text,
    headers: res.headers,
  };
}

interface InvitationRow {
  id: string;
  organization_id: string;
  email: string;
  role: string | null;
  status: string;
  inviter_id: string;
  expires_at: Date;
}

const invitationRow = async (id: string): Promise<InvitationRow | undefined> =>
  (
    await admin<
      InvitationRow[]
    >`select id, organization_id, email, role, status, inviter_id, expires_at from invitation where id = ${id}`
  )[0];

const memberRows = (tenantId: string) =>
  admin<
    { user_id: string; role: string }[]
  >`select user_id, role from member where organization_id = ${tenantId} order by user_id`;

const hoursFromNow = (date: Date): number =>
  (date.getTime() - Date.now()) / 3_600_000;

/** `code` of a Better Auth error body (`{ code, message }`). */
function codeOf(body: unknown): unknown {
  return typeof body === "object" && body !== null && "code" in body
    ? body.code
    : undefined;
}

function idOf(body: unknown): string {
  if (typeof body === "object" && body !== null && "id" in body) {
    if (typeof body.id === "string") return body.id;
  }
  throw new Error("body without id");
}

/** A fresh organization with an owner (own members, so seat limits of the shared world never matter). */
async function freshOrg(label: string): Promise<{
  tenant: Tenant;
  owner: string;
  ownerId: string;
}> {
  const tenant = await seedTenant(admin, label);
  const email = `owner-${randomUUID()}@example.test`;
  const owner = await seedSession(admin, tenant, undefined, "owner", email);
  const [user] = await admin<
    { id: string }[]
  >`select id from "user" where email = ${email}`;
  if (user === undefined) throw new Error("owner not seeded");
  return { tenant, owner, ownerId: user.id };
}

/**
 * An old OAuth grant left behind, a state the API does not create in this flow: SQL seeds a
 * consent, a refresh token and an access token for `userId` in each organization of `orgs`, and the
 * same three for `otherUserId` in the first one. After an accept for `orgs[0]` only the rows of
 * `userId` for that organization must go.
 */
async function seedGrants(
  userId: string,
  otherUserId: string,
  orgs: string[],
): Promise<{ clientId: string; expectedAfterAccept: string[] }> {
  const clientId = `grant-client-${randomUUID()}`;
  await admin`insert into oauth_client (id, client_id, redirect_uris) values (${clientId}, ${clientId}, ${["http://localhost/cb"]})`;
  const keep: string[] = [];
  const rows: [string, string, string][] = [
    ...orgs.map((org): [string, string, string] => [userId, org, "u"]),
    [otherUserId, orgs[0] ?? "", "o"],
  ];
  for (const [user, org, who] of rows) {
    const tag = `${who}-${org}`;
    await admin`insert into oauth_consent (id, client_id, user_id, reference_id, scopes, created_at, updated_at)
      values (${`consent-${tag}-${clientId}`}, ${clientId}, ${user}, ${org}, ${["openid"]}, now(), now())`;
    await admin`insert into oauth_refresh_token (id, token, client_id, user_id, reference_id, expires_at, created_at, scopes)
      values (${`refresh-${tag}-${clientId}`}, ${`refresh-${tag}-${clientId}`}, ${clientId}, ${user}, ${org}, now() + interval '1 day', now(), ${["openid"]})`;
    await admin`insert into oauth_access_token (id, token, client_id, user_id, reference_id, expires_at, created_at, scopes)
      values (${`access-${tag}-${clientId}`}, ${`access-${tag}-${clientId}`}, ${clientId}, ${user}, ${org}, now() + interval '1 day', now(), ${["openid"]})`;
    if (!(user === userId && org === orgs[0])) {
      for (const kind of ["consent", "refresh", "access"]) {
        keep.push(`${kind}-${tag}-${clientId}`);
      }
    }
  }
  return { clientId, expectedAfterAccept: keep.sort() };
}

/** Ids of the consent, refresh and access rows of a seeded client. */
async function grantsOf(clientId: string): Promise<string[]> {
  const rows = await admin<{ id: string }[]>`
    select id from oauth_consent where client_id = ${clientId}
    union all select id from oauth_refresh_token where client_id = ${clientId}
    union all select id from oauth_access_token where client_id = ${clientId}`;
  return rows.map((r) => r.id).sort();
}

describe("invitation lifecycle (catalogue §11, §12, §13, §1)", () => {
  it("invites, previews, resends, accepts and refuses a second accept", async () => {
    const { tenant, owner, ownerId } = await freshOrg("inv-life");
    const invitee = await seedUser(admin);
    const other = await seedUser(admin);
    const membersBefore = await memberRows(tenant.tenantId);
    const grants = await seedGrants(invitee.userId, other.userId, [
      tenant.tenantId,
      world.B.tenant.tenantId,
    ]);
    const bBefore = await snapshotTenant(admin, world.B.tenant.tenantId);

    // Invite (email in upper case: stored lower-cased).
    const invited = await api(
      server,
      { cookie: owner },
      "POST",
      `${AUTH}/invite-member`,
      { email: invitee.email.toUpperCase(), role: "viewer" },
    );
    expect(invited.status).toBe(200);
    const id = idOf(invited.body);
    expect(invited.body).toMatchObject({
      organizationId: tenant.tenantId,
      email: invitee.email,
      role: "viewer",
      status: "pending",
      inviterId: ownerId,
    });
    const row = await invitationRow(id);
    expect(row).toMatchObject({
      organization_id: tenant.tenantId,
      email: invitee.email,
      role: "viewer",
      status: "pending",
      inviter_id: ownerId,
    });
    // BA default: 48 hours.
    expect(hoursFromNow(row?.expires_at ?? new Date(0))).toBeGreaterThan(47);
    expect(hoursFromNow(row?.expires_at ?? new Date(0))).toBeLessThan(49);
    // No member is created by an invitation; other tenants do not change.
    expect(await memberRows(tenant.tenantId)).toEqual(membersBefore);
    expect(await snapshotTenant(admin, world.B.tenant.tenantId)).toEqual(
      bBefore,
    );

    // Read back: BA list, BA get, public preview.
    const listed = await api(
      server,
      { cookie: owner },
      "GET",
      `${AUTH}/list-invitations?organizationId=${tenant.tenantId}`,
    );
    expect(listed.status).toBe(200);
    expect(JSON.stringify(listed.body)).toContain(id);
    const got = await api(
      server,
      { cookie: invitee.cookie },
      "GET",
      `${AUTH}/get-invitation?id=${id}`,
    );
    expect(got.status).toBe(200);
    expect(got.body).toMatchObject({ id, status: "pending" });
    const preview = await api(
      server,
      { cookie: "" },
      "GET",
      `/api/v1/invitation-preview/${id}`,
    );
    expect(preview.status).toBe(200);
    expect(preview.body).toMatchObject({
      role: "viewer",
      email: invitee.email,
      accountExists: true,
    });

    // Re-invite without resend: refused, row unchanged.
    const again = await api(
      server,
      { cookie: owner },
      "POST",
      `${AUTH}/invite-member`,
      { email: invitee.email, role: "viewer" },
    );
    expect(again.status).toBe(400);
    expect(codeOf(again.body)).toBe(
      "USER_IS_ALREADY_INVITED_TO_THIS_ORGANIZATION",
    );
    expect(await invitationRow(id)).toEqual(row);

    // Resend: same row, later expiry, same status.
    // SQL: the expiry is shortened by hand so that the renewal to 48 h is visible.
    await admin`update invitation set expires_at = now() + interval '1 hour' where id = ${id}`;
    const resent = await api(
      server,
      { cookie: owner },
      "POST",
      `${AUTH}/invite-member`,
      { email: invitee.email, role: "viewer", resend: true },
    );
    expect(resent.status).toBe(200);
    expect(idOf(resent.body)).toBe(id);
    const renewed = await invitationRow(id);
    expect(renewed).toEqual({ ...row, expires_at: renewed?.expires_at });
    expect(hoursFromNow(renewed?.expires_at ?? new Date(0))).toBeGreaterThan(
      47,
    );
    expect(
      await admin`select id from invitation where organization_id = ${tenant.tenantId}`,
    ).toHaveLength(1);

    // Accept by another user: refused (403 not the recipient), no trace.
    const wrong = await api(
      server,
      { cookie: other.cookie },
      "POST",
      `${AUTH}/accept-invitation`,
      { invitationId: id },
    );
    expect(wrong.status).toBe(403);
    expect(codeOf(wrong.body)).toBe(
      "YOU_ARE_NOT_THE_RECIPIENT_OF_THE_INVITATION",
    );
    expect(await invitationRow(id)).toEqual(renewed);
    expect(await memberRows(tenant.tenantId)).toEqual(membersBefore);

    // Accept by the recipient.
    const otherSession = await admin<
      { id: string; active_organization_id: string | null }[]
    >`select id, active_organization_id from session where user_id = ${other.userId}`;
    const accepted = await api(
      server,
      { cookie: invitee.cookie },
      "POST",
      `${AUTH}/accept-invitation`,
      { invitationId: id },
    );
    expect(accepted.status).toBe(200);
    expect(accepted.body).toMatchObject({
      invitation: { id, status: "accepted" },
      member: {
        userId: invitee.userId,
        organizationId: tenant.tenantId,
        role: "viewer",
      },
    });
    expect((await invitationRow(id))?.status).toBe("accepted");
    expect(await memberRows(tenant.tenantId)).toHaveLength(
      membersBefore.length + 1,
    );
    expect(
      await admin`select role from member where organization_id = ${tenant.tenantId} and user_id = ${invitee.userId}`,
    ).toEqual([expect.objectContaining({ role: "viewer" })]);
    const sessions = await admin<
      { active_organization_id: string | null }[]
    >`select active_organization_id from session where user_id = ${invitee.userId}`;
    expect(sessions.map((s) => s.active_organization_id)).toEqual([
      tenant.tenantId,
    ]);
    // Other users' sessions did not move.
    expect(
      await admin`select id, active_organization_id from session where user_id = ${other.userId}`,
    ).toEqual(otherSession);

    // The invitee's OAuth grants for the inviting organization are revoked (§12); the rest stay.
    expect(await grantsOf(grants.clientId)).toEqual(grants.expectedAfterAccept);

    // Read back.
    const session = await api(
      server,
      { cookie: invitee.cookie },
      "GET",
      "/api/auth/get-session",
    );
    expect(session.body).toMatchObject({
      session: { activeOrganizationId: tenant.tenantId },
    });
    const orgs = await api(
      server,
      { cookie: invitee.cookie },
      "GET",
      `${AUTH}/list`,
    );
    expect(JSON.stringify(orgs.body)).toContain(tenant.tenantId);
    const members = await api(
      server,
      { cookie: owner },
      "GET",
      `${AUTH}/list-members`,
    );
    expect(JSON.stringify(members.body)).toContain(invitee.userId);
    expect(
      (
        await api(
          server,
          { cookie: "" },
          "GET",
          `/api/v1/invitation-preview/${id}`,
        )
      ).status,
    ).toBe(404);

    // Second accept: refused, nothing changed.
    const countBefore = (await memberRows(tenant.tenantId)).length;
    const second = await api(
      server,
      { cookie: invitee.cookie },
      "POST",
      `${AUTH}/accept-invitation`,
      { invitationId: id },
    );
    expect(second.status).toBe(400);
    expect(codeOf(second.body)).toBe("INVITATION_NOT_FOUND");
    expect(await memberRows(tenant.tenantId)).toHaveLength(countBefore);
  });

  it("an admin cancels a pending invitation: the link stops working", async () => {
    const { tenant, owner } = await freshOrg("inv-cancel");
    const adminCookie = await seedSession(admin, tenant, undefined, "admin");
    const invitee = await seedUser(admin);
    const sibling = await api(
      server,
      { cookie: owner },
      "POST",
      `${AUTH}/invite-member`,
      { email: `sibling-${randomUUID()}@example.test`, role: "member" },
    );
    const invited = await api(
      server,
      { cookie: owner },
      "POST",
      `${AUTH}/invite-member`,
      { email: invitee.email, role: "member" },
    );
    const id = idOf(invited.body);
    const siblingBefore = await invitationRow(idOf(sibling.body));
    const membersBefore = await memberRows(tenant.tenantId);
    const sessionsBefore =
      await admin`select id, active_organization_id from session where user_id = ${invitee.userId}`;

    const canceled = await api(
      server,
      { cookie: adminCookie },
      "POST",
      `${AUTH}/cancel-invitation`,
      { invitationId: id },
    );
    expect(canceled.status).toBe(200);
    expect(canceled.body).toMatchObject({ id, status: "canceled" });
    expect((await invitationRow(id))?.status).toBe("canceled");
    // Must not change: other invitations, members, sessions.
    expect(await invitationRow(idOf(sibling.body))).toEqual(siblingBefore);
    expect(await memberRows(tenant.tenantId)).toEqual(membersBefore);
    expect(
      await admin`select id, active_organization_id from session where user_id = ${invitee.userId}`,
    ).toEqual(sessionsBefore);

    // Read back: preview 404, accept 400.
    expect(
      (
        await api(
          server,
          { cookie: "" },
          "GET",
          `/api/v1/invitation-preview/${id}`,
        )
      ).status,
    ).toBe(404);
    const accept = await api(
      server,
      { cookie: invitee.cookie },
      "POST",
      `${AUTH}/accept-invitation`,
      { invitationId: id },
    );
    expect(accept.status).toBe(400);
    expect(codeOf(accept.body)).toBe("INVITATION_NOT_FOUND");
    expect(await memberRows(tenant.tenantId)).toEqual(membersBefore);
  });
});

describe("invite-member errors (catalogue §11)", () => {
  const A = () => world.A;
  const B = () => world.B;
  const snapshots = async (): Promise<[TenantSnapshot, TenantSnapshot]> => [
    await snapshotTenant(admin, A().tenant.tenantId),
    await snapshotTenant(admin, B().tenant.tenantId),
  ];

  it.each([
    [
      "member",
      "member",
      "YOU_ARE_NOT_ALLOWED_TO_INVITE_USERS_TO_THIS_ORGANIZATION",
    ],
    [
      "viewer",
      "member",
      "YOU_ARE_NOT_ALLOWED_TO_INVITE_USERS_TO_THIS_ORGANIZATION",
    ],
    ["admin", "owner", "YOU_ARE_NOT_ALLOWED_TO_INVITE_USER_WITH_THIS_ROLE"],
  ] as const)(
    "%s inviting as %s gets 403 %s and nothing changes",
    async (actor, role, code) => {
      const before = await snapshots();
      const res = await api(
        server,
        { cookie: A().cookies[actor] },
        "POST",
        `${AUTH}/invite-member`,
        { email: `x-${randomUUID()}@example.test`, role },
      );
      expect(res.status, JSON.stringify(res.body)).toBe(403);
      expect(codeOf(res.body), JSON.stringify(res.body)).toBe(code);
      expect(await snapshots()).toEqual(before);
    },
  );

  it("an invalid email gets 400 INVALID_EMAIL and nothing changes", async () => {
    const before = await snapshots();
    const res = await api(
      server,
      { cookie: A().cookies.owner },
      "POST",
      `${AUTH}/invite-member`,
      { email: "not-an-email", role: "member" },
    );
    expect(res.status, JSON.stringify(res.body)).toBe(400);
    expect(codeOf(res.body)).toBe("INVALID_EMAIL");
    expect(await snapshots()).toEqual(before);
  });

  it("an unknown role gets 400 with no code and a message that starts with ROLE_NOT_FOUND: <role>, and nothing changes", async () => {
    const before = await snapshots();
    const res = await api(
      server,
      { cookie: A().cookies.owner },
      "POST",
      `${AUTH}/invite-member`,
      { email: "someone@example.test", role: "superuser" },
    );
    expect(res.status, JSON.stringify(res.body)).toBe(400);
    expect(codeOf(res.body)).toBeUndefined();
    const message =
      typeof res.body === "object" && res.body !== null && "message" in res.body
        ? res.body.message
        : undefined;
    expect(typeof message === "string" && message).toMatch(
      /^ROLE_NOT_FOUND: superuser/,
    );
    expect(await snapshots()).toEqual(before);
  });

  it("an existing member gets 400 USER_IS_ALREADY_A_MEMBER and nothing changes", async () => {
    const [member] = await admin<
      { email: string }[]
    >`select email from "user" where id = ${A().userIds.member}`;
    const before = await snapshots();
    const res = await api(
      server,
      { cookie: A().cookies.owner },
      "POST",
      `${AUTH}/invite-member`,
      { email: member?.email, role: "member" },
    );
    expect(res.status).toBe(400);
    expect(codeOf(res.body)).toBe(
      "USER_IS_ALREADY_A_MEMBER_OF_THIS_ORGANIZATION",
    );
    expect(await snapshots()).toEqual(before);
  });

  it("no session gets 401; the owner of A inviting into B gets 400 MEMBER_NOT_FOUND and B is unchanged", async () => {
    const before = await snapshots();
    const anon = await api(
      server,
      { cookie: "" },
      "POST",
      `${AUTH}/invite-member`,
      { email: "anon@example.test", role: "member" },
    );
    expect(anon.status, JSON.stringify(anon.body)).toBe(401);
    expect(codeOf(anon.body)).toBe("UNAUTHORIZED");
    expect(await snapshots()).toEqual(before);
    const cross = await api(
      server,
      { cookie: A().cookies.owner },
      "POST",
      `${AUTH}/invite-member`,
      {
        email: "cross@example.test",
        role: "member",
        organizationId: B().tenant.tenantId,
      },
    );
    expect(cross.status).toBe(400);
    expect(codeOf(cross.body)).toBe("MEMBER_NOT_FOUND");
    expect(await snapshots()).toEqual(before);
  });
});

describe("session-only routes and rate limit (catalogue §11, §13)", () => {
  it.each(["invite-member", "cancel-invitation"] as const)(
    "%s with a Bearer credential gets 401 UNAUTHORIZED and A and B are unchanged",
    async (route) => {
      const bearers = allCredentials(world.A).filter(
        (c) => !c.name.startsWith("cookie:"),
      );
      expect(bearers).toHaveLength(5);
      const before = [
        await snapshotTenant(admin, world.A.tenant.tenantId),
        await snapshotTenant(admin, world.B.tenant.tenantId),
      ];
      for (const { name, credential } of bearers) {
        const res = await api(
          server,
          credential,
          "POST",
          `${AUTH}/${route}`,
          route === "invite-member"
            ? { email: `bearer-${randomUUID()}@example.test`, role: "member" }
            : { invitationId: "x" },
        );
        expect(res.status, `${route} ${name}`).toBe(401);
        expect(codeOf(res.body), `${route} ${name}`).toBe("UNAUTHORIZED");
      }
      expect([
        await snapshotTenant(admin, world.A.tenant.tenantId),
        await snapshotTenant(admin, world.B.tenant.tenantId),
      ]).toEqual(before);
    },
  );

  it("limits invite-member to 10 per 60 s per client address: the 11th gets 429 and writes no row", async () => {
    const { tenant, owner } = await freshOrg("inv-rate");
    const ip = "10.77.0.1";
    const invite = () =>
      api(
        server,
        { cookie: owner },
        "POST",
        `${AUTH}/invite-member`,
        { email: `rate-${randomUUID()}@example.test`, role: "member" },
        ip,
      );
    for (let i = 1; i <= 10; i++) {
      const res = await invite();
      expect(res.status, `invite ${i}: ${JSON.stringify(res.body)}`).toBe(200);
    }
    const limited = await invite();
    expect(limited.status).toBe(429);
    expect(
      await admin`select id from invitation where organization_id = ${tenant.tenantId}`,
    ).toHaveLength(10);
  });
});

describe("accept and cancel errors (catalogue §12, §13)", () => {
  /**
   * An invitation of A, sent by A's owner, inserted by SQL: the API gives every invitation a 48 h
   * expiry and the status `pending`, so an expired or an already canceled row can only be built here.
   */
  async function pending(
    email: string,
    expires = "1 day",
    status = "pending",
    org = world.A,
  ): Promise<string> {
    const id = randomUUID().replaceAll("-", "");
    await admin`insert into invitation (id, organization_id, email, role, status, expires_at, inviter_id)
      values (${id}, ${org.tenant.tenantId}, ${email}, 'member', ${status}, now() + ${expires}::interval, ${org.userIds.owner})`;
    return id;
  }

  it.each([
    ["unknown id", "no-such-invitation", 400, "INVITATION_NOT_FOUND"],
    ["expired", "expired", 400, "INVITATION_NOT_FOUND"],
    ["canceled", "canceled", 400, "INVITATION_NOT_FOUND"],
  ] as const)(
    "accept: %s gets %s %s with no trace",
    async (_name, kind, status, code) => {
      const invitee = await seedUser(admin);
      const id =
        kind === "no-such-invitation"
          ? "no-such-invitation"
          : await pending(
              invitee.email,
              kind === "expired" ? "-1 hour" : "1 day",
              kind === "canceled" ? "canceled" : "pending",
            );
      const before = await snapshotTenant(admin, world.A.tenant.tenantId);
      const row = await invitationRow(id);
      const res = await api(
        server,
        { cookie: invitee.cookie },
        "POST",
        `${AUTH}/accept-invitation`,
        { invitationId: id },
      );
      expect(res.status).toBe(status);
      expect(codeOf(res.body)).toBe(code);
      expect(await invitationRow(id)).toEqual(row);
      expect(await snapshotTenant(admin, world.A.tenant.tenantId)).toEqual(
        before,
      );
    },
  );

  it("accept: no session gets 401; an unverified account gets 403", async () => {
    const invitee = await seedUser(admin);
    const id = await pending(invitee.email);
    const before = await snapshotTenant(admin, world.A.tenant.tenantId);
    const anon = await api(
      server,
      { cookie: "" },
      "POST",
      `${AUTH}/accept-invitation`,
      { invitationId: id },
    );
    expect(anon.status).toBe(401);
    expect(codeOf(anon.body)).toBe("UNAUTHORIZED");
    await admin`update "user" set email_verified = false where id = ${invitee.userId}`;
    const unverified = await api(
      server,
      { cookie: invitee.cookie },
      "POST",
      `${AUTH}/accept-invitation`,
      { invitationId: id },
    );
    expect(unverified.status).toBe(403);
    expect(codeOf(unverified.body)).toBe(
      "EMAIL_VERIFICATION_REQUIRED_BEFORE_ACCEPTING_OR_REJECTING_INVITATION",
    );
    expect((await invitationRow(id))?.status).toBe("pending");
    expect(await snapshotTenant(admin, world.A.tenant.tenantId)).toEqual(
      before,
    );
  });

  it.each(["member", "viewer"] as const)(
    "cancel: %s gets 403 and the invitation stays pending",
    async (role) => {
      const id = await pending(`c-${randomUUID()}@example.test`);
      const before = await snapshotTenant(admin, world.A.tenant.tenantId);
      const res = await api(
        server,
        { cookie: world.A.cookies[role] },
        "POST",
        `${AUTH}/cancel-invitation`,
        { invitationId: id },
      );
      expect(res.status).toBe(403);
      expect(codeOf(res.body)).toBe(
        "YOU_ARE_NOT_ALLOWED_TO_CANCEL_THIS_INVITATION",
      );
      expect((await invitationRow(id))?.status).toBe("pending");
      expect(await snapshotTenant(admin, world.A.tenant.tenantId)).toEqual(
        before,
      );
    },
  );

  it("cancel: unknown id gets 400, no session 401, another organization's invitation 400 MEMBER_NOT_FOUND", async () => {
    const foreign = await pending(
      `f-${randomUUID()}@example.test`,
      "1 day",
      "pending",
      world.B,
    );
    const beforeA = await snapshotTenant(admin, world.A.tenant.tenantId);
    const beforeB = await snapshotTenant(admin, world.B.tenant.tenantId);
    const unknown = await api(
      server,
      { cookie: world.A.cookies.owner },
      "POST",
      `${AUTH}/cancel-invitation`,
      { invitationId: "no-such-invitation" },
    );
    expect(unknown.status).toBe(400);
    expect(codeOf(unknown.body)).toBe("INVITATION_NOT_FOUND");
    const anon = await api(
      server,
      { cookie: "" },
      "POST",
      `${AUTH}/cancel-invitation`,
      { invitationId: foreign },
    );
    expect(anon.status).toBe(401);
    expect(codeOf(anon.body)).toBe("UNAUTHORIZED");
    const cross = await api(
      server,
      { cookie: world.A.cookies.owner },
      "POST",
      `${AUTH}/cancel-invitation`,
      { invitationId: foreign },
    );
    expect(cross.status).toBe(400);
    expect(codeOf(cross.body)).toBe("MEMBER_NOT_FOUND");
    expect((await invitationRow(foreign))?.status).toBe("pending");
    expect(await snapshotTenant(admin, world.A.tenant.tenantId)).toEqual(
      beforeA,
    );
    expect(await snapshotTenant(admin, world.B.tenant.tenantId)).toEqual(
      beforeB,
    );
  });
});
