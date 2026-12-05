import {
  createHash,
  generateKeyPairSync,
  sign,
  type KeyObject,
} from "node:crypto";
import canonicalize from "canonicalize";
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
import type { EntitlementsResponse } from "../../shared/entitlements";
import { CERT_SIGNING_PREFIX, type LicenseStatus } from "../../shared/license";
import {
  getRaw,
  sendJson,
  startServer,
  type RunningServer,
} from "./harness.ts";
import { startLicenseStub, type LicenseStub } from "../support/license-stub.ts";
import { seedSession, seedTenant, type Tenant } from "./seed.ts";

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
let stub: LicenseStub;
let orgB = "";
let instanceId = "";
let cookieA = "";
let cookieB = "";
let orgA = "";
let tenantAForSessions: Tenant;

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
  const res = await sendJson(server, cookieA, "POST", "/api/license/cert", {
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

/** Verified email of the user of tenant A, listed as the instance admin of the server. */
const INSTANCE_ADMIN_EMAIL = "ent-instance-admin@example.test";

beforeAll(async () => {
  admin = postgres(inject("adminUrl"));
  stub = await startLicenseStub();
  server = await startServer({
    NUXT_LICENSE_CACHE_SECONDS: "0",
    CTXFLOW_LICENSE_SERVER_URL: stub.baseUrl,
    NUXT_ENTITLEMENTS_CACHE_SECONDS: "0",
    CTXFLOW_INSTANCE_ADMINS: INSTANCE_ADMIN_EMAIL,
    // The free plan takes its limits from here; the config never grants a feature.
    CTXFLOW_PLANS_CONFIG: JSON.stringify({
      free: { limits: { max_projects: 1 } },
    }),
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
      await getRaw(server, cookieA, "/api/license")
    ).json()) as LicenseStatus
  ).instanceId;
});

beforeEach(async () => {
  await admin`delete from licensing.instance_license`;
  await admin`delete from licensing.license_iat_seen`;
  await admin`delete from licensing.org_license`;
});

afterAll(async () => {
  server?.process.kill("SIGTERM");
  stub?.process.kill("SIGTERM");
  await admin?.end();
});

const FREE: EntitlementsResponse = {
  plan: "free",
  features: [],
  limits: { max_projects: 1 },
  license: null,
};
const PAID_FEATURES = [{ name: FEATURE, label: "Test paid feature" }];

describe("entitlements over HTTP (V3)", () => {
  it("self-hosted: 403 without a cert, 200 with an instance cert, for every org", async () => {
    await expectNotLicensed(cookieA);
    expect(await entitlements(cookieA)).toEqual(FREE);
    await pasteCert(makeCert({ limits: { max_members: 5, unknown_limit: 9 } }));
    const res = await paid(cookieA);
    expect(res.status).toBe(200);
    expect(await res.json()).toEqual({ ok: true });
    expect((await paid(cookieB)).status).toBe(200);
    expect(await entitlements(cookieA)).toEqual({
      plan: "paid",
      features: PAID_FEATURES,
      limits: { max_members: 5 },
      license: {
        scope: "instance",
        plan: "paid",
        state: "active",
        exp: expect.any(Number),
        subEnd: expect.any(Number),
      },
    });
  });

  it("requires a session", async () => {
    expect((await fetch(`${server.baseUrl}${ROUTE}`)).status).toBe(401);
    expect((await fetch(`${server.baseUrl}/api/entitlements`)).status).toBe(
      401,
    );
  });

  it("cloud: the license server pushes an org cert, and only that org gets the feature", async () => {
    await stub.control("/control/org-license", {
      org_id: orgA,
      instance_id: instanceId,
      plan: "paid",
      features: [FEATURE],
      limits: { max_members: 3 },
    });
    expect(
      await stub.control("/control/push-org-cert", {
        org_id: orgA,
        core_url: server.baseUrl,
      }),
    ).toEqual({ status: 200 });
    expect((await paid(cookieA)).status).toBe(200);
    await expectNotLicensed(cookieB);
    expect(await entitlements(cookieA)).toEqual({
      plan: "paid",
      features: PAID_FEATURES,
      limits: { max_members: 3 },
      license: {
        scope: "org",
        plan: "paid",
        state: "active",
        exp: expect.any(Number),
        subEnd: expect.any(Number),
      },
    });
    expect(await entitlements(cookieB)).toEqual(FREE);
  });

  it("cloud: the owner pulls the org cert, a member cannot, and a cert of another org is refused", async () => {
    const refresh = (cookie: string) =>
      sendJson(server, cookie, "POST", "/api/license/org-cert/refresh", {});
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

  it("cloud: an org cert for an unknown org, another instance or the wrong scope is rejected", async () => {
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

  it("cloud: a chunked push over 64 KiB gets 413 and the server stays up", async () => {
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
    expect((await fetch(`${server.baseUrl}/api/health`)).status).toBe(200);
  });

  it("cloud: an org cert older than the stored one is refused, for the same license and for another", async () => {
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

  it("cloud: a removed member gets the requirePermission error, not the org plan", async () => {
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
});
