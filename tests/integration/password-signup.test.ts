import { randomUUID } from "node:crypto";
import postgres from "postgres";
import { afterAll, beforeAll, describe, expect, inject, it } from "vitest";
import { authProvidersSchema } from "../../shared/instance";
import { startBuiltServer, type RunningServer } from "../support/server.ts";
import { sendJson, startServer } from "./harness.ts";
import { AUTH_SECRET, seedSession, seedTenant } from "./seed.ts";

const PASSWORD = "correct horse battery staple";
const ADMIN = "first-admin@example.test";
const OTHER_ADMIN = "second-admin@example.test";

/** The same server URL on another database. */
function onDatabase(url: string, name: string): string {
  const parsed = new URL(url);
  parsed.pathname = `/${name}`;
  return parsed.toString();
}

/** Waits `ms` milliseconds. */
const sleep = (ms: number) => new Promise((resolve) => setTimeout(resolve, ms));

/**
 * A copy of the test database with no user in it, as a fresh instance is. Files run one
 * after the other, so no other file is connected while this one starts; the servers of the file
 * before may still be closing their connections, which a copy cannot be made under, so it waits
 * for them (no connection is ever terminated).
 */
async function emptyInstance(): Promise<{
  appUrl: string;
  adminUrl: string;
  drop: () => Promise<void>;
}> {
  const template = new URL(inject("adminUrl")).pathname.slice(1);
  const name = `it_pw_${randomUUID().replaceAll("-", "").slice(0, 12)}`;
  const maintenance = postgres(onDatabase(inject("adminUrl"), "postgres"));
  try {
    for (let attempt = 1; ; attempt++) {
      try {
        await maintenance.unsafe(
          `create database ${name} template ${template}`,
        );
        break;
      } catch (error) {
        const busy =
          error instanceof postgres.PostgresError && error.code === "55006";
        if (!busy || attempt >= 40) throw error;
        await sleep(500);
      }
    }
  } finally {
    await maintenance.end();
  }
  // The template holds what the files before this one seeded: the copy starts without users.
  const copy = postgres(onDatabase(inject("adminUrl"), name));
  try {
    // Only in the copy: the owner rule would refuse to remove the members of organizations that earlier files seeded.
    await copy`alter table member disable trigger member_keep_owner`;
    await copy`delete from "user"`;
  } finally {
    await copy.end();
  }
  return {
    appUrl: onDatabase(inject("appUrl"), name),
    adminUrl: onDatabase(inject("adminUrl"), name),
    drop: async () => {
      const again = postgres(onDatabase(inject("adminUrl"), "postgres"));
      try {
        await again.unsafe(`drop database if exists ${name} with (force)`);
      } finally {
        await again.end();
      }
    },
  };
}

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
    expect((await providers(server)).setupOpen).toBe(true);

    // Not listed: refused, and nothing is written.
    const stranger = await setup(server, {
      name: "Stranger",
      email: "stranger@example.test",
      password: PASSWORD,
    });
    expect(stranger.status).toBe(403);
    const refusal: unknown = await stranger.json();
    expect(refusal).toMatchObject({ code: "SIGNUP_CLOSED" });
    expect(await admin`select id from "user"`).toHaveLength(0);

    // Too short a password never reaches the rule.
    const short = await setup(server, {
      name: "Admin",
      email: ADMIN,
      password: "short",
    });
    expect(short.status).toBe(400);

    // Listed (any case): created verified, signed in.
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

    // The instance is no longer waiting, and a second listed admin is refused too.
    expect((await providers(server)).setupOpen).toBe(false);
    const second = await setup(server, {
      name: "Second",
      email: OTHER_ADMIN,
      password: PASSWORD,
    });
    expect(second.status).toBe(403);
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
    await closed(await setup(server, account(email)));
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
