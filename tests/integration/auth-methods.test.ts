import { spawn } from "node:child_process";
import { afterAll, beforeAll, describe, expect, inject, it } from "vitest";
import { authProvidersSchema } from "../../shared/instance";
import { builtServerEnv } from "../support/server.ts";
import postgres from "postgres";
import { sendJson, startServer, type RunningServer } from "./harness.ts";
import { AUTH_SECRET, seedSession, seedTenant } from "./seed.ts";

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
        "/api/auth/delete-user",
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
    expect(authProvidersSchema.parse(await res.json())).toEqual({
      password: true,
      setupOpen: expect.any(Boolean),
      setupAdminConfigured: expect.any(Boolean),
      magicLink: false,
      mail: false,
      google: false,
      github: false,
    });

    const magic = await fetch(`${server.baseUrl}/api/auth/sign-in/magic-link`, {
      method: "POST",
      headers: { "content-type": "application/json" },
      body: JSON.stringify({ email: "someone@example.test" }),
    });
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
    const child = spawn("node", [".output/server/index.mjs"], {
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
