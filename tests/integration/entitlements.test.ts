import {
  createHash,
  generateKeyPairSync,
  sign,
  type KeyObject,
} from "node:crypto";
import canonicalize from "canonicalize";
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
import type { EntitlementsResponse } from "../../shared/entitlements";
import { CERT_SIGNING_PREFIX, type LicenseStatus } from "../../shared/license";
import {
  getRaw,
  sendJson,
  startServer,
  type RunningServer,
} from "./harness.ts";
import { seedSession, seedTenant } from "./seed.ts";

// Name of the paid feature of the test build (server/ee/test-feature.ts).
const FEATURE = "ctxflow_test_paid_feature";
const ROUTE = "/api/_test/paid-feature";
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

let admin: postgres.Sql;
let server: RunningServer;
let instanceId = "";
let cookieA = "";
let cookieB = "";
let orgA = "";

/** A signed cert as raw JSON text. */
function makeCert(over: Record<string, unknown>): string {
  const payload = {
    v: 1,
    license_id: "lic_ent",
    mode: "self_hosted",
    instance_id: instanceId,
    plan: "team",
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
  const res = await sendJson(server, cookieA, "POST", "/api/license/cert", {
    cert,
  });
  expect(res.status).toBe(200);
}

async function paid(cookie: string): Promise<Response> {
  return getRaw(server, cookie, ROUTE);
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

async function entitlements(cookie: string): Promise<EntitlementsResponse> {
  return (await (
    await getRaw(server, cookie, "/api/entitlements")
  ).json()) as EntitlementsResponse;
}

beforeAll(async () => {
  admin = postgres(inject("adminUrl"));
  server = await startServer({
    NUXT_LICENSE_CACHE_SECONDS: "0",
    NUXT_ENTITLEMENTS_CACHE_SECONDS: "0",
    // Cloud mode by configuration alone must give nothing: only a cloud cert does.
    CTXFLOW_MODE: "cloud",
    CTXFLOW_PLANS_CONFIG: JSON.stringify({
      free: { features: [], limits: { max_projects: 1 } },
      prices: {},
    }),
    CTXFLOW_TEST_PUBLIC_KEYS: JSON.stringify([
      { alg: "Ed25519", kid: key.kid, publicKey: key.publicKey },
    ]),
  });
  const tenantA = await seedTenant(admin, "ent-a");
  orgA = tenantA.tenantId;
  cookieA = await seedSession(admin, tenantA);
  cookieB = await seedSession(admin, await seedTenant(admin, "ent-b"));
  instanceId = (
    (await (
      await getRaw(server, cookieA, "/api/license")
    ).json()) as LicenseStatus
  ).instanceId;
});

beforeEach(async () => {
  await admin`delete from instance_license`;
  await admin`delete from license_iat_seen`;
  await admin`delete from org_subscription`;
});

afterAll(async () => {
  server?.process.kill("SIGTERM");
  await admin?.end();
});

describe("entitlements over HTTP (V3)", () => {
  it("self-hosted: 403 in community, 200 with a Team cert that has the feature", async () => {
    await expectNotLicensed(cookieA);
    expect(await entitlements(cookieA)).toEqual({
      mode: "self_hosted",
      plan: "community",
      features: [],
      limits: {},
    });
    await pasteCert(makeCert({ limits: { max_members: 5, unknown_limit: 9 } }));
    const res = await paid(cookieA);
    expect(res.status).toBe(200);
    expect(await res.json()).toEqual({ ok: true });
    // The same cert gives the whole instance the feature, in any org.
    expect((await paid(cookieB)).status).toBe(200);
    expect(await entitlements(cookieA)).toEqual({
      mode: "self_hosted",
      plan: "team",
      features: [{ name: FEATURE, label: "Test paid feature" }],
      limits: { max_members: 5 },
    });
  });

  it("self-hosted: a cert without the feature, or with an unknown one, gives nothing", async () => {
    await pasteCert(makeCert({ features: ["not_in_the_catalog"] }));
    await expectNotLicensed(cookieA);
    expect((await entitlements(cookieA)).features).toEqual([]);
  });

  it("requires a session", async () => {
    expect((await fetch(`${server.baseUrl}${ROUTE}`)).status).toBe(401);
    expect((await fetch(`${server.baseUrl}/api/entitlements`)).status).toBe(
      401,
    );
  });

  it("cloud: org_subscription counts only with a cloud cert, per org", async () => {
    await admin`insert into org_subscription (tenant_id, plan, features, limits)
      values (${orgA}, 'team', ${admin.json([FEATURE])}, ${admin.json({ max_members: 3 })})`;
    // CTXFLOW_MODE=cloud and the row, but no cert: Community.
    await expectNotLicensed(cookieA);
    // A self-hosted cert in a cloud-configured deployment is self-hosted: the row is ignored.
    await pasteCert(makeCert({ features: [] }));
    await expectNotLicensed(cookieA);
    expect((await entitlements(cookieA)).mode).toBe("self_hosted");

    await admin`delete from instance_license`;
    await admin`delete from license_iat_seen`;
    await pasteCert(makeCert({ mode: "cloud", features: [] }));
    expect((await paid(cookieA)).status).toBe(200);
    await expectNotLicensed(cookieB);
    expect(await entitlements(cookieA)).toEqual({
      mode: "cloud",
      plan: "team",
      features: [{ name: FEATURE, label: "Test paid feature" }],
      limits: { max_members: 3 },
    });
    // No row: the Free plan of the plans config.
    expect(await entitlements(cookieB)).toEqual({
      mode: "cloud",
      plan: "free",
      features: [],
      limits: { max_projects: 1 },
    });
  });

  it("cloud: a removed member gets the requirePermission error, not the org plan", async () => {
    const tenant = {
      tenantId: orgA,
      projectId: "",
      environmentId: "",
      keyId: "",
      secret: "",
    };
    // One session per route: the first refusal clears the active org of its session.
    const [onEntitlements, onRoute, stillMember] = [
      await seedSession(admin, tenant, undefined, "member"),
      await seedSession(admin, tenant, undefined, "member"),
      await seedSession(admin, tenant, undefined, "member"),
    ];
    await admin`insert into org_subscription (tenant_id, plan, features, limits)
      values (${orgA}, 'team', ${admin.json([FEATURE])}, ${admin.json({})})`;
    await pasteCert(makeCert({ mode: "cloud", features: [] }));
    expect((await paid(stillMember)).status).toBe(200);
    await admin`delete from member where organization_id = ${orgA} and role = 'member'`;
    for (const [cookie, path] of [
      [onEntitlements, "/api/entitlements"],
      [onRoute, ROUTE],
    ] as const) {
      const res = await getRaw(server, cookie, path);
      expect(res.status).toBe(403);
      expect(
        ((await res.json()) as { statusMessage?: string }).statusMessage,
      ).toBe("Not a member of the active organization");
    }
  });

  it("cloud: an expired cloud cert gives back Community", async () => {
    await admin`insert into org_subscription (tenant_id, plan, features, limits)
      values (${orgA}, 'team', ${admin.json([FEATURE])}, ${admin.json({})})`;
    await pasteCert(
      makeCert({
        mode: "cloud",
        iat: now() - 40 * DAY,
        exp: now() - 20 * DAY,
        sub_end: now() + 300 * DAY,
      }),
    );
    await expectNotLicensed(cookieA);
  });
});
