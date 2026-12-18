import postgres from "postgres";
import { z } from "zod";
import {
  afterAll,
  afterEach,
  beforeAll,
  beforeEach,
  describe,
  expect,
  inject,
  it,
} from "vitest";
import { GRACE_SECONDS } from "../../shared/license";
import { startLicenseStub, type LicenseStub } from "../support/license-stub.ts";
import {
  getRaw,
  sendJson,
  startServer,
  type RunningServer,
} from "./harness.ts";
import { seedSession, seedTenant } from "./seed.ts";
import type {
  LicenseStatusBody as LicenseStatus,
  LicenseAdminStatusBody as LicenseStatusAdmin,
} from "../../app/src/generated/api/types.gen";

const sleep = (ms: number) => new Promise((r) => setTimeout(r, ms));

let admin: postgres.Sql;
let stub: LicenseStub;
let cookie: string;
/** Verified email of the seeded user: the instance admin of every core, unless a test says otherwise. */
let adminEmail: string;
let keySeq = 0;
const servers: RunningServer[] = [];

/** Starts a built core against the stub; `cacheSeconds` is the window of its license cache. */
async function startCore(
  env: Record<string, string> = {},
  cacheSeconds = 0,
): Promise<RunningServer> {
  const core = await startServer({
    CTXFLOW_TEST_PUBLIC_KEYS: JSON.stringify([
      { alg: "Ed25519", kid: stub.kid, publicKey: stub.publicKey },
    ]),
    CTXFLOW_LICENSE_SERVER_URL: stub.baseUrl,
    CTXFLOW_LICENSE_CACHE_SECONDS: String(cacheSeconds),
    CTXFLOW_INSTANCE_ADMINS: adminEmail,
    ...env,
  });
  servers.push(core);
  return core;
}

/** A license of the stub under a key of its own. */
async function newLicense(over: Record<string, unknown> = {}): Promise<string> {
  const key = `key-${process.pid}-${++keySeq}`;
  await stub.control("/control/license", {
    key,
    plan: "plan_a",
    features: ["feature_a"],
    ...over,
  });
  return key;
}

async function status(core: RunningServer): Promise<LicenseStatusAdmin> {
  return (await (
    await getRaw(core, cookie, "/api/v1/license")
  ).json()) as LicenseStatusAdmin;
}

const post = (core: RunningServer, path: string, body: unknown = {}) =>
  sendJson(core, cookie, "POST", path, body);

async function expectFailure(
  res: Response,
  code: number,
  reason: string,
): Promise<void> {
  expect(res.status).toBe(code);
  const body = (await res.json()) as { data?: { reason?: string } };
  expect(body.data?.reason).toBe(reason);
}

/** Polls until `done` holds for the status of `core`. */
async function waitStatus(
  core: RunningServer,
  done: (s: LicenseStatus) => boolean,
  timeoutMs = 20_000,
): Promise<LicenseStatus> {
  const deadline = Date.now() + timeoutMs;
  for (;;) {
    const s = await status(core);
    if (done(s)) return s;
    if (Date.now() > deadline) {
      throw new Error(`status never matched: ${JSON.stringify(s)}`);
    }
    await sleep(250);
  }
}

const callsTo = async (path: string) =>
  (await stub.requests()).filter((r) => r.path === path);

beforeAll(async () => {
  admin = postgres(inject("adminUrl"));
  stub = await startLicenseStub();
  const tenant = await seedTenant(admin, "license-act");
  cookie = await seedSession(admin, tenant);
  const [owner] = await admin<{ email: string }[]>`
    select u.email from "user" u join member m on m.user_id = u.id
    where m.organization_id = ${tenant.tenantId}`;
  adminEmail = owner?.email ?? "";
});

beforeEach(async () => {
  await admin`delete from licensing.instance_license`;
  await admin`delete from licensing.license_iat_seen`;
  await admin`update licensing.instance set max_seen_now = 0, lock_until = null, lock_owner = null,
    last_attempt_at = null, clock_skew_seconds = null`;
  await stub.control("/control/clear-requests");
  await stub.control("/control/clock", { offset_seconds: 0 });
  await stub.control("/control/start").catch(() => undefined);
});

/** Stops every core a test started, so a leftover background sync or env key cannot touch the next test. */
afterEach(async () => {
  const stopped = servers.splice(0).map(
    (core) =>
      new Promise<void>((resolve) => {
        core.process.once("exit", () => resolve());
        core.process.kill("SIGTERM");
      }),
  );
  await Promise.all(stopped);
});

afterAll(async () => {
  stub?.process.kill("SIGTERM");
  await admin.end();
});

/** Seconds since the epoch. */
const now = (): number => Math.floor(Date.now() / 1000);
const DAY = 86_400;

/** Makes the core believe the clock reached `t` (the `max_seen_now` mechanism of the state). */
const clockAt = (t: number) =>
  admin`update licensing.instance set max_seen_now = ${t}`;

describe("license activation and renewal (V2)", () => {
  it("(a) activates from CTXFLOW_LICENSE_KEY at startup", async () => {
    const key = await newLicense();
    const core = await startCore({ CTXFLOW_LICENSE_KEY: key });
    const got = await waitStatus(core, (s) => s.state === "active");
    expect(got).toMatchObject({ plan: "plan_a", features: ["feature_a"] });
    expect(got.lastRenewedAt).not.toBeNull();
    const activations = await callsTo("/v1/activate");
    expect(activations).toHaveLength(1);
    // The body is the closed field list.
    expect([...(activations[0]?.fields ?? [])].sort()).toEqual([
      "domain",
      "instance_id",
      "key",
      "version",
    ]);
  });

  it("(b) activates with a key and with an activation token to the same state", async () => {
    const key = await newLicense();
    const core = await startCore();
    expect((await status(core)).state).toBe("unlicensed");
    expect((await post(core, "/api/v1/license/activate", { key })).status).toBe(
      200,
    );
    const fromKey = await status(core);

    await admin`delete from licensing.instance_license`;
    await admin`delete from licensing.license_iat_seen`;
    expect((await status(core)).state).toBe("unlicensed");
    const { activation_token } = z
      .object({ activation_token: z.string() })
      .parse(await stub.control("/control/activation-token", { key }));
    expect(
      (await post(core, "/api/v1/license/activate", { activation_token }))
        .status,
    ).toBe(200);
    const fromToken = await status(core);

    expect(fromKey.state).toBe("active");
    const same = (s: LicenseStatus) => ({
      state: s.state,
      instanceId: s.instanceId,
      plan: s.plan,
      features: s.features,
    });
    expect(same(fromToken)).toEqual(same(fromKey));
    const calls = await callsTo("/v1/activate");
    expect([...(calls.at(-1)?.fields ?? [])].sort()).toEqual([
      "activation_token",
      "domain",
      "instance_id",
      "version",
    ]);
  });

  it("(c) Renew now brings a plan change without a restart, and flags a skewed clock", async () => {
    const key = await newLicense();
    const core = await startCore();
    await post(core, "/api/v1/license/activate", { key });
    expect((await status(core)).features).toEqual(["feature_a"]);

    await stub.control("/control/license", {
      key,
      plan: "plan_b",
      features: ["feature_a", "feature_b"],
    });
    // The stub waits a second so the new cert has a later iat.
    await sleep(1100);
    const renewed = await post(core, "/api/v1/license/renew");
    expect(renewed.status).toBe(200);
    expect(await status(core)).toMatchObject({
      plan: "plan_b",
      features: ["feature_a", "feature_b"],
      clockSkewWarning: false,
    });

    await stub.control("/control/clock", { offset_seconds: 3600 });
    await sleep(1100);
    await post(core, "/api/v1/license/renew");
    const skewed = await status(core);
    expect(skewed.clockSkewWarning).toBe(true);
    expect(skewed.clockSkewSeconds).toBeGreaterThan(3500);
  });

  it("(d) with the stub down it stays active until exp and in grace until exp + 14 days", async () => {
    const key = await newLicense();
    const core = await startCore();
    await post(core, "/api/v1/license/activate", { key });
    const before = await status(core);
    expect(before.state).toBe("active");
    const exp = before.exp ?? 0;

    await stub.control("/control/stop");
    await expectFailure(
      await post(core, "/api/v1/license/renew"),
      502,
      "unreachable",
    );
    expect(await status(core)).toMatchObject({
      state: "active",
      plan: "plan_a",
    });

    await clockAt(exp + 1);
    expect((await status(core)).state).toBe("grace");
    // In grace, "Renew now" with the stub down fails and keeps the plan and features.
    await expectFailure(
      await post(core, "/api/v1/license/renew"),
      502,
      "unreachable",
    );
    expect(await status(core)).toMatchObject({
      state: "grace",
      plan: "plan_a",
      features: ["feature_a"],
    });
    await clockAt(exp + GRACE_SECONDS - 1);
    expect((await status(core)).state).toBe("grace");
    await clockAt(exp + GRACE_SECONDS);
    const expired = await status(core);
    expect(expired.state).toBe("expired");
    // The failed renewals never deleted the cert.
    const [row] =
      await admin`select count(*)::int as n from licensing.instance_license`;
    expect(row?.n).toBe(1);
    expect(expired.plan).toBe("plan_a");
  });

  it("(e) a lost renew response and a retry do not break the license", async () => {
    const key = await newLicense();
    const core = await startCore();
    await post(core, "/api/v1/license/activate", { key });

    await stub.control("/control/drop-next");
    await expectFailure(
      await post(core, "/api/v1/license/renew"),
      502,
      "unreachable",
    );
    expect((await status(core)).state).toBe("active");

    await sleep(1100);
    expect((await post(core, "/api/v1/license/renew")).status).toBe(200);
    expect((await post(core, "/api/v1/license/renew")).status).toBe(200);
    expect((await status(core)).state).toBe("active");

    const renews = await callsTo("/v1/renew");
    expect(renews).toHaveLength(3);
    // The retry presented the same token as the lost call; the next one the rotated token.
    expect(renews[1]?.token).toBe(renews[0]?.token);
    expect(renews[2]?.token).not.toBe(renews[1]?.token);
  });

  it("(h) only a verified email listed in CTXFLOW_INSTANCE_ADMINS manages the license", async () => {
    const key = await newLicense();

    // The user owns an org, but is not listed: 403, and `canManage` is false.
    const other = await startCore({
      CTXFLOW_INSTANCE_ADMINS: "someone-else@example.test",
    });
    expect(
      (await post(other, "/api/v1/license/activate", { key })).status,
    ).toBe(403);
    // Not an admin: the reduced shape, without the instance id and the other admin fields.
    const reduced = (await (
      await getRaw(other, cookie, "/api/v1/license")
    ).json()) as Record<string, unknown>;
    expect(reduced).toMatchObject({ canManage: false, state: "unlicensed" });
    for (const field of [
      "instanceId",
      "clockSkewSeconds",
      "keyFromEnv",
      "lastRenewedAt",
    ]) {
      expect(reduced).not.toHaveProperty(field);
    }

    // Unset (fail closed): nobody is an instance admin.
    const unset = await startCore({ CTXFLOW_INSTANCE_ADMINS: "" });
    expect(
      (await post(unset, "/api/v1/license/activate", { key })).status,
    ).toBe(403);

    // Listed, with another case and spaces around it: allowed.
    const listed = await startCore({
      CTXFLOW_INSTANCE_ADMINS: ` x@example.test , ${adminEmail.toUpperCase()} `,
    });
    expect((await status(listed)).canManage).toBe(true);
    expect(
      (await post(listed, "/api/v1/license/activate", { key })).status,
    ).toBe(200);
    expect((await status(listed)).state).toBe("active");

    // Listed but not verified: 403.
    await admin`update "user" set email_verified = false where email = ${adminEmail}`;
    try {
      expect((await post(listed, "/api/v1/license/renew")).status).toBe(403);
    } finally {
      await admin`update "user" set email_verified = true where email = ${adminEmail}`;
    }
  });

  it("(g) maps 401, 409 and 410 of the license server to their results", async () => {
    const core = await startCore();
    await expectFailure(
      await post(core, "/api/v1/license/activate", { key: "no-such-key" }),
      400,
      "invalid_credential",
    );

    const full = await newLicense({ max_instances: 1 });
    await stub.control("/control/bind", {
      key: full,
      instance_id: "inst_other",
    });
    await expectFailure(
      await post(core, "/api/v1/license/activate", { key: full }),
      409,
      "max_instances",
    );
    expect((await status(core)).state).toBe("unlicensed");

    const key = await newLicense();
    expect((await post(core, "/api/v1/license/activate", { key })).status).toBe(
      200,
    );
    await stub.control("/control/cancel", { key });
    await expectFailure(
      await post(core, "/api/v1/license/renew"),
      410,
      "license_cancelled",
    );
    // The cert is kept: the state follows exp, not the cancellation.
    const kept = await status(core);
    expect(kept.state).toBe("active");
    await clockAt((kept.exp ?? 0) + 1);
    expect((await status(core)).state).toBe("grace");
    // The instance holds a license: replacing it needs the explicit confirmation.
    await expectFailure(
      await post(core, "/api/v1/license/activate", { key }),
      409,
      "replace_required",
    );
    await expectFailure(
      await post(core, "/api/v1/license/activate", { key, replace: true }),
      410,
      "license_cancelled",
    );
  });

  it("(f) two cores on the same database: one instance, one activation, one renewal per cycle", async () => {
    const key = await newLicense();
    const [a, b] = await Promise.all([
      startCore({ CTXFLOW_LICENSE_KEY: key }, 2),
      startCore({ CTXFLOW_LICENSE_KEY: key }, 2),
    ]);
    const [sa, sb] = await Promise.all([
      waitStatus(a, (s) => s.state === "active"),
      waitStatus(b, (s) => s.state === "active"),
    ]);
    expect(sa.instanceId).toBe(sb.instanceId);
    const [instances] =
      await admin`select count(*)::int as n from licensing.instance`;
    expect(instances?.n).toBe(1);
    const activations = await callsTo("/v1/activate");
    expect(activations).toHaveLength(1);
    expect(activations[0]?.key).toBe(key);

    // A plan change renewed through one node reaches the other inside the cache window.
    await stub.control("/control/license", {
      key,
      features: ["feature_a", "feature_b"],
    });
    await sleep(1100);
    expect((await post(a, "/api/v1/license/renew")).status).toBe(200);
    const seenByB = await waitStatus(
      b,
      (s) => s.features.includes("feature_b"),
      6_000,
    );
    expect(seenByB.state).toBe("active");

    // A renewal falls due: a request on either node starts the renewal, and only one renews.
    expect(await callsTo("/v1/renew")).toHaveLength(1);
    await admin`update licensing.instance_license set last_renewed_at = now() - interval '8 days'`;
    const deadline = Date.now() + 30_000;
    for (;;) {
      // Reading the status on both nodes is what starts the renewal on each.
      await Promise.all([status(a), status(b)]);
      if ((await callsTo("/v1/renew")).length > 1) break;
      if (Date.now() > deadline) {
        throw new Error("the on-demand renewal never ran");
      }
      await sleep(1000);
    }
    await sleep(3000);
    expect(await callsTo("/v1/renew")).toHaveLength(2);
    expect(now() - ((await status(a)).lastRenewedAt ?? 0)).toBeLessThan(DAY);
  }, 150_000);
});
