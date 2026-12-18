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
import { CERT_SIGNING_PREFIX, GRACE_SECONDS } from "../../shared/license";
import {
  getRaw,
  sendJson,
  startServer,
  type RunningServer,
} from "./harness.ts";
import { seedSession, seedTenant } from "./seed.ts";
import { api, seedWorld, snapshotTenant, type World } from "./world.ts";
import type { LicenseStatusBody as LicenseStatus } from "../../app/src/generated/api/types.gen";

interface TestKey {
  kid: string;
  privateKey: KeyObject;
  publicKey: string;
}

/** An Ed25519 key pair made in memory; `kid` is 16 hex of the SHA-256 of the raw public key. */
function newKey(): TestKey {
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

const active = newKey();
const standby = newKey();

const now = (): number => Math.floor(Date.now() / 1000);
const DAY = 86_400;

interface SignWith {
  alg: string;
  kid: string;
  /** Signs with this key; a string is used as the signature itself. */
  key: KeyObject | string;
}

const asActive: SignWith = {
  alg: "Ed25519",
  kid: active.kid,
  key: active.privateKey,
};

/** Signs `"ctxflow-license-v1\n" || JCS(payload)` as each signer says and returns the cert as raw JSON text. */
function makeCert(
  payload: Record<string, unknown>,
  signers: SignWith[] = [asActive],
): string {
  const message = Buffer.from(
    CERT_SIGNING_PREFIX + (canonicalize(payload) ?? ""),
  );
  return JSON.stringify({
    payload,
    signatures: signers.map(({ alg, kid, key }) => ({
      alg,
      kid,
      sig:
        typeof key === "string"
          ? key
          : sign(null, message, key).toString("base64url"),
    })),
  });
}

let admin: postgres.Sql;
let server: RunningServer;
let cookie: string;
let instanceId = "";

/** A valid v1 payload bound to this instance; `over` replaces fields. */
function payload(over: Record<string, unknown> = {}): Record<string, unknown> {
  return {
    v: 1,
    license_id: "lic_test",
    scope: "instance",
    instance_id: instanceId,
    plan: "paid",
    features: ["feature_a"],
    limits: {},
    iat: now() - 100,
    exp: now() + 10 * DAY,
    sub_end: now() + 300 * DAY,
    ...over,
  };
}

const postCert = (cert: string) =>
  sendJson(server, cookie, "POST", "/api/v1/license/cert", { cert });

async function status(): Promise<LicenseStatus> {
  return (await (
    await getRaw(server, cookie, "/api/v1/license")
  ).json()) as LicenseStatus;
}

async function expectRejected(
  cert: string,
  code: number,
  reason: string,
): Promise<void> {
  const res = await postCert(cert);
  expect(res.status).toBe(code);
  const body = (await res.json()) as { data?: { reason?: string } };
  expect(body.data?.reason).toBe(reason);
  expect((await status()).state).toBe("unlicensed");
}

/** Forgets the stored cert and the highest iat seen, so a test can start from a clean license. */
async function resetLicense(): Promise<void> {
  await admin`delete from licensing.instance_license`;
  await admin`delete from licensing.license_iat_seen`;
}

/** Verified email of the signed-in user, listed as the instance admin of the server. */
const INSTANCE_ADMIN_EMAIL = "license-instance-admin@example.test";

beforeAll(async () => {
  admin = postgres(inject("adminUrl"));
  server = await startServer({
    CTXFLOW_LICENSE_CACHE_SECONDS: "0",
    CTXFLOW_INSTANCE_ADMINS: INSTANCE_ADMIN_EMAIL,
    CTXFLOW_TEST_PUBLIC_KEYS: JSON.stringify(
      [active, standby].map((k) => ({
        alg: "Ed25519",
        kid: k.kid,
        publicKey: k.publicKey,
      })),
    ),
  });
  cookie = await seedSession(
    admin,
    await seedTenant(admin, "license"),
    undefined,
    "owner",
    INSTANCE_ADMIN_EMAIL,
  );
  instanceId = (await status()).instanceId;
});

beforeEach(async () => {
  await resetLicense();
  await admin`update licensing.instance set max_seen_now = 0`;
});

afterAll(async () => {
  server?.process.kill("SIGTERM");
  await admin.end();
});

describe("license cert (V1)", () => {
  it("starts as unlicensed with a stable instance id", async () => {
    const first = await status();
    expect(first.state).toBe("unlicensed");
    expect(first.instanceId).toMatch(/^inst_[0-9a-f]{32}$/);
    expect((await status()).instanceId).toBe(first.instanceId);
  });

  it("accepts a valid cert and reports it", async () => {
    const res = await postCert(makeCert(payload()));
    expect(res.status).toBe(200);
    const got = await status();
    expect(got).toMatchObject({
      state: "active",
      plan: "paid",
      features: ["feature_a"],
      subEndWarning: false,
    });
  });

  it("rejects a payload with one byte changed", async () => {
    const cert = makeCert(payload());
    await expectRejected(
      cert.replace('"paid"', '"paie"'),
      400,
      "bad_signature",
    );
  });

  it("rejects a signature with one byte changed", async () => {
    const parsed = JSON.parse(makeCert(payload())) as {
      signatures: { sig: string }[];
    };
    const sig = parsed.signatures[0]!;
    sig.sig = (sig.sig.startsWith("A") ? "B" : "A") + sig.sig.slice(1);
    await expectRejected(JSON.stringify(parsed), 400, "bad_signature");
  });

  it("rejects a kid that is not in the keyring", async () => {
    const cert = makeCert(payload(), [
      { ...asActive, kid: "ffffffffffffffff" },
    ]);
    await expectRejected(cert, 400, "missing_signature");
  });

  it("ignores a signature of an unknown alg next to a valid Ed25519 one", async () => {
    const cert = makeCert(payload(), [
      { alg: "ML-DSA-65", kid: "x", key: "AAAA" },
      asActive,
    ]);
    expect((await postCert(cert)).status).toBe(200);
    expect((await status()).state).toBe("active");
  });

  it("rejects a cert with only a signature of an unknown alg", async () => {
    const cert = makeCert(payload(), [
      { alg: "ML-DSA-65", kid: "x", key: "AAAA" },
    ]);
    await expectRejected(cert, 400, "missing_signature");
  });

  it("rejects a known (alg, kid) that fails even next to a valid one", async () => {
    const forged: SignWith = { alg: "Ed25519", kid: standby.kid, key: "AAAA" };
    await expectRejected(
      makeCert(payload(), [asActive, forged]),
      400,
      "bad_signature",
    );
  });

  it("keeps a cert valid when the payload has a field the schema does not know", async () => {
    const cert = makeCert(payload({ new_field: { nested: [1, "x", true] } }));
    expect((await postCert(cert)).status).toBe(200);
    expect((await status()).state).toBe("active");
  });

  it("rejects a cert bound to another instance", async () => {
    await expectRejected(
      makeCert(payload({ instance_id: "inst_other" })),
      400,
      "wrong_instance",
    );
  });

  it("rejects a cert with iat after exp", async () => {
    const cert = makeCert(payload({ iat: now() + 5 * DAY, exp: now() + DAY }));
    await expectRejected(cert, 400, "iat_after_exp");
  });

  it("rejects a cert with an unknown version", async () => {
    await expectRejected(makeCert(payload({ v: 2 })), 400, "unknown_version");
  });

  it("rejects a cert older than the stored one of the same license", async () => {
    const newer = makeCert(payload({ iat: now() - 10, plan: "paid" }));
    const older = makeCert(payload({ iat: now() - 500, plan: "other" }));
    expect((await postCert(newer)).status).toBe(200);
    const res = await postCert(older);
    expect(res.status).toBe(409);
    expect(
      ((await res.json()) as { data?: { reason?: string } }).data?.reason,
    ).toBe("older_cert");
    expect((await status()).plan).toBe("paid");
    // The same cert again, and another license with an older iat, are fine.
    expect((await postCert(newer)).status).toBe(200);
    expect(
      (
        await postCert(
          makeCert(payload({ license_id: "lic_b", iat: now() - 900 })),
        )
      ).status,
    ).toBe(200);
  });

  it("derives the four states from exp, sub_end and the highest clock seen", async () => {
    // active, with the sub_end warning inside 30 days
    await postCert(
      makeCert(payload({ exp: now() + DAY, sub_end: now() + 10 * DAY })),
    );
    expect(await status()).toMatchObject({
      state: "active",
      subEndWarning: true,
    });

    // grace: past exp, inside 14 days
    await resetLicense();
    await postCert(
      makeCert(payload({ iat: now() - 10 * DAY, exp: now() - DAY })),
    );
    expect((await status()).state).toBe("grace");

    // expired: past exp + 14 days
    await resetLicense();
    await postCert(
      makeCert(
        payload({ iat: now() - 40 * DAY, exp: now() - GRACE_SECONDS - DAY }),
      ),
    );
    expect((await status()).state).toBe("expired");

    // a clock moved back does not return active: the instance already saw a later time
    await resetLicense();
    await postCert(makeCert(payload({ exp: now() + 3600 })));
    expect((await status()).state).toBe("active");
    await admin`update licensing.instance set max_seen_now = ${now() + 7200}`;
    expect((await status()).state).toBe("grace");
  });

  it("needs a signed-in session", async () => {
    const res = await fetch(`${server.baseUrl}/api/v1/license`);
    expect(res.status).toBe(401);
  });
});

/** The licensing tables as one digest, to show a refused call changed no row (except the clock mark, passed separately). */
async function licensingDigest(): Promise<string> {
  const rows = await admin<{ doc: string }[]>`
    select doc from (
      select 'license:' || to_jsonb(l)::text as doc from licensing.instance_license l
      union all select 'seen:' || to_jsonb(i)::text from licensing.license_iat_seen i
      union all select 'org:' || to_jsonb(o)::text from licensing.org_license o
    ) q order by doc`;
  return createHash("sha256")
    .update(rows.map((r) => r.doc).join("\n"))
    .digest("hex");
}

describe("pasted cert: persisted effects (`license.cert.create`)", () => {
  it("lifecycle: stores the cert, keeps the renewal state for the same license and clears it for another", async () => {
    const iat = now() - 100;
    const first = await postCert(makeCert(payload({ iat })));
    expect(first.status).toBe(200);
    expect(await first.json()).toMatchObject({ state: "active", plan: "paid" });

    const [stored] = await admin<
      {
        license_id: string;
        iat: string;
        renewal_token: string | null;
        last_renewed_at: Date | null;
        cert_raw: string;
      }[]
    >`select license_id, iat::text, renewal_token, last_renewed_at, cert_raw from licensing.instance_license`;
    expect(stored).toMatchObject({
      license_id: "lic_test",
      iat: String(iat),
      renewal_token: null,
      last_renewed_at: null,
    });
    expect(JSON.parse(stored?.cert_raw ?? "{}")).toMatchObject({
      payload: { license_id: "lic_test", plan: "paid" },
    });
    const [seen] = await admin<
      { max_iat: string }[]
    >`select max_iat::text from licensing.license_iat_seen where license_id = 'lic_test'`;
    expect(seen?.max_iat).toBe(String(iat));
    const [clock] = await admin<
      { max_seen_now: string }[]
    >`select max_seen_now::text from licensing.instance`;
    expect(Number(clock?.max_seen_now)).toBeGreaterThanOrEqual(now() - 5);

    // The same license, newer: the renewal token and the renewal time stay (set here as an activation would).
    await admin`update licensing.instance_license set renewal_token = 'tok-kept', last_renewed_at = now()`;
    const newer = await postCert(
      makeCert(payload({ iat: iat + 50, plan: "paid-2" })),
    );
    expect(newer.status).toBe(200);
    const [kept] = await admin<
      {
        renewal_token: string | null;
        last_renewed_at: Date | null;
        iat: string;
      }[]
    >`select renewal_token, last_renewed_at, iat::text from licensing.instance_license`;
    expect(kept?.renewal_token).toBe("tok-kept");
    expect(kept?.last_renewed_at).not.toBeNull();
    expect(kept?.iat).toBe(String(iat + 50));
    expect((await status()).plan).toBe("paid-2");

    // Another license: both are cleared and the high-water mark of each license is kept.
    const other = await postCert(
      makeCert(payload({ license_id: "lic_other", iat: iat + 60 })),
    );
    expect(other.status).toBe(200);
    const [swapped] = await admin<
      {
        license_id: string;
        renewal_token: string | null;
        last_renewed_at: Date | null;
      }[]
    >`select license_id, renewal_token, last_renewed_at from licensing.instance_license`;
    expect(swapped).toMatchObject({
      license_id: "lic_other",
      renewal_token: null,
      last_renewed_at: null,
    });
    const marks = await admin<
      { license_id: string }[]
    >`select license_id from licensing.license_iat_seen where license_id in ('lic_test', 'lic_other') order by license_id`;
    expect(marks.map((m) => m.license_id)).toEqual(["lic_other", "lic_test"]);
    // Read back.
    expect(await status()).toMatchObject({
      state: "active",
      lastRenewedAt: null,
    });
  });

  it("a rejected cert leaves the stored license and every licensing row as they were", async () => {
    expect((await postCert(makeCert(payload()))).status).toBe(200);
    const before = await licensingDigest();
    await admin`update licensing.instance set max_seen_now = 0`;
    for (const [cert, code, reason] of [
      [
        makeCert(payload(), [{ ...asActive, key: "AAAA" }]),
        400,
        "bad_signature",
      ],
      [makeCert(payload({ scope: "org", org_id: "x" })), 400, "wrong_scope"],
      [makeCert(payload({ iat: now() - 9000 })), 409, "older_cert"],
    ] as const) {
      const res = await postCert(cert);
      expect(res.status, reason).toBe(code);
      expect(await res.json(), reason).toMatchObject({ data: { reason } });
    }
    expect(await licensingDigest()).toBe(before);
    // The trace a refusal leaves by design: the clock mark moved.
    const [clock] = await admin<
      { max_seen_now: string }[]
    >`select max_seen_now::text from licensing.instance`;
    expect(Number(clock?.max_seen_now)).toBeGreaterThanOrEqual(now() - 5);
    expect((await status()).state).toBe("active");
  });
});

describe("license routes by role (`license.*`)", () => {
  let world: World;
  beforeAll(async () => {
    world = await seedWorld(admin, server);
  });

  const roles = ["owner", "admin", "member", "viewer"] as const;
  const routes = [
    { path: "/api/v1/license/activate", body: { key: "k" } },
    { path: "/api/v1/license/cert", body: { cert: "{}" } },
    { path: "/api/v1/license/renew", body: {} },
  ];
  const rows = roles.flatMap((role) =>
    routes.map((route) => ({ role, ...route })),
  );
  it.each(rows)(
    "$role of an organization that is not the instance admin: $path is 403, nothing changed",
    async ({ role, path, body }) => {
      expect((await postCert(makeCert(payload()))).status).toBe(200);
      const before = await licensingDigest();
      const beforeA = await snapshotTenant(admin, world.A.tenant.tenantId);
      const res = await api(
        server,
        { cookie: world.A.cookies[role] },
        "POST",
        path,
        body,
      );
      expect(res.status).toBe(403);
      expect(res.body).toMatchObject({ code: "FORBIDDEN", status: 403 });
      expect(await licensingDigest()).toBe(before);
      expect(await snapshotTenant(admin, world.A.tenant.tenantId)).toEqual(
        beforeA,
      );
    },
  );

  it.each(roles.filter((r) => r !== "owner").map((role) => ({ role })))(
    "$role cannot refresh the org cert (owner only): 403, nothing changed",
    async ({ role }) => {
      const before = await licensingDigest();
      const res = await api(
        server,
        { cookie: world.A.cookies[role] },
        "POST",
        "/api/v1/license/org-cert/refresh",
        {},
      );
      expect(res.status).toBe(403);
      expect(await licensingDigest()).toBe(before);
    },
  );

  it.each(roles.map((role) => ({ role })))(
    "$role reads the reduced license status: canManage false, no instance fields",
    async ({ role }) => {
      const res = await api(
        server,
        { cookie: world.A.cookies[role] },
        "GET",
        "/api/v1/license",
      );
      expect(res.status).toBe(200);
      expect(res.body).toMatchObject({ canManage: false, state: "unlicensed" });
      for (const field of ["instanceId", "lastRenewedAt", "keyFromEnv"]) {
        expect(res.body, field).not.toHaveProperty(field);
      }
    },
  );

  const licenseRoutes = [
    { method: "GET" as const, path: "/api/v1/license" },
    { method: "POST" as const, path: "/api/v1/license/activate" },
    { method: "POST" as const, path: "/api/v1/license/cert" },
    { method: "POST" as const, path: "/api/v1/license/renew" },
    { method: "POST" as const, path: "/api/v1/license/org-cert/refresh" },
  ];
  it.each(licenseRoutes)(
    "$method $path with no credential and the exact Origin is 401 UNAUTHORIZED",
    async ({ method, path }) => {
      const res = await fetch(`${server.baseUrl}${path}`, {
        method,
        headers: { origin: server.baseUrl, "content-type": "application/json" },
        ...(method === "POST" ? { body: "{}" } : {}),
      });
      expect(res.status).toBe(401);
      expect(await res.json()).toMatchObject({ code: "UNAUTHORIZED" });
    },
  );
  it.each(licenseRoutes)(
    "$method $path with an invalid Bearer credential is 401",
    async ({ method, path }) => {
      const res = await api(
        server,
        { bearer: "not-a-credential" },
        method,
        path,
        method === "POST" ? {} : undefined,
      );
      expect(res.status).toBe(401);
    },
  );
});
