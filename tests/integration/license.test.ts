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
import {
  CERT_SIGNING_PREFIX,
  GRACE_SECONDS,
  type LicenseStatus,
} from "../../shared/license";
import {
  getRaw,
  sendJson,
  startServer,
  type RunningServer,
} from "./harness.ts";
import { seedSession, seedTenant } from "./seed.ts";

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
