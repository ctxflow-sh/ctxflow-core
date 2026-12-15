import postgres from "postgres";
import { afterAll, beforeAll, describe, expect, inject, it } from "vitest";
import { entitlementsResponseSchema } from "../../shared/entitlements";
import {
  getRaw,
  ingestFixtureInto,
  sendJson,
  startServer,
  type RunningServer,
} from "./harness.ts";
import { seedSession, seedTenant, type Tenant } from "./seed.ts";

let admin: postgres.Sql;
let server: RunningServer;
let tenant: Tenant;
let cookie: string;

beforeAll(async () => {
  admin = postgres(inject("adminUrl"));
  // No license key, no license server URL and no cert: how a deployment without licensing runs.
  await admin`delete from licensing.instance_license`;
  await admin`delete from licensing.org_license`;
  await admin`delete from licensing.instance`;
  server = await startServer();
  tenant = await seedTenant(admin, "license-none");
  cookie = await seedSession(admin, tenant);
});

afterAll(async () => {
  server?.process.kill("SIGTERM");
  await admin.end();
});

describe("a deployment with no license source", () => {
  it("reports no license source, refuses the org cert refresh and writes nothing", async () => {
    const res = await getRaw(server, cookie, "/api/v1/entitlements");
    expect(res.status).toBe(200);
    expect(entitlementsResponseSchema.parse(await res.json())).toMatchObject({
      plan: "free",
      license: null,
      licenseSource: false,
    });

    const refresh = await sendJson(
      server,
      cookie,
      "POST",
      "/api/v1/license/org-cert/refresh",
      {},
    );
    expect(refresh.status).toBe(404);

    expect((await getRaw(server, cookie, "/api/v1/license")).status).toBe(200);
    await ingestFixtureInto(admin, server, tenant, "ctxobs");

    const [rows] = await admin<{ n: number }[]>`
      select (select count(*) from licensing.instance)::int
           + (select count(*) from licensing.instance_license)::int
           + (select count(*) from licensing.org_license)::int as n`;
    expect(rows?.n).toBe(0);
  });
});
