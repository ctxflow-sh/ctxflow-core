import { spawn } from "node:child_process";
import postgres from "postgres";
import { afterAll, beforeAll, describe, expect, inject, it } from "vitest";
import { z } from "zod";
import {
  entitlementsResponseSchema,
  gateErrorSchema,
} from "../../shared/entitlements";
import { getRaw, startServer, type RunningServer } from "./harness.ts";
import { builtServerEnv } from "../support/server.ts";
import { AUTH_SECRET, seedSession, seedTenant } from "./seed.ts";

// Paid feature and routes of the test build (server/entitlements/test-feature.ts, server/ee).
const FEATURE = "ctxflow_test_paid_feature";
const PAID_ROUTE = "/api/_test/paid-feature";
const LIMIT_ROUTE = "/api/_test/limit";

/** Error body of a refused request, as `createError` sends it. */
const errorSchema = z.object({ statusMessage: z.string() });
const refusalSchema = z.object({ data: gateErrorSchema });

let admin: postgres.Sql;
/** Server with the named limits unset. */
let plain: RunningServer;
/** Server with the named limits set. */
let limited: RunningServer;
let cookie = "";
let limitedCookie = "";

beforeAll(async () => {
  admin = postgres(inject("adminUrl"));
  plain = await startServer();
  limited = await startServer({
    CTXFLOW_LIMITS_SPANS_PER_MONTH: "1000",
    CTXFLOW_LIMITS_SPANS_HARD_CAP_FACTOR: "1.5",
    CTXFLOW_LIMITS_EXPORT_PER_DAY: "3",
  });
  const tenant = await seedTenant(admin, "ent");
  cookie = await seedSession(admin, tenant);
  limitedCookie = await seedSession(admin, tenant);
});

afterAll(async () => {
  plain?.process.kill("SIGTERM");
  limited?.process.kill("SIGTERM");
  await admin?.end();
});

async function entitlements(server: RunningServer, session: string) {
  const res = await getRaw(server, session, "/api/entitlements");
  expect(res.status).toBe(200);
  return entitlementsResponseSchema.parse(await res.json());
}

describe("entitlements over HTTP", () => {
  it("free plan: limits come from the named-limit env vars, none when unset", async () => {
    expect(await entitlements(plain, cookie)).toEqual({
      plan: "free",
      features: [],
      limits: {},
    });
    expect(await entitlements(limited, limitedCookie)).toEqual({
      plan: "free",
      features: [],
      limits: {
        "spans.per_month": 1000,
        "spans.hard_cap_factor": 1.5,
        "export.per_day": 3,
      },
    });
  });

  it("requireFeature fails closed: 403 feature_not_licensed on the free plan", async () => {
    const res = await getRaw(plain, cookie, PAID_ROUTE);
    expect(res.status).toBe(403);
    expect(refusalSchema.parse(await res.json()).data).toEqual({
      code: "feature_not_licensed",
      feature: FEATURE,
    });
  });

  it("checkLimit: 409 limit_reached from the limit on, through the test-build route", async () => {
    const at = (current: number) =>
      getRaw(
        limited,
        limitedCookie,
        `${LIMIT_ROUTE}?limit=export.per_day&current=${current}`,
      );
    expect((await at(2)).status).toBe(200);
    const res = await at(3);
    expect(res.status).toBe(409);
    expect(refusalSchema.parse(await res.json()).data).toEqual({
      code: "limit_reached",
      limit: "export.per_day",
      max: 3,
    });
    // An unset limit never refuses.
    const unset = await getRaw(
      plain,
      cookie,
      `${LIMIT_ROUTE}?limit=export.per_day&current=99`,
    );
    expect(unset.status).toBe(200);
  });

  it("a user who is not a member of the active org gets 403 on /api/entitlements and on a gated route", async () => {
    const tenant = await seedTenant(admin, "ent-removed");
    await seedSession(admin, tenant); // the owner the organization must keep
    // One session per route: the first refusal clears the active org of its session.
    const sessions = [
      await seedSession(admin, tenant, AUTH_SECRET, "member"),
      await seedSession(admin, tenant, AUTH_SECRET, "member"),
    ];
    await admin`delete from member where organization_id = ${tenant.tenantId} and role = 'member'`;
    for (const [session, path] of [
      [sessions[0] ?? "", "/api/entitlements"],
      [sessions[1] ?? "", PAID_ROUTE],
    ] as const) {
      const res = await getRaw(plain, session, path);
      expect(res.status).toBe(403);
      expect(errorSchema.parse(await res.json()).statusMessage).toBe(
        "Not a member of the active organization",
      );
    }
  });
});

describe("named limits at boot", () => {
  it("Node does not boot with an invalid named-limit value", async () => {
    const child = spawn("node", [".output/server/index.mjs"], {
      stdio: ["ignore", "ignore", "pipe"],
      env: builtServerEnv(inject("appUrl"), AUTH_SECRET, 0, {
        CTXFLOW_LIMITS_EXPORT_PER_DAY: "not-a-number",
      }),
    });
    let stderr = "";
    child.stderr.on("data", (chunk: Buffer) => (stderr += chunk.toString()));
    try {
      // The kill timer is shorter than the test timeout (30 s), so a hung boot fails here.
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
      expect(code).not.toBeNull();
      expect(code).not.toBe(0);
      expect(stderr).toContain("CTXFLOW_LIMITS_EXPORT_PER_DAY must be");
    } finally {
      child.kill("SIGKILL");
    }
  });
});
