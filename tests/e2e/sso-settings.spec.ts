import { randomBytes } from "node:crypto";
import type { BrowserContext, Page } from "@playwright/test";
import type postgres from "postgres";
import { zGetSsoSettingsResponse } from "../../app/src/generated/api/zod.gen";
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

/** The license is one for the whole instance: each test starts without one, and so do the other specs. */
async function removeLicense(admin: postgres.Sql): Promise<void> {
  await admin`delete from licensing.instance_license`;
  await admin`delete from licensing.license_iat_seen`;
  await admin`update licensing.instance set max_seen_now = 0`;
}
test.beforeEach(({ admin }) => removeLicense(admin));
test.afterEach(({ admin }) => removeLicense(admin));

/** Signs in, on the server of this file, an owner of a new organization who is also the instance admin. */
async function signInOwner(
  admin: postgres.Sql,
  context: BrowserContext,
): Promise<void> {
  const tenant = await seedTenant(admin, "e2e-sso");
  const cookie = await seedSession(
    admin,
    tenant,
    requiredEnv(E2E_ENV.authSecret),
    "owner",
    E2E_INSTANCE_ADMIN_EMAIL,
  );
  const [name = "", value = ""] = cookie.split(/=(.*)/s);
  await context.addCookies([{ name, value, url: server.baseUrl }]);
}

async function post(page: Page, path: string, data: object): Promise<void> {
  const response = await page.request.post(`${server.baseUrl}${path}`, {
    data,
    headers: { origin: server.baseUrl },
  });
  expect(response.ok(), `${path} -> ${response.status()}`).toBe(true);
}

async function activateSso(page: Page): Promise<void> {
  const key = `e2e-sso-${process.pid}-${Date.now()}`;
  await stub.control("/control/license", {
    key,
    plan: "paid",
    features: ["sso"],
  });
  await post(page, "/api/v1/license/activate", { key });
}

async function settings(page: Page) {
  const response = await page.request.get(`${server.baseUrl}/api/v1/sso`);
  return zGetSsoSettingsResponse.parse(await response.json());
}

test("an owner verifies a domain and saves a connection to the identity provider", async ({
  page,
  context,
  admin,
}) => {
  await signInOwner(admin, context);
  await activateSso(page);
  await page.goto(`${server.baseUrl}/organization/sso`);
  await expect(page.getByTestId("sso-page")).toBeVisible();

  // The admin registers the redirect URI at the provider before there is a connection.
  const redirectUri = `${server.baseUrl}/api/auth/sso/callback`;
  await expect(page.getByTestId("sso-redirect-uri-value")).toHaveText(
    redirectUri,
  );
  await expect(page.getByTestId("sso-remove")).toHaveCount(0);

  const domain = `e2e-${randomBytes(8).toString("hex")}.com`;
  await page.getByTestId("sso-domain-input").fill(domain);
  await page.getByTestId("sso-domain-add").click();
  await expect(page.getByTestId(`sso-domain-row-${domain}`)).toContainText(
    "Waiting for DNS record",
  );
  const txtName = page.getByTestId(`sso-txt-name-${domain}-value`);
  await expect(txtName).toHaveText(`_ctxflow-verification.${domain}`);
  const txtValue = await page
    .getByTestId(`sso-txt-value-${domain}-value`)
    .innerText();
  expect(txtValue).toMatch(/^ctxflow-verification=\S+$/);

  await post(page, "/api/_test/dns/txt", {
    name: `_ctxflow-verification.${domain}`,
    values: [txtValue.trim()],
  });
  await page.getByTestId(`sso-domain-verify-${domain}`).click();
  await expect(page.getByTestId(`sso-domain-row-${domain}`)).toContainText(
    "Verified",
  );
  await expect(page.getByTestId(`sso-domain-verify-${domain}`)).toHaveCount(0);

  await page.getByTestId("sso-issuer").fill(idp.issuer);
  await page.getByTestId("sso-client-id").fill("e2e-client");
  await page.getByTestId("sso-client-secret").fill("e2e-client-secret-9Xq4");
  await page.getByTestId("sso-default-role").click();
  await page.getByRole("option", { name: "Viewer" }).click();
  await page.getByTestId("sso-enabled").click();
  await expect(page.getByTestId("sso-enabled")).toBeChecked();
  await page.getByTestId("sso-save").click();
  await expect(page.getByTestId("sso-saved")).toBeVisible();
  await expect(page.getByTestId("sso-error")).toHaveCount(0);

  const stored = await settings(page);
  expect(stored.connection).toMatchObject({
    issuer: idp.issuer,
    clientId: "e2e-client",
    clientSecretLast4: "9Xq4",
    defaultRole: "viewer",
    enabled: true,
  });
  expect(stored.domains).toMatchObject([{ domain, status: "verified" }]);

  // After a reload the stored connection is in the form and the secret is not.
  await page.reload();
  await expect(page.getByTestId("sso-issuer")).toHaveValue(idp.issuer);
  await expect(page.getByTestId("sso-client-id")).toHaveValue("e2e-client");
  await expect(page.getByTestId("sso-client-secret")).toHaveValue("");
  await expect(page.getByTestId("sso-client-secret")).toHaveAttribute(
    "placeholder",
    /9Xq4/,
  );
  await expect(page.getByTestId("sso-remove")).toBeVisible();
});

test("without the feature the page shows the feature gate", async ({
  page,
  context,
  admin,
}) => {
  await signInOwner(admin, context);
  await page.goto(`${server.baseUrl}/organization/sso`);
  await expect(page.getByTestId("sso-page")).toBeVisible();
  await expect(
    page.getByTestId("feature-gate-feature_not_licensed"),
  ).toBeVisible();
  // The owner can manage the license, so the gate offers to.
  await expect(page.getByTestId("feature-gate-cta")).toBeVisible();
  for (const id of ["sso-domain-input", "sso-issuer", "sso-save"]) {
    await expect(page.getByTestId(id)).toHaveCount(0);
  }
});
