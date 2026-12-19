import {
  createHash,
  generateKeyPairSync,
  sign,
  type KeyObject,
} from "node:crypto";
import canonicalize from "canonicalize";
import { spawn } from "node:child_process";
import { request } from "node:http";
import postgres from "postgres";
import {
  afterAll,
  beforeAll,
  beforeEach,
  describe,
  expect,
  inject,
  it,
} from "vitest";
import { z } from "zod";
import {
  entitlementsResponseSchema,
  gateErrorSchema,
} from "./entitlements-schema.ts";
import { CERT_SIGNING_PREFIX } from "../../shared/license";
import {
  getRaw,
  postTraces,
  sendJson,
  startServer,
  type RunningServer,
} from "./harness.ts";
import { builtServerEnv, serverCommand } from "../support/server.ts";
import { startLicenseStub, type LicenseStub } from "../support/license-stub.ts";
import { ORG_ROLES } from "../../shared/access";
import {
  AUTH_SECRET,
  seedSession,
  seedTenant,
  seedUser,
  type Tenant,
} from "./seed.ts";
import { api, seedWorld, snapshotTenant, type World } from "./world.ts";
import type {
  InstanceEntitlementsBody as EntitlementsResponse,
  LicenseStatusBody as LicenseStatus,
} from "../../app/src/generated/api/types.gen";

// Paid feature and routes of the test build (go/internal/testbuild).
const FEATURE = "ctxflow_test_paid_feature";
const PAID_ROUTE = "/api/_test/paid-feature";
const LIMIT_ROUTE = "/api/_test/limit";
const DAY = 86_400;
const now = (): number => Math.floor(Date.now() / 1000);

/** An Ed25519 key pair made in memory; `kid` is 16 hex of the SHA-256 of the raw public key. */
function newKey(): { kid: string; privateKey: KeyObject; publicKey: string } {
  const { publicKey, privateKey } = generateKeyPairSync("ed25519");
  const raw = Buffer.from(
    publicKey.export({ format: "jwk" }).x ?? "",
    "base64url",
  );
  return {
    kid: createHash("sha256").update(raw).digest("hex").slice(0, 16),
    privateKey,
    publicKey: raw.toString("base64url"),
  };
}
const key = newKey();

/** Verified email of the user of tenant A, listed as the instance admin of the server. */
const INSTANCE_ADMIN_EMAIL = "ent-instance-admin@example.test";

/** The error envelope of `/api`: `{ defined, code, status, message, data? }`. */
const errorSchema = z.object({ code: z.string(), message: z.string() });
const refusalSchema = z.object({ data: gateErrorSchema });

let admin: postgres.Sql;
/** Server with the named limits unset and no cert. */
let plain: RunningServer;
/** Server with the named limits set (and the test keyring, for the org certs of the license limits tests). */
let limited: RunningServer;
let cookie = "";
let limitedCookie = "";
/** Server with a license server stub and the test keyring (the license describe below). */
let server: RunningServer;
let stub: LicenseStub;
let orgB = "";
let instanceId = "";
let cookieA = "";
let cookieB = "";
let orgA = "";
let tenantAForSessions: Tenant;

beforeAll(async () => {
  admin = postgres(inject("adminUrl"));
  plain = await startServer();
  limited = await startServer({
    CTXFLOW_LIMITS_SPANS_PER_MONTH: "1000",
    CTXFLOW_LIMITS_SPANS_HARD_CAP_FACTOR: "1.5",
    CTXFLOW_LIMITS_EXPORT_PER_DAY: "3",
    // The org certs of the "license limits" tests: read at every request, signed with `key`.
    CTXFLOW_LICENSE_CACHE_SECONDS: "0",
    CTXFLOW_ENTITLEMENTS_CACHE_SECONDS: "0",
    CTXFLOW_TEST_PUBLIC_KEYS: JSON.stringify([
      { alg: "Ed25519", kid: key.kid, publicKey: key.publicKey },
    ]),
  });
  const tenant = await seedTenant(admin, "ent");
  cookie = await seedSession(admin, tenant);
  limitedCookie = await seedSession(admin, tenant);

  stub = await startLicenseStub();
  server = await startServer({
    CTXFLOW_LICENSE_CACHE_SECONDS: "0",
    CTXFLOW_LICENSE_SERVER_URL: stub.baseUrl,
    CTXFLOW_ENTITLEMENTS_CACHE_SECONDS: "0",
    CTXFLOW_INSTANCE_ADMINS: INSTANCE_ADMIN_EMAIL,
    // The free plan takes its limits from the named-limit env vars; the cert replaces them.
    CTXFLOW_LIMITS_EXPORT_PER_DAY: "7",
    CTXFLOW_TEST_PUBLIC_KEYS: JSON.stringify([
      { alg: "Ed25519", kid: key.kid, publicKey: key.publicKey },
      { alg: "Ed25519", kid: stub.kid, publicKey: stub.publicKey },
    ]),
  });
  const tenantA = await seedTenant(admin, "ent-a");
  orgA = tenantA.tenantId;
  tenantAForSessions = tenantA;
  cookieA = await seedSession(
    admin,
    tenantA,
    undefined,
    "owner",
    INSTANCE_ADMIN_EMAIL,
  );
  const tenantB = await seedTenant(admin, "ent-b");
  orgB = tenantB.tenantId;
  cookieB = await seedSession(admin, tenantB);
  instanceId = (
    (await (
      await getRaw(server, cookieA, "/api/v1/license")
    ).json()) as LicenseStatus
  ).instanceId;
});

afterAll(async () => {
  plain?.process.kill("SIGTERM");
  limited?.process.kill("SIGTERM");
  server?.process.kill("SIGTERM");
  stub?.process.kill("SIGTERM");
  await admin?.end();
});

async function entitlements(server: RunningServer, session: string) {
  const res = await getRaw(server, session, "/api/v1/entitlements");
  expect(res.status).toBe(200);
  return entitlementsResponseSchema.parse(await res.json());
}

describe("entitlements over HTTP", () => {
  it("free plan: limits come from the named-limit env vars, none when unset", async () => {
    expect(await entitlements(plain, cookie)).toEqual({
      plan: "free",
      features: [],
      limits: {},
      license: null,
      licenseSource: false,
    });
    expect(await entitlements(limited, limitedCookie)).toEqual({
      plan: "free",
      features: [],
      limits: {
        "spans.per_month": 1000,
        "spans.hard_cap_factor": 1.5,
        "export.per_day": 3,
      },
      license: null,
      licenseSource: false,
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

  it("a user who is not a member of the active org gets 403 on /api/v1/entitlements and on a gated route", async () => {
    const tenant = await seedTenant(admin, "ent-removed");
    await seedSession(admin, tenant); // the owner the organization must keep
    // One session per route: the first refusal clears the active org of its session.
    const sessions = [
      await seedSession(admin, tenant, AUTH_SECRET, "member"),
      await seedSession(admin, tenant, AUTH_SECRET, "member"),
    ];
    await admin`delete from member where organization_id = ${tenant.tenantId} and role = 'member'`;
    for (const [session, path] of [
      [sessions[0] ?? "", "/api/v1/entitlements"],
      [sessions[1] ?? "", PAID_ROUTE],
    ] as const) {
      const res = await getRaw(plain, session, path);
      expect(res.status).toBe(403);
      const error = errorSchema.parse(await res.json());
      expect(error.code).toBe("FORBIDDEN");
      expect(error.message).toBe("Not a member of the active organization");
    }
  });
});

/** A signed cert as raw JSON text. */
function makeCert(over: Record<string, unknown>): string {
  const payload = {
    v: 1,
    license_id: "lic_ent",
    scope: "instance",
    instance_id: instanceId,
    plan: "paid",
    features: [FEATURE],
    limits: {},
    iat: now() - 100,
    exp: now() + 10 * DAY,
    sub_end: now() + 300 * DAY,
    ...over,
  };
  const sig = sign(
    null,
    Buffer.from(CERT_SIGNING_PREFIX + (canonicalize(payload) ?? "")),
    key.privateKey,
  ).toString("base64url");
  return JSON.stringify({
    payload,
    signatures: [{ alg: "Ed25519", kid: key.kid, sig }],
  });
}

async function pasteCert(cert: string): Promise<void> {
  const res = await sendJson(server, cookieA, "POST", "/api/v1/license/cert", {
    cert,
  });
  expect(res.status).toBe(200);
}

/** The license server's push of an org cert: no session, no origin; the signature is the credential. */
async function pushOrgCert(cert: string): Promise<Response> {
  return fetch(`${server.baseUrl}/api/license/org-cert`, {
    method: "POST",
    headers: { "content-type": "application/json" },
    body: JSON.stringify({ cert }),
  });
}

/** An org cert for `org` (this instance unless `over` says otherwise). */
const orgCert = (org: string, over: Record<string, unknown> = {}): string =>
  makeCert({ scope: "org", org_id: org, ...over });

async function paid(cookie: string): Promise<Response> {
  return getRaw(server, cookie, PAID_ROUTE);
}

async function expectNotLicensed(cookie: string): Promise<void> {
  const res = await paid(cookie);
  expect(res.status).toBe(403);
  const body = (await res.json()) as {
    data?: { code?: string; feature?: string };
  };
  expect(body.data).toEqual({
    code: "feature_not_licensed",
    feature: FEATURE,
  });
}

async function licensed(cookie: string): Promise<EntitlementsResponse> {
  return (await (
    await getRaw(server, cookie, "/api/v1/entitlements")
  ).json()) as EntitlementsResponse;
}

const FREE: EntitlementsResponse = {
  plan: "free",
  features: [],
  limits: { "export.per_day": 7 },
  license: null,
  licenseSource: true,
};
const PAID_FEATURES = [{ name: FEATURE, label: "Test paid feature" }];

describe("entitlements with a license cert over HTTP", () => {
  beforeEach(async () => {
    await admin`delete from licensing.instance_license`;
    await admin`delete from licensing.license_iat_seen`;
    await admin`delete from licensing.org_license`;
  });

  it("self-hosted: 403 without a cert, 200 with an instance cert, for every org", async () => {
    await expectNotLicensed(cookieA);
    expect(await licensed(cookieA)).toEqual(FREE);
    await pasteCert(
      makeCert({ limits: { "spans.per_month": 5000, unknown_limit: 9 } }),
    );
    const res = await paid(cookieA);
    expect(res.status).toBe(200);
    expect(await res.json()).toEqual({ ok: true });
    expect((await paid(cookieB)).status).toBe(200);
    expect(await licensed(cookieA)).toEqual({
      plan: "paid",
      features: PAID_FEATURES,
      // The cert's value for a name it sets, the configured one for the rest.
      limits: { "spans.per_month": 5000, "export.per_day": 7 },
      license: {
        scope: "instance",
        plan: "paid",
        state: "active",
        exp: expect.any(Number),
        subEnd: expect.any(Number),
      },
      licenseSource: true,
    });
  });

  it("requires a session", async () => {
    expect((await fetch(`${server.baseUrl}${PAID_ROUTE}`)).status).toBe(401);
    expect((await fetch(`${server.baseUrl}/api/v1/entitlements`)).status).toBe(
      401,
    );
  });

  it("org cert: the license server pushes an org cert, and only that org gets the feature", async () => {
    await stub.control("/control/org-license", {
      org_id: orgA,
      instance_id: instanceId,
      plan: "paid",
      features: [FEATURE],
      limits: { "export.per_day": 3 },
    });
    expect(
      await stub.control("/control/push-org-cert", {
        org_id: orgA,
        core_url: server.baseUrl,
      }),
    ).toEqual({ status: 200 });
    expect((await paid(cookieA)).status).toBe(200);
    await expectNotLicensed(cookieB);
    expect(await licensed(cookieA)).toEqual({
      plan: "paid",
      features: PAID_FEATURES,
      limits: { "export.per_day": 3 },
      license: {
        scope: "org",
        plan: "paid",
        state: "active",
        exp: expect.any(Number),
        subEnd: expect.any(Number),
      },
      licenseSource: true,
    });
    expect(await licensed(cookieB)).toEqual(FREE);
  });

  it("org cert: the owner pulls the org cert, a member cannot, and a cert of another org is refused", async () => {
    const refresh = (cookie: string) =>
      sendJson(server, cookie, "POST", "/api/v1/license/org-cert/refresh", {});
    const memberOfA = await seedSession(
      admin,
      tenantAForSessions,
      undefined,
      "member",
    );
    await stub.control("/control/org-license", {
      org_id: orgA,
      instance_id: instanceId,
      plan: "paid",
      features: [FEATURE],
    });
    expect((await refresh(memberOfA)).status).toBe(403);
    await expectNotLicensed(cookieA);
    const owner = await refresh(cookieA);
    expect(owner.status).toBe(200);
    expect(await owner.json()).toEqual({ orgId: orgA });
    expect((await paid(cookieA)).status).toBe(200);
    await expectNotLicensed(cookieB);

    // The license server answers a request for org A with a cert that names org B.
    await admin`delete from licensing.org_license`;
    await stub.control("/control/org-license", {
      org_id: orgA,
      cert_org_id: orgB,
      instance_id: instanceId,
      plan: "paid",
      features: [FEATURE],
    });
    const mismatch = await refresh(cookieA);
    expect(mismatch.status).toBe(400);
    expect(
      ((await mismatch.json()) as { data?: { reason?: string } }).data?.reason,
    ).toBe("wrong_org");
    const [{ n }] = await admin<
      { n: number }[]
    >`select count(*)::int as n from licensing.org_license`;
    expect(n).toBe(0);
    await expectNotLicensed(cookieA);
    await expectNotLicensed(cookieB);
  });

  it("org cert: an org cert for an unknown org, another instance or the wrong scope is rejected", async () => {
    const reason = async (res: Response) =>
      ((await res.json()) as { data?: { reason?: string } }).data?.reason;
    const other = await pushOrgCert(orgCert("org-that-does-not-exist"));
    expect(other.status).toBe(400);
    expect(await reason(other)).toBe("unknown_org");
    const foreign = await pushOrgCert(
      orgCert(orgA, { instance_id: "inst_someone_else" }),
    );
    expect(foreign.status).toBe(400);
    expect(await reason(foreign)).toBe("wrong_instance");
    // An instance cert is not an org cert.
    const wrongScope = await pushOrgCert(makeCert({}));
    expect(wrongScope.status).toBe(400);
    expect(await reason(wrongScope)).toBe("wrong_scope");
    await expectNotLicensed(cookieA);
    const [{ n }] = await admin<
      { n: number }[]
    >`select count(*)::int as n from licensing.org_license`;
    expect(n).toBe(0);
  });

  it("org cert: a chunked push over 64 KiB gets 413 and the server stays up", async () => {
    const url = new URL(server.baseUrl);
    const status = await new Promise<number>((resolve, reject) => {
      const req = request(
        {
          host: url.hostname,
          port: url.port,
          method: "POST",
          path: "/api/license/org-cert",
          headers: {
            "content-type": "application/json",
            "transfer-encoding": "chunked",
          },
        },
        (res) => resolve(res.statusCode ?? 0),
      );
      req.on("error", reject);
      req.write(`{"cert":"${"x".repeat(40_000)}`);
      req.write("y".repeat(40_000));
      req.end('"}');
    });
    expect(status).toBe(413);
    expect((await fetch(`${server.baseUrl}/api/v1/health`)).status).toBe(200);
  });

  it("org cert: an org cert older than the stored one is refused, for the same license and for another", async () => {
    const newer = orgCert(orgA, { license_id: "lic_one", iat: now() - 10 });
    expect((await pushOrgCert(newer)).status).toBe(200);
    const stored = async () =>
      admin<
        { license_id: string; cert_raw: string }[]
      >`select license_id, cert_raw from licensing.org_license where org_id = ${orgA}`;
    for (const license_id of ["lic_one", "lic_two"]) {
      const res = await pushOrgCert(
        orgCert(orgA, { license_id, iat: now() - 500 }),
      );
      expect(res.status).toBe(409);
      expect(
        ((await res.json()) as { data?: { reason?: string } }).data?.reason,
      ).toBe("older_cert");
    }
    const rows = await stored();
    expect(rows).toHaveLength(1);
    expect(rows[0]?.license_id).toBe("lic_one");
    expect(rows[0]?.cert_raw).toBe(newer);
    expect((await paid(cookieA)).status).toBe(200);
  });

  it("org cert: a removed member gets the requirePermission error, not the org plan", async () => {
    // One session per route: the first refusal clears the active org of its session.
    const [onEntitlements, onRoute, stillMember] = [
      await seedSession(admin, tenantAForSessions, undefined, "member"),
      await seedSession(admin, tenantAForSessions, undefined, "member"),
      await seedSession(admin, tenantAForSessions, undefined, "member"),
    ];
    expect((await pushOrgCert(orgCert(orgA))).status).toBe(200);
    expect((await paid(stillMember)).status).toBe(200);
    await admin`delete from member where organization_id = ${orgA} and role = 'member'`;
    for (const [cookie, path] of [
      [onEntitlements, "/api/v1/entitlements"],
      [onRoute, PAID_ROUTE],
    ] as const) {
      const res = await getRaw(server, cookie, path);
      expect(res.status).toBe(403);
      const error = errorSchema.parse(await res.json());
      expect(error.code).toBe("FORBIDDEN");
      expect(error.message).toBe("Not a member of the active organization");
    }
  });
});

/** One span, as OTLP/JSON. */
const ONE_SPAN = {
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
              name: "license-limits",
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

/** A seeded tenant, its owner session and an org cert with `limits`, pushed; read by the `limited` server. */
async function licensedTenant(
  label: string,
  limits: Record<string, number | null>,
): Promise<{ tenant: Tenant; cookie: string }> {
  const tenant = await seedTenant(admin, label);
  const cookie = await seedSession(admin, tenant);
  expect((await pushOrgCert(orgCert(tenant.tenantId, { limits }))).status).toBe(
    200,
  );
  return { tenant, cookie };
}

describe("license limits replace the configured ones, name by name", () => {
  beforeEach(async () => {
    await admin`delete from licensing.instance_license`;
    await admin`delete from licensing.license_iat_seen`;
    await admin`delete from licensing.org_license`;
  });

  // The `limited` server configures spans.per_month 1000, factor 1.5 and export.per_day 3.
  it("ingest: the cert sets spans.per_month, the configured factor still applies: 429 at cert value x factor", async () => {
    const { tenant } = await licensedTenant("lim-spans", {
      "spans.per_month": 2,
    });
    // Cap = 2 x 1.5 = 3: three requests below it, the fourth refused (not at 1000, not at 2).
    for (let i = 0; i < 3; i++) {
      expect((await postTraces(limited, tenant.secret, ONE_SPAN)).status).toBe(
        200,
      );
    }
    const refused = await postTraces(limited, tenant.secret, ONE_SPAN);
    expect(refused.status).toBe(429);
    expect(refused.headers.get("retry-after")).not.toBeNull();
  });

  it("export: a null in the cert lifts the configured limit for that org only", async () => {
    const licensedOrg = await licensedTenant("lim-export", {
      "export.per_day": null,
    });
    const plainTenant = await seedTenant(admin, "lim-export-free");
    const plainCookie = await seedSession(admin, plainTenant);
    const exportOf = async (cookie: string, t: Tenant) => {
      const res = await getRaw(
        limited,
        cookie,
        `/api/v1/projects/${t.projectId}/export`,
      );
      await res.text();
      return res.status;
    };
    // The configured limit is 3 a day: the licensed org goes past it.
    for (let i = 0; i < 5; i++) {
      expect(await exportOf(licensedOrg.cookie, licensedOrg.tenant)).toBe(200);
    }
    for (let i = 0; i < 3; i++) {
      expect(await exportOf(plainCookie, plainTenant)).toBe(200);
    }
    expect(await exportOf(plainCookie, plainTenant)).toBe(429);
  });

  it("members.max and projects.max: 409 limit_reached from the cert, what exists stays", async () => {
    // The seeded org has its owner and one project: members 1 of 2, projects 1 of 1.
    const { tenant, cookie } = await licensedTenant("lim-count", {
      "members.max": 2,
      "projects.max": 1,
    });
    const invite = (email: string) =>
      sendJson(
        limited,
        cookie,
        "POST",
        "/api/v1/auth/organization/invite-member",
        {
          email,
          role: "member",
        },
      );
    expect((await invite("first@example.test")).status).toBe(200);
    // The pending invitation holds the second seat.
    const full = await invite("second@example.test");
    expect(full.status).toBe(409);
    expect(refusalSchema.parse(await full.json()).data).toEqual({
      code: "limit_reached",
      limit: "members.max",
      max: 2,
    });
    const project = await sendJson(
      limited,
      cookie,
      "POST",
      "/api/v1/projects",
      {
        name: "Second project",
      },
    );
    expect(project.status).toBe(409);
    expect(refusalSchema.parse(await project.json()).data).toEqual({
      code: "limit_reached",
      limit: "projects.max",
      max: 1,
    });
    const [members] = await admin<{ n: number }[]>`
      select count(*)::int as n from member where organization_id = ${tenant.tenantId}`;
    expect(members?.n).toBe(1);
    const projects = (await (
      await getRaw(limited, cookie, "/api/v1/projects")
    ).json()) as { id: string }[];
    expect(projects.map((p) => p.id)).toEqual([tenant.projectId]);
  });

  it("retention.max_days: 409 limit_reached above the limit (ledger and text), saved at the limit", async () => {
    const { tenant, cookie } = await licensedTenant("lim-retention", {
      "retention.max_days": 30,
    });
    const path = `/api/v1/projects/${tenant.projectId}/environments/${tenant.environmentId}/settings`;
    const above = await sendJson(limited, cookie, "PATCH", path, {
      ledgerRetentionDays: 31,
    });
    expect(above.status).toBe(409);
    expect(refusalSchema.parse(await above.json()).data).toEqual({
      code: "limit_reached",
      limit: "retention.max_days",
      max: 30,
    });
    const equal = await sendJson(limited, cookie, "PATCH", path, {
      ledgerRetentionDays: 30,
    });
    expect(equal.status).toBe(200);
    expect(await equal.json()).toEqual({ ledgerRetentionDays: 30 });
    // The text retention of the project has the same ceiling.
    const textPath = `/api/v1/projects/${tenant.projectId}/settings`;
    const textAbove = await sendJson(limited, cookie, "PATCH", textPath, {
      textRetentionDays: 31,
    });
    expect(textAbove.status).toBe(409);
    expect(refusalSchema.parse(await textAbove.json()).data).toEqual({
      code: "limit_reached",
      limit: "retention.max_days",
      max: 30,
    });
    const textEqual = await sendJson(limited, cookie, "PATCH", textPath, {
      textRetentionDays: 30,
    });
    expect(textEqual.status).toBe(200);
    expect(await textEqual.json()).toMatchObject({ textRetentionDays: 30 });
  });
});

describe("named limits at boot", () => {
  it("Node does not boot with an invalid named-limit value", async () => {
    const child = spawn(...serverCommand(), {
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

describe("entitlements read by role (contract getEntitlements)", () => {
  let entWorld: World;
  beforeAll(async () => {
    entWorld = await seedWorld(admin, plain);
  });

  it.each(ORG_ROLES.map((role) => ({ role })))(
    "$role of the org reads the free plan with no features, and nothing changes",
    async ({ role }) => {
      const before = await snapshotTenant(admin, entWorld.A.tenant.tenantId);
      const res = await api(
        plain,
        { cookie: entWorld.A.cookies[role] },
        "GET",
        "/api/v1/entitlements",
      );
      expect(res.status).toBe(200);
      const body = entitlementsResponseSchema.parse(res.body);
      expect(body.plan).toBe("free");
      expect(body.features).toEqual([]);
      expect(body.license).toBeNull();
      expect(await snapshotTenant(admin, entWorld.A.tenant.tenantId)).toEqual(
        before,
      );
    },
  );

  it("answers the free plan with no features to a user with no organization", async () => {
    const { cookie } = await seedUser(admin);
    const res = await api(plain, { cookie }, "GET", "/api/v1/entitlements");
    expect(res.status).toBe(200);
    const body = entitlementsResponseSchema.parse(res.body);
    expect(body.plan).toBe("free");
    expect(body.features).toEqual([]);
  });

  it("answers 401 UNAUTHORIZED with no session", async () => {
    const res = await fetch(`${plain.baseUrl}/api/v1/entitlements`);
    expect(res.status).toBe(401);
    expect(errorSchema.parse(await res.json())).toMatchObject({
      code: "UNAUTHORIZED",
    });
  });
});
