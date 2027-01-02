import { randomBytes, randomUUID } from "node:crypto";
import type { APIRequestContext } from "@playwright/test";
import { startLicenseStub, type LicenseStub } from "./support/license-stub.ts";
import { startFakeOidc, type FakeOidc } from "./support/oidc.ts";
import { startBuiltServer, type RunningServer } from "./support/server.ts";
import { seedSession, seedTenant } from "./support/seed.ts";
import { expect, test } from "./fixtures.ts";
import { E2E_ENV, E2E_INSTANCE_ADMIN_EMAIL } from "./global-setup.ts";

/** A server of its own: a private identity provider is allowed, and it trusts a license stub. */
let server: RunningServer;
let stub: LicenseStub;
let idp: FakeOidc;

function requiredEnv(name: string): string {
  const value = process.env[name];
  if (value === undefined) throw new Error(`${name} is not set`);
  return value;
}

test.beforeAll(async () => {
  stub = await startLicenseStub();
  idp = await startFakeOidc();
  server = await startBuiltServer(
    requiredEnv(E2E_ENV.appUrl),
    requiredEnv(E2E_ENV.authSecret),
    {
      CTXFLOW_VERSION_CHECK: "off",
      CTXFLOW_SIGNUP: "closed",
      CTXFLOW_SSO_PRIVATE_IDP: "on",
      CTXFLOW_INSTANCE_ADMINS: E2E_INSTANCE_ADMIN_EMAIL,
      CTXFLOW_TEST_PUBLIC_KEYS: JSON.stringify([
        { alg: "Ed25519", kid: stub.kid, publicKey: stub.publicKey },
      ]),
      CTXFLOW_HUB_URL: stub.baseUrl,
      CTXFLOW_LICENSE_CACHE_SECONDS: "0",
      CTXFLOW_ENTITLEMENTS_CACHE_SECONDS: "0",
    },
  );
});

test.afterAll(() => {
  server?.process.kill("SIGTERM");
  stub?.process.kill("SIGTERM");
  idp?.close();
});

/** The license is one for the whole instance: the test starts without one, and so do the other specs. */
test.beforeEach(({ admin }) => removeLicense(admin));
test.afterEach(({ admin }) => removeLicense(admin));

async function removeLicense(
  admin: Parameters<typeof seedTenant>[0],
): Promise<void> {
  await admin`delete from licensing.instance_license`;
  await admin`delete from licensing.license_iat_seen`;
  await admin`update licensing.instance set max_seen_now = 0`;
}

async function send(
  request: APIRequestContext,
  method: "POST" | "PUT",
  path: string,
  data: object,
): Promise<void> {
  const response = await request.fetch(`${server.baseUrl}${path}`, {
    method,
    data,
    headers: { origin: server.baseUrl },
  });
  expect(response.ok(), `${path} -> ${response.status()}`).toBe(true);
}

/** Through the API, as the owner of the organization: the license, a verified domain and the connection. */
async function setUpSso(
  request: APIRequestContext,
  domain: string,
): Promise<void> {
  const key = `e2e-sso-signin-${process.pid}-${Date.now()}`;
  await stub.control("/control/license", {
    key,
    plan: "paid",
    features: ["sso"],
  });
  await send(request, "POST", "/api/v1/license/activate", { key });
  await send(request, "POST", "/api/v1/sso/domains", { domain });
  const settings = (await (
    await request.get(`${server.baseUrl}/api/v1/sso`)
  ).json()) as { domains: { domain: string; txtValue: string }[] };
  const added = settings.domains.find((d) => d.domain === domain);
  expect(added, "the added domain").toBeDefined();
  await send(request, "POST", "/api/_test/dns/txt", {
    name: `_ctxflow-verification.${domain}`,
    values: [added?.txtValue],
  });
  await send(request, "POST", `/api/v1/sso/domains/${domain}/verify`, {});
  await send(request, "PUT", "/api/v1/sso/connection", {
    issuer: idp.issuer,
    clientId: idp.clientId,
    clientSecret: idp.clientSecret,
    defaultRole: "member",
    enabled: true,
  });
}

test("a new person signs in with SSO from the login page and lands in the organization", async ({
  page,
  context,
  admin,
}) => {
  const tenant = await seedTenant(admin, "e2e-sso-signin");
  const cookie = await seedSession(
    admin,
    tenant,
    requiredEnv(E2E_ENV.authSecret),
    "owner",
    E2E_INSTANCE_ADMIN_EMAIL,
  );
  const [name = "", value = ""] = cookie.split(/=(.*)/s);
  await context.addCookies([{ name, value, url: server.baseUrl }]);
  const domain = `e2e-${randomBytes(8).toString("hex")}.com`;
  await setUpSso(page.request, domain);
  await context.clearCookies();

  const email = `new-person@${domain}`;
  idp.signInAs({ sub: randomUUID(), email });
  await page.goto(`${server.baseUrl}/login`);
  await page.getByTestId("login-email").fill(email);
  await page.getByTestId("login-sso").click();

  // Through the provider and back, signed in.
  await expect(page.getByTestId("user-menu")).toBeVisible();
  const session = (await (
    await page.request.get(`${server.baseUrl}/api/v1/auth/session`)
  ).json()) as {
    user: { email: string; emailVerified: boolean };
    session: { activeOrganizationId: string | null };
  };
  expect(session.user).toMatchObject({ email, emailVerified: true });
  expect(session.session.activeOrganizationId).toBe(tenant.tenantId);

  const members = await admin<{ role: string }[]>`
    select m.role from member m join "user" u on u.id = m.user_id
    where u.email = ${email} and m.organization_id = ${tenant.tenantId}`;
  expect(members.map((m) => m.role)).toEqual(["member"]);
});
