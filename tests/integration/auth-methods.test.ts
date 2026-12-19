import { spawn } from "node:child_process";
import { createHash, randomUUID } from "node:crypto";
import { afterAll, beforeAll, describe, expect, inject, it } from "vitest";
import { builtServerEnv, serverCommand } from "../support/server.ts";
import postgres from "postgres";
import { sendJson, startServer, type RunningServer } from "./harness.ts";
import { api, snapshotTenant } from "./world.ts";
import { AUTH_SECRET, seedSession, seedTenant } from "./seed.ts";
import { zAuthProvidersBody } from "../../app/src/generated/api/zod.gen";

describe("sign-in methods by configuration", () => {
  let server: RunningServer;

  beforeAll(async () => {
    // Password only (trimmed, any case, repeated) and no mail transport (an empty value is how the harness unsets its default).
    server = await startServer({
      CTXFLOW_AUTH_METHODS: " Password , PASSWORD",
      CTXFLOW_MAIL_TRANSPORT: "",
    });
  });

  afterAll(() => {
    server?.process.kill("SIGTERM");
  });

  it("refuses an account delete with no mail, and writes nothing", async () => {
    const admin = postgres(inject("adminUrl"));
    try {
      const tenant = await seedTenant(admin, "auth-methods");
      const cookie = await seedSession(admin, tenant);
      const res = await sendJson(
        server,
        cookie,
        "POST",
        "/api/v1/auth/delete-user",
        {},
      );
      expect(res.status).toBe(501);
      expect(await res.text()).toContain("no mail configured");
      const [row] = await admin<{ users: number; tokens: number }[]>`
        select (select count(*) from "user" u join member m on m.user_id = u.id where m.organization_id = ${tenant.tenantId})::int as users,
               (select count(*) from verification v join member m on m.user_id = v.value where v.identifier like 'delete-account-%' and m.organization_id = ${tenant.tenantId})::int as tokens`;
      expect(row).toEqual({ users: 1, tokens: 0 });
    } finally {
      await admin.end();
    }
  });

  it("starts without mail, reports the methods and has no magic-link endpoint", async () => {
    const res = await fetch(`${server.baseUrl}/api/v1/auth-providers`);
    expect(res.status).toBe(200);
    expect(zAuthProvidersBody.parse(await res.json())).toEqual({
      password: true,
      setupOpen: expect.any(Boolean),
      setupAdminConfigured: expect.any(Boolean),
      magicLink: false,
      mail: false,
      google: false,
      github: false,
      baseUrl: server.baseUrl,
    });

    const magic = await fetch(
      `${server.baseUrl}/api/v1/auth/sign-in/magic-link`,
      {
        method: "POST",
        headers: { "content-type": "application/json" },
        body: JSON.stringify({ email: "someone@example.test" }),
      },
    );
    expect(magic.status).toBe(404);
    const verify = await fetch(
      `${server.baseUrl}/api/auth/magic-link/verify?token=x`,
    );
    expect(verify.status).toBe(404);
  });
});

describe("sign-in methods at boot", () => {
  /** Boots the built server with `extraEnv` and returns its exit code and stderr. */
  async function bootFailure(
    extraEnv: Record<string, string>,
  ): Promise<{ code: number | null; stderr: string }> {
    const child = spawn(...serverCommand(), {
      stdio: ["ignore", "ignore", "pipe"],
      env: builtServerEnv(inject("appUrl"), AUTH_SECRET, 0, extraEnv),
    });
    let stderr = "";
    child.stderr.on("data", (chunk: Buffer) => (stderr += chunk.toString()));
    try {
      const code = await new Promise<number | null>((resolve, reject) => {
        const timer = setTimeout(() => resolve(null), 20_000);
        child.once("error", (error) => {
          clearTimeout(timer);
          reject(error);
        });
        child.once("close", (exitCode) => {
          clearTimeout(timer);
          resolve(exitCode);
        });
      });
      return { code, stderr };
    } finally {
      child.kill("SIGKILL");
    }
  }

  it("does not boot with an unknown method", async () => {
    const { code, stderr } = await bootFailure({
      CTXFLOW_AUTH_METHODS: "password,sso",
    });
    expect(code).not.toBeNull();
    expect(code).not.toBe(0);
    expect(stderr).toContain("CTXFLOW_AUTH_METHODS must be");
  });

  it("does not boot with magic-link and no mail", async () => {
    const { code, stderr } = await bootFailure({
      CTXFLOW_AUTH_METHODS: "magic-link",
      CTXFLOW_MAIL_TRANSPORT: "",
    });
    expect(code).not.toBeNull();
    expect(code).not.toBe(0);
    expect(stderr).toContain("no mail configured");
  });
});

describe("verification rows and sessions with mail on", () => {
  let server: RunningServer;
  let admin: postgres.Sql;

  beforeAll(async () => {
    admin = postgres(inject("adminUrl"));
    server = await startServer({
      CTXFLOW_AUTH_METHODS: "password,magic-link",
      CTXFLOW_MAIL_TRANSPORT: "log",
    });
  });

  afterAll(async () => {
    server?.process.kill("SIGTERM");
    await admin.end();
  });

  const hoursFromNow = (date: Date): number =>
    (date.getTime() - Date.now()) / 3_600_000;

  it("an account-delete request stores one 24 h token and changes nothing else; a sole owner of others is refused with 409", async () => {
    const tenant = await seedTenant(admin, "am-delete");
    const email = `solo-${randomUUID()}@example.test`;
    const cookie = await seedSession(admin, tenant, undefined, "owner", email);
    const [user] = await admin<
      { id: string }[]
    >`select id from "user" where email = ${email}`;
    const before = await snapshotTenant(admin, tenant.tenantId);

    const res = await api(
      server,
      { cookie },
      "POST",
      "/api/v1/auth/delete-user",
      {},
    );
    expect(res.status).toBe(200);
    const rows = await admin<
      { identifier: string; expires_at: Date }[]
    >`select identifier, expires_at from verification where identifier like 'delete-account-%' and value = ${user?.id ?? ""}`;
    expect(rows).toHaveLength(1);
    expect(rows[0]?.identifier.startsWith("delete-account-")).toBe(true);
    expect(hoursFromNow(rows[0]?.expires_at ?? new Date(0))).toBeGreaterThan(
      23,
    );
    expect(hoursFromNow(rows[0]?.expires_at ?? new Date(0))).toBeLessThan(25);
    // Nothing else changes: user, member, session, organization rows.
    expect(await snapshotTenant(admin, tenant.tenantId)).toEqual(before);
    // Read back: the impact shows what the delete takes.
    const impact = await api(
      server,
      { cookie },
      "GET",
      "/api/v1/account/delete-impact",
    );
    expect(impact.status).toBe(200);
    expect(impact.body).toMatchObject({
      impact: { alsoDeletesOrganizations: ["am-delete"] },
      blockedBy: [],
    });

    // Another member joins: the owner is now the only owner with others, so the request is refused.
    await seedSession(admin, tenant, undefined, "member");
    const blocked = await api(
      server,
      { cookie },
      "POST",
      "/api/v1/auth/delete-user",
      {},
    );
    expect(blocked.status, JSON.stringify(blocked.body)).toBe(409);
    // A ctxflow rule on an account route: the status, the code of the status and the message.
    expect(JSON.stringify(blocked.body)).toContain("You are the only owner of");
    expect(
      await admin`select id from verification where identifier like 'delete-account-%' and value = ${user?.id ?? ""}`,
    ).toHaveLength(1);
    const anon = await api(
      server,
      { cookie: "" },
      "POST",
      "/api/v1/auth/delete-user",
      {},
    );
    expect(anon.status).toBe(401);
    expect(anon.body).toMatchObject({ code: "UNAUTHORIZED" });
  });

  it("a magic link stores a 300 s hashed token, is consumed once, and signs in with the oldest live org", async () => {
    const tenant = await seedTenant(admin, "am-magic");
    const email = `magic-${randomUUID()}@example.test`;
    await seedSession(admin, tenant, undefined, "member", email);
    const [user] = await admin<
      { id: string }[]
    >`select id from "user" where email = ${email}`;
    /** Verification rows of this sign-in: their JSON value names the email. */
    const rowsOfEmail = () =>
      admin<
        { identifier: string; value: string; expires_at: Date }[]
      >`select identifier, value, expires_at from verification where value like ${`%${email}%`}`;
    expect(await rowsOfEmail()).toHaveLength(0);

    const asked = await api(
      server,
      { cookie: "" },
      "POST",
      "/api/v1/auth/sign-in/magic-link",
      { email },
    );
    expect(asked.status).toBe(200);
    expect(asked.body).toEqual({ status: true });
    const rows = await rowsOfEmail();
    expect(rows).toHaveLength(1);
    const secondsLeft = hoursFromNow(rows[0]?.expires_at ?? new Date(0)) * 3600;
    expect(secondsLeft).toBeGreaterThan(280);
    expect(secondsLeft).toBeLessThan(301);

    let link = "";
    for (let i = 0; i < 40 && link === ""; i++) {
      const line = server
        .output()
        .split("\n")
        .find((l) =>
          l.includes(`mail: to ${email}: Your ctxflow sign-in link`),
        );
      link =
        (line === undefined ? null : /https?:\/\/[^\s"\\]+/.exec(line))?.[0] ??
        "";
      if (link === "") await new Promise((r) => setTimeout(r, 100));
    }
    expect(link).not.toBe("");
    // Stored hashed (storeToken: "hashed"): the row holds the SHA-256 of the token in the link,
    // never the token itself.
    const token = new URL(link).searchParams.get("token") ?? "";
    expect(token).not.toBe("");
    const hashed = createHash("sha256").update(token).digest("base64url");
    expect(rows[0]?.identifier).toBe(`magic-link:${hashed}`);
    expect(
      await admin`select id from verification where identifier = ${token} or value = ${token}`,
    ).toHaveLength(0);

    const sessionsBefore =
      await admin`select id from session where user_id = ${user?.id ?? ""}`;
    const verified = await fetch(link, { redirect: "manual" });
    expect(verified.status).toBeLessThan(400);
    expect(verified.headers.get("location") ?? "").not.toContain("error=");
    const sessions = await admin<
      { id: string; active_organization_id: string | null }[]
    >`select id, active_organization_id from session where user_id = ${user?.id ?? ""} order by created_at`;
    expect(sessions).toHaveLength(sessionsBefore.length + 1);
    expect(sessions.at(-1)?.active_organization_id).toBe(tenant.tenantId);
    // Single use: the row is consumed, a second visit makes no session.
    expect(await rowsOfEmail()).toHaveLength(0);
    const replay = await fetch(link, { redirect: "manual" });
    expect(replay.headers.get("location") ?? "").toContain("error=");
    expect(
      await admin`select id from session where user_id = ${user?.id ?? ""}`,
    ).toHaveLength(sessions.length);
  });
});
