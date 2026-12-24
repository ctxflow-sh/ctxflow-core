import { startLicenseStub, type LicenseStub } from "./support/license-stub.ts";
import { startBuiltServer, type RunningServer } from "./support/server.ts";
import { seedSession, seedTenant, type Tenant } from "./support/seed.ts";
import { expect, test } from "./fixtures.ts";
import { E2E_ENV, E2E_INSTANCE_ADMIN_EMAIL } from "./global-setup.ts";

const QUOTA = 10;

/** A server of its own with a small span quota and a hard cap equal to it, and a license stub it trusts. */
let server: RunningServer;
let stub: LicenseStub;

test.beforeAll(async () => {
  const appUrl = process.env[E2E_ENV.appUrl];
  const authSecret = process.env[E2E_ENV.authSecret];
  if (appUrl === undefined || authSecret === undefined) {
    throw new Error("the e2e stack is not set up");
  }
  stub = await startLicenseStub();
  server = await startBuiltServer(appUrl, authSecret, {
    CTXFLOW_INSTANCE_ADMINS: E2E_INSTANCE_ADMIN_EMAIL,
    CTXFLOW_TEST_PUBLIC_KEYS: JSON.stringify([
      { alg: "Ed25519", kid: stub.kid, publicKey: stub.publicKey },
    ]),
    CTXFLOW_LICENSE_SERVER_URL: stub.baseUrl,
    CTXFLOW_LICENSE_CACHE_SECONDS: "0",
    CTXFLOW_LIMITS_SPANS_PER_MONTH: String(QUOTA),
    CTXFLOW_LIMITS_SPANS_HARD_CAP_FACTOR: "1",
  });
});

test.afterAll(() => {
  server?.process.kill("SIGTERM");
  stub?.process.kill("SIGTERM");
});

/** Puts `spans` in the usage counter of the current UTC month of `tenant`. */
async function setSpans(
  admin: import("postgres").Sql,
  tenant: Tenant,
  spans: number,
): Promise<void> {
  await admin`insert into usage_counter (tenant_id, project_id, environment_id, month, spans)
    values (${tenant.tenantId}, ${tenant.projectId}, ${tenant.environmentId},
            date_trunc('month', now() at time zone 'utc')::date, ${spans})`;
}

/** Signs in an owner of `tenant` on the server of this file. */
async function signIn(
  admin: import("postgres").Sql,
  context: import("@playwright/test").BrowserContext,
  tenant: Tenant,
): Promise<void> {
  const secret = process.env[E2E_ENV.authSecret];
  if (secret === undefined) throw new Error("the e2e stack is not set up");
  const cookie = await seedSession(
    admin,
    tenant,
    secret,
    "owner",
    E2E_INSTANCE_ADMIN_EMAIL,
  );
  const [name = "", value = ""] = cookie.split(/=(.*)/s);
  await context.addCookies([{ name, value, url: server.baseUrl }]);
}

test("metered notice vs cap banner: a Free org at the cap sees the cap banner, a metered org over its quota sees the overage notification", async ({
  page,
  context,
  admin,
}) => {
  // (a) Free org, spans at the hard cap.
  const free = await seedTenant(admin, "e2e-usage-free");
  await setSpans(admin, free, QUOTA);
  await signIn(admin, context, free);

  await page.goto(`${server.baseUrl}/`);
  // "/" redirects to the environment; the panel closes on a route change, so wait for it.
  await expect(page).toHaveURL(/\/environments\//);
  const banner = page.getByTestId("blocking-banner");
  await expect(banner).toHaveAttribute("data-kind", "quota.cap");
  await page.getByTestId("notification-bell").click();
  await expect(page.getByTestId("notification-item-quota.cap")).toBeVisible();
  await expect(page.getByTestId("notification-item-quota.overage")).toHaveCount(
    0,
  );
  await page.goto(`${server.baseUrl}/license`);
  await expect(page.getByTestId("org-plan-usage-capped")).toBeVisible();
  await expect(page.getByTestId("org-plan-overage")).toHaveCount(0);

  // (b) Metered org over its quota.
  await context.clearCookies();
  const metered = await seedTenant(admin, "e2e-usage-metered");
  const [instance] = await admin<
    { id: string }[]
  >`select id from licensing.instance`;
  if (instance === undefined) throw new Error("no licensing instance");
  await stub.control("/control/org-license", {
    org_id: metered.tenantId,
    instance_id: instance.id,
    features: ["spans_metered"],
    limits: { "spans.per_month": QUOTA },
  });
  await stub.control("/control/push-org-cert", {
    org_id: metered.tenantId,
    core_url: server.baseUrl,
  });
  await setSpans(admin, metered, 15);
  await signIn(admin, context, metered);

  await page.goto(`${server.baseUrl}/`);
  // "/" redirects to the environment; the panel closes on a route change, so wait for it.
  await expect(page).toHaveURL(/\/environments\//);
  await page.getByTestId("notification-bell").click();
  const overage = page.getByTestId("notification-item-quota.overage");
  await expect(overage).toBeVisible();
  await expect(page.getByTestId("notification-item-quota.cap")).toHaveCount(0);
  await expect(banner).toHaveCount(0);

  // "View plan" leads to the plan page.
  await overage.getByTestId("notification-action").click();
  await expect(page).toHaveURL(/\/license$/);
  await expect(page.getByTestId("org-plan-overage")).toBeVisible();
  await expect(page.getByTestId("org-plan-usage-capped")).toHaveCount(0);

  // Archiving the overage notification takes it out of the inbox, also after a reload.
  await page.goto(`${server.baseUrl}/`);
  // "/" redirects to the environment; the panel closes on a route change, so wait for it.
  await expect(page).toHaveURL(/\/environments\//);
  await page.getByTestId("notification-bell").click();
  await overage.getByTestId("notification-archive").click();
  await expect(overage).toHaveCount(0);
  await page.reload();
  await page.getByTestId("notification-bell").click();
  await expect(page.getByTestId("notifications-empty")).toBeVisible();
  await expect(overage).toHaveCount(0);
});
