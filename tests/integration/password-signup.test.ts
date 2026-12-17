import { randomUUID } from "node:crypto";
import postgres from "postgres";
import { afterAll, beforeAll, describe, expect, inject, it } from "vitest";
import { authProvidersSchema } from "../../shared/instance";
import { createEmptyInstance } from "../support/empty-instance.ts";
import { startBuiltServer, type RunningServer } from "../support/server.ts";
import { sendJson, startServer } from "./harness.ts";
import { AUTH_SECRET, seedSession, seedTenant } from "./seed.ts";

const PASSWORD = "correct horse battery staple";
const ADMIN = "first-admin@example.test";
const OTHER_ADMIN = "second-admin@example.test";

/** A copy of the test database with no user in it (see `createEmptyInstance`). */
const emptyInstance = () =>
  createEmptyInstance({
    adminUrl: inject("adminUrl"),
    appUrl: inject("appUrl"),
  });

interface Account {
  name: string;
  email: string;
  password: string;
  invitationId?: string;
}

/** POSTs a JSON body to the server as a browser of the same origin would. */
function post(
  server: Pick<RunningServer, "baseUrl">,
  path: string,
  body: unknown,
): Promise<Response> {
  return fetch(`${server.baseUrl}${path}`, {
    method: "POST",
    headers: { origin: server.baseUrl, "content-type": "application/json" },
    body: JSON.stringify(body),
  });
}

/** Better Auth endpoints that stay closed (404) whatever the sign-in methods: no sign-up through them, no reset, no verification mail. */
async function expectAlwaysClosed(server: RunningServer): Promise<void> {
  for (const path of [
    "/sign-up/email",
    "/request-password-reset",
    "/reset-password",
    "/send-verification-email",
    "/verify-password",
  ]) {
    const res = await post(server, `/api/auth${path}`, {});
    expect(res.status, path).toBe(404);
  }
  const callback = await fetch(
    `${server.baseUrl}/api/auth/reset-password/token?callbackURL=/`,
    { redirect: "manual" },
  );
  expect(callback.status, "/reset-password/:token").toBe(404);
}

const setup = (server: RunningServer, account: Account) =>
  post(server, "/api/v1/auth/setup", account);
const join = (server: RunningServer, account: Account) =>
  post(server, "/api/v1/auth/join", account);
/** Signs in from a new client address each time: Better Auth limits sign-ins per address, and the limit stays as configured. */
let clients = 0;
const signIn = (server: RunningServer, email: string, password: string) =>
  fetch(`${server.baseUrl}/api/auth/sign-in/email`, {
    method: "POST",
    headers: {
      origin: server.baseUrl,
      "content-type": "application/json",
      "x-test-client-ip": `10.9.${Math.floor(clients / 250)}.${(clients++ % 250) + 1}`,
    },
    body: JSON.stringify({ email, password }),
  });

/** The `Cookie` header of the session a response set. */
function sessionCookie(res: Response): string {
  return res.headers
    .getSetCookie()
    .map((cookie) => cookie.split(";")[0] ?? "")
    .join("; ");
}

async function providers(server: RunningServer) {
  const res = await fetch(`${server.baseUrl}/api/v1/auth-providers`);
  expect(res.status).toBe(200);
  return authProvidersSchema.parse(await res.json());
}

describe("password sign-up gate", () => {
  let instance: Awaited<ReturnType<typeof emptyInstance>>;
  let server: RunningServer;
  let admin: postgres.Sql;

  beforeAll(async () => {
    instance = await emptyInstance();
    admin = postgres(instance.adminUrl);
    server = await startBuiltServer(instance.appUrl, AUTH_SECRET, {
      CTXFLOW_AUTH_METHODS: "password",
      CTXFLOW_MAIL_TRANSPORT: "",
      CTXFLOW_TRUSTED_IP_HEADER: "x-test-client-ip",
      CTXFLOW_INSTANCE_ADMINS: `${ADMIN}, ${OTHER_ADMIN}`,
    });
  });

  afterAll(async () => {
    server?.process.kill("SIGTERM");
    await admin?.end();
    await instance?.drop();
  });

  it("serves the first admin of an empty instance and refuses everyone else", async () => {
    expect(await providers(server)).toMatchObject({
      setupOpen: true,
      setupAdminConfigured: true,
    });

    // Not listed: refused, and nothing is written.
    const stranger = await setup(server, {
      name: "Stranger",
      email: "stranger@example.test",
      password: PASSWORD,
    });
    expect(stranger.status).toBe(403);
    const refusal: unknown = await stranger.json();
    expect(refusal).toMatchObject({
      code: "NOT_INSTANCE_ADMIN",
      data: { code: "not_instance_admin" },
    });
    expect(await admin`select id from "user"`).toHaveLength(0);

    // Too short a password never reaches the rule.
    const short = await setup(server, {
      name: "Admin",
      email: ADMIN,
      password: "short",
    });
    expect(short.status).toBe(400);

    // Listed (any case): created verified, signed in.
    const verificationsBefore =
      await admin`select identifier from verification`;
    const created = await setup(server, {
      name: "Admin",
      email: ADMIN.toUpperCase(),
      password: PASSWORD,
    });
    expect(created.status).toBe(200);
    const cookie = sessionCookie(created);
    const session = await fetch(`${server.baseUrl}/api/auth/get-session`, {
      headers: { cookie },
    });
    expect(await session.json()).toMatchObject({
      user: { email: ADMIN, emailVerified: true },
    });
    const [account] = await admin<
      { provider: string; hashed: boolean }[]
    >`select provider_id as provider, password is not null and password <> ${PASSWORD} as hashed from account`;
    expect(account).toEqual({ provider: "credential", hashed: true });
    // Catalogue §20: verified user, a session with no active org, and no organization, member,
    // invitation or verification row.
    expect(await admin`select email, email_verified from "user"`).toEqual([
      { email: ADMIN, email_verified: true },
    ]);
    expect(await admin`select active_organization_id from session`).toEqual([
      { active_organization_id: null },
    ]);
    const [createdUser] = await admin<{ id: string }[]>`select id from "user"`;
    expect(
      await admin`select id from member where user_id = ${createdUser?.id ?? ""}`,
    ).toHaveLength(0);
    expect(
      await admin`select id from invitation where inviter_id = ${createdUser?.id ?? ""}`,
    ).toHaveLength(0);
    expect(
      await admin`select identifier from verification`,
      "verification rows left by the setup",
    ).toEqual(verificationsBefore);
    const createdBody: unknown = await created.clone().json();
    expect(createdBody).toEqual({
      userId: (await admin<{ id: string }[]>`select id from "user"`)[0]?.id,
    });
    const status = await fetch(`${server.baseUrl}/api/v1/auth/password`, {
      headers: { cookie },
    });
    expect(await status.json()).toEqual({ enabled: true, set: true });

    // The instance is no longer waiting, and a second listed admin is refused too.
    expect((await providers(server)).setupOpen).toBe(false);
    const second = await setup(server, {
      name: "Second",
      email: OTHER_ADMIN,
      password: PASSWORD,
    });
    expect(second.status).toBe(409);
    expect(await second.json()).toMatchObject({
      code: "ALREADY_SET_UP",
      data: { code: "already_set_up" },
    });
    // A stranger on a set-up instance gets the same answer: nothing says whether the email is listed.
    const late = await setup(server, {
      name: "Late",
      email: "late@example.test",
      password: PASSWORD,
    });
    expect(late.status).toBe(409);
  });

  it("serves an invitation holder only with the right id", async () => {
    const [inviter] = await admin<
      { id: string }[]
    >`select id from "user" where email = ${ADMIN}`;
    if (inviter === undefined) throw new Error("the first admin is missing");
    const organizationId = `org-${randomUUID()}`;
    await admin`insert into organization (id, name, slug, created_at) values (${organizationId}, 'pw', ${organizationId}, now())`;
    const invite = async (
      email: string,
      status = "pending",
      expires = "1 day",
      inviterId = inviter.id,
    ): Promise<string> => {
      const id = randomUUID().replaceAll("-", "");
      await admin`insert into invitation (id, organization_id, email, role, status, expires_at, inviter_id)
        values (${id}, ${organizationId}, ${email}, 'member', ${status}, now() + ${expires}::interval, ${inviterId})`;
      return id;
    };
    const account = (email: string, invitationId?: string): Account => ({
      name: "Invited",
      email,
      password: PASSWORD,
      ...(invitationId === undefined ? {} : { invitationId }),
    });
    const closed = async (res: Response): Promise<void> => {
      expect(res.status).toBe(403);
      expect(await res.json()).toMatchObject({ code: "SIGNUP_CLOSED" });
    };

    const email = "invited@example.test";
    const id = await invite(email);
    const other = await invite("someone-else@example.test");
    const expired = await invite("expired@example.test", "pending", "-1 hour");
    const cancelled = await invite("cancelled@example.test", "canceled");

    await closed(await join(server, account(email, "no-such-id")));
    await closed(await join(server, account(email, other)));
    await closed(await join(server, account("expired@example.test", expired)));
    await closed(
      await join(server, account("cancelled@example.test", cancelled)),
    );
    // The email has a pending invitation, but without its id the sign-up is not served.
    expect((await setup(server, account(email))).status).toBe(409);
    expect(await join(server, account(email)).then((r) => r.status)).toBe(400);
    expect(
      await admin`select id from "user" where email = ${email}`,
    ).toHaveLength(0);

    // Right id, email in another case: created verified and signed in.
    const created = await join(server, account(email.toUpperCase(), id));
    expect(created.status).toBe(200);
    const session = await fetch(`${server.baseUrl}/api/auth/get-session`, {
      headers: { cookie: sessionCookie(created) },
    });
    expect(await session.json()).toMatchObject({
      user: { email, emailVerified: true },
    });
    // Catalogue §21: the invitation stays pending, no member row, no active org, a credential account.
    expect(await admin`select status from invitation where id = ${id}`).toEqual(
      [{ status: "pending" }],
    );
    const joinedRows = await admin<
      { members: number; active: string | null; provider: string }[]
    >`select (select count(*)::int from member m where m.user_id = u.id) as members,
        (select s.active_organization_id from session s where s.user_id = u.id) as active,
        (select a.provider_id from account a where a.user_id = u.id) as provider
      from "user" u where u.email = ${email}`;
    expect(joinedRows).toEqual([
      { members: 0, active: null, provider: "credential" },
    ]);
    // Read back: the preview now says the account exists.
    const previewed = await fetch(
      `${server.baseUrl}/api/v1/invitation-preview/${id}`,
    );
    expect(await previewed.json()).toMatchObject({ accountExists: true });

    // The email has an account now: the same refusal, and the password is not replaced.
    await closed(await join(server, account(email, id)));
    expect((await signIn(server, email, PASSWORD)).status).toBe(200);

    // An ordinary user (who may create an organization and invite) cannot take a listed admin
    // address by inviting it; an invitation of an instance admin to it is served; an ordinary
    // user's invitation to an ordinary address still is.
    const [member] = await admin<
      { id: string }[]
    >`insert into "user" (id, name, email, email_verified) values (${`usr-${randomUUID()}`}, 'Member', 'ordinary-member@example.test', true) returning id`;
    if (member === undefined) throw new Error("the member was not created");
    const toAdminByMember = await invite(
      OTHER_ADMIN,
      "pending",
      "1 day",
      member.id,
    );
    await closed(await join(server, account(OTHER_ADMIN, toAdminByMember)));
    expect(
      await admin`select id from "user" where email = ${OTHER_ADMIN}`,
    ).toHaveLength(0);
    const toOrdinaryByMember = await invite(
      "ordinary-guest@example.test",
      "pending",
      "1 day",
      member.id,
    );
    expect(
      (
        await join(
          server,
          account("ordinary-guest@example.test", toOrdinaryByMember),
        )
      ).status,
    ).toBe(200);
    const toAdminByAdmin = await invite(OTHER_ADMIN);
    const adminJoined = await join(
      server,
      account(OTHER_ADMIN, toAdminByAdmin),
    );
    expect(adminJoined.status).toBe(200);
  });

  it("keeps the reset, verification and sign-up endpoints closed with password enabled", async () => {
    await expectAlwaysClosed(server);
  });

  it("answers a failed sign-in the same whatever the reason", async () => {
    const ok = await signIn(server, ADMIN, PASSWORD);
    expect(ok.status).toBe(200);
    expect(await ok.json()).toMatchObject({ user: { email: ADMIN } });

    // A user who has no password (a magic-link or social account).
    const tenant = await seedTenant(admin, "pw-nopassword");
    await seedSession(
      admin,
      tenant,
      AUTH_SECRET,
      "owner",
      "no-password@example.test",
    );

    const answers = await Promise.all(
      [
        signIn(server, ADMIN, "not the password at all"),
        signIn(server, "nobody@example.test", PASSWORD),
        signIn(server, "no-password@example.test", PASSWORD),
      ].map(async (pending) => {
        const res = await pending;
        return { status: res.status, body: await res.text() };
      }),
    );
    expect(answers[0]?.status).toBe(401);
    expect(answers[1]).toEqual(answers[0]);
    expect(answers[2]).toEqual(answers[0]);
  });

  it("sets the active organization of a new session to the oldest live membership (catalogue §23)", async () => {
    const email = "ordinary-guest@example.test";
    const [user] = await admin<
      { id: string }[]
    >`select id from "user" where email = ${email}`;
    if (user === undefined) throw new Error("the guest is missing");
    // SQL: the server stamps `member.created_at` with the accept time, and an organization is marked
    // deleted only by its owner's delete flow; a past creation date and a marker are states the API
    // cannot build in one test.
    const mk = async (label: string, createdAt: string, marked: boolean) => {
      const org = `org-${label}-${randomUUID()}`;
      await admin`insert into organization (id, name, slug, created_at) values (${org}, ${label}, ${org}, now())`;
      await admin`insert into member (id, organization_id, user_id, role, created_at) values (${`mem-${randomUUID()}`}, ${org}, ${user.id}, 'member', ${createdAt}::timestamptz)`;
      if (marked) {
        await admin`insert into organization_deletion (tenant_id) values (${org})`;
      }
      return org;
    };
    const live = await mk("live", "2025-02-01T00:00:00Z", false);
    await mk("marked-older", "2025-01-01T00:00:00Z", true);
    await mk("live-newer", "2025-03-01T00:00:00Z", false);
    const otherSessions =
      await admin`select id from session where user_id <> ${user.id} order by id`;

    const verificationsBefore =
      await admin`select identifier from verification`;
    const res = await signIn(server, email, PASSWORD);
    expect(res.status).toBe(200);
    const cookie = sessionCookie(res);
    const session = await fetch(`${server.baseUrl}/api/auth/get-session`, {
      headers: { cookie },
    });
    expect(await session.json()).toMatchObject({
      session: { activeOrganizationId: live },
    });
    // No verification, account or user change; other users' sessions stay.
    expect(
      await admin`select identifier from verification`,
      "verification rows left by the sign-in",
    ).toEqual(verificationsBefore);
    expect(
      await admin`select id from session where user_id <> ${user.id} order by id`,
    ).toEqual(otherSessions);
    // A refused sign-in leaves no session.
    const sessionsBefore = await admin`select id from session`;
    expect((await signIn(server, email, "wrong password at all")).status).toBe(
      401,
    );
    expect(await admin`select id from session`).toEqual(sessionsBefore);
  });

  it("answers GET /auth/password 401 without a session and set:false for a user with no password", async () => {
    const anon = await fetch(`${server.baseUrl}/api/v1/auth/password`);
    expect(anon.status).toBe(401);
    const tenant = await seedTenant(admin, "pw-status");
    const cookie = await seedSession(admin, tenant);
    const res = await fetch(`${server.baseUrl}/api/v1/auth/password`, {
      headers: { cookie },
    });
    expect(res.status).toBe(200);
    expect(await res.json()).toEqual({ enabled: true, set: false });
  });

  it("changes a password, revokes the other sessions and refuses a repeat", async () => {
    const first = await signIn(server, ADMIN, PASSWORD);
    const second = await signIn(server, ADMIN, PASSWORD);
    const cookie = sessionCookie(first);
    const otherCookie = sessionCookie(second);

    const status = await fetch(`${server.baseUrl}/api/v1/auth/password`, {
      headers: { cookie },
    });
    expect(await status.json()).toEqual({ enabled: true, set: true });

    const change = (current: string, next: string) =>
      sendJson(server, cookie, "POST", "/api/auth/change-password", {
        currentPassword: current,
        newPassword: next,
        // The server revokes the other sessions whether or not the client asks.
      });
    expect((await change(PASSWORD, PASSWORD)).status).toBe(400);
    expect((await change("wrong password here", "x".repeat(14))).status).toBe(
      400,
    );
    const changed = await change(PASSWORD, "another long password");
    expect(changed.status).toBe(200);

    const stale = await fetch(`${server.baseUrl}/api/auth/get-session`, {
      headers: { cookie: otherCookie },
    });
    expect(await stale.json()).toBeNull();
    expect((await signIn(server, ADMIN, PASSWORD)).status).toBe(401);
    expect((await signIn(server, ADMIN, "another long password")).status).toBe(
      200,
    );
  });
});

describe("password sign-up with CTXFLOW_SIGNUP=open", () => {
  let instance: Awaited<ReturnType<typeof emptyInstance>>;
  let server: RunningServer;

  beforeAll(async () => {
    instance = await emptyInstance();
    server = await startBuiltServer(instance.appUrl, AUTH_SECRET, {
      CTXFLOW_AUTH_METHODS: "password",
      CTXFLOW_MAIL_TRANSPORT: "",
      CTXFLOW_SIGNUP: "open",
      CTXFLOW_INSTANCE_ADMINS: ADMIN,
    });
  });

  afterAll(async () => {
    server?.process.kill("SIGTERM");
    await instance?.drop();
  });

  it("still refuses a plain sign-up", async () => {
    const route = await post(server, "/api/auth/sign-up/email", {
      name: "Open",
      email: "open@example.test",
      password: PASSWORD,
    });
    expect(route.status).toBe(404);
    const stranger = await setup(server, {
      name: "Open",
      email: "open@example.test",
      password: PASSWORD,
    });
    expect(stranger.status).toBe(403);
    expect(await stranger.json()).toMatchObject({ code: "NOT_INSTANCE_ADMIN" });
  });
});

describe("password routes with password off", () => {
  let server: RunningServer;

  beforeAll(async () => {
    server = await startServer({
      CTXFLOW_AUTH_METHODS: "magic-link",
      CTXFLOW_INSTANCE_ADMINS: ADMIN,
    });
  });

  afterAll(() => {
    server?.process.kill("SIGTERM");
  });

  it("answers 404 on every password endpoint and serves no sign-up", async () => {
    expect((await providers(server)).setupOpen).toBe(false);
    for (const path of ["/sign-in/email", "/change-password"]) {
      const res = await post(server, `/api/auth${path}`, {});
      expect(res.status, path).toBe(404);
    }
    await expectAlwaysClosed(server);

    const res = await setup(server, {
      name: "Admin",
      email: ADMIN,
      password: PASSWORD,
    });
    expect(res.status).toBe(403);
    expect(await res.json()).toMatchObject({ code: "SIGNUP_CLOSED" });
  });
});

describe("setup with no instance admin configured", () => {
  let instance: Awaited<ReturnType<typeof emptyInstance>>;
  let server: RunningServer;

  beforeAll(async () => {
    instance = await emptyInstance();
    server = await startBuiltServer(instance.appUrl, AUTH_SECRET, {
      CTXFLOW_AUTH_METHODS: "password",
      CTXFLOW_MAIL_TRANSPORT: "",
      CTXFLOW_INSTANCE_ADMINS: "",
    });
  });

  afterAll(async () => {
    server?.process.kill("SIGTERM");
    await instance?.drop();
  });

  it("tells the page without naming anyone, and serves nobody", async () => {
    expect(await providers(server)).toMatchObject({
      setupOpen: true,
      setupAdminConfigured: false,
    });
    const res = await setup(server, {
      name: "Admin",
      email: ADMIN,
      password: PASSWORD,
    });
    expect(res.status).toBe(403);
    expect(await res.json()).toMatchObject({ code: "NOT_INSTANCE_ADMIN" });
  });
});

describe("default sign-in methods", () => {
  it("are password and email links when mail is configured", async () => {
    const server = await startServer({
      CTXFLOW_AUTH_METHODS: "",
      CTXFLOW_MAIL_TRANSPORT: "log",
    });
    try {
      expect(await providers(server)).toMatchObject({
        password: true,
        magicLink: true,
        mail: true,
      });
    } finally {
      server.process.kill("SIGTERM");
    }
  });

  it("are password alone when no mail is configured", async () => {
    const server = await startServer({
      CTXFLOW_AUTH_METHODS: "",
      CTXFLOW_MAIL_TRANSPORT: "",
    });
    try {
      expect(await providers(server)).toMatchObject({
        password: true,
        magicLink: false,
        mail: false,
      });
    } finally {
      server.process.kill("SIGTERM");
    }
  });
});
