import { randomUUID } from "node:crypto";
import type { BrowserContext, Locator, Page } from "@playwright/test";
import type postgres from "postgres";
import { startLicenseStub, type LicenseStub } from "./support/license-stub.ts";
import { startBuiltServer, type RunningServer } from "./support/server.ts";
import { seedUsage } from "./support/seed.ts";
import { expect, test, type Seeder } from "./fixtures.ts";
import { E2E_ENV, E2E_INSTANCE_ADMIN_EMAIL } from "./global-setup.ts";

const QUOTA = 10;
/** 80 percent of the quota: where the warning starts. */
const WARN_AT = 8;

/** A server of its own with a small span quota (the hard cap equal to it), and a license stub it trusts. */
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
    CTXFLOW_LIMITS_SPANS_PER_MONTH: String(QUOTA),
    CTXFLOW_LIMITS_SPANS_HARD_CAP_FACTOR: "1",
    CTXFLOW_INSTANCE_ADMINS: E2E_INSTANCE_ADMIN_EMAIL,
    CTXFLOW_TEST_PUBLIC_KEYS: JSON.stringify([
      { alg: "Ed25519", kid: stub.kid, publicKey: stub.publicKey },
    ]),
    CTXFLOW_HUB_URL: stub.baseUrl,
    CTXFLOW_LICENSE_CACHE_SECONDS: "0",
  });
});

test.afterAll(() => {
  server?.process.kill("SIGTERM");
  stub?.process.kill("SIGTERM");
});

/** The license is one for the whole instance: the other specs start without one. */
test.afterEach(async ({ admin }) => {
  await admin`delete from licensing.instance_license`;
  await admin`delete from licensing.license_iat_seen`;
  await admin`update licensing.instance set max_seen_now = 0`;
});

/** Activates, as the signed-in instance administrator, a license that the stub issued 60 days ago for 30. */
async function activateExpiredLicense(page: Page): Promise<void> {
  const key = `e2e-notifications-${process.pid}-${Date.now()}`;
  await stub.control("/control/license", { key, plan: "paid", features: [] });
  await stub.control("/control/clock", { offset_seconds: -60 * 86_400 });
  const activated = await page.request.post(
    `${server.baseUrl}/api/v1/license/activate`,
    { data: { key }, headers: { origin: server.baseUrl } },
  );
  expect(activated.status()).toBe(200);
  const status = await page.request.get(`${server.baseUrl}/api/v1/license`);
  expect(await status.json()).toMatchObject({ state: "expired" });
}

/** The first link of the mail to `email` with `subject` that the log mail transport of the server wrote. */
async function mailedLink(email: string, subject: string): Promise<string> {
  const link = (): string =>
    server
      .output()
      .split("\n")
      .find((line) => line.includes(`mail: to ${email}: ${subject}`))
      ?.match(/http:\/\/[^\s"\\]+/)?.[0] ?? "";
  await expect.poll(link).not.toBe("");
  return link();
}

/** Signs in the owner of a new organization whose month is at the warning of the quota. */
async function signInWarned(
  seed: Seeder,
  admin: postgres.Sql,
  context: BrowserContext,
): Promise<void> {
  const tenant = await seed.emptyTenant("e2e-notifications");
  await seedUsage(admin, tenant, WARN_AT);
  await seed.signIn(context, tenant);
}

test("the bell counts the quota warning; it is marked read in the panel and archived on the page", async ({
  page,
  context,
  seed,
  admin,
}) => {
  await signInWarned(seed, admin, context);
  await page.goto(`${server.baseUrl}/`);
  // "/" redirects to the environment, and a change of page closes the panel.
  await expect(page).toHaveURL(/\/environments\//);

  const count = page.getByTestId("notification-bell-count");
  await expect(count).toHaveText("1");
  await expect(page.getByTestId("notification-bell-critical")).toHaveCount(0);
  await expect(page.getByTestId("blocking-banner")).toHaveCount(0);

  await page.getByTestId("notification-bell").click();
  const panel = page.getByTestId("notification-panel");
  const inPanel = panel.getByTestId("notification-item-quota.warn");
  await expect(inPanel).toHaveAttribute("data-unread", "true");
  await expect(inPanel).toHaveAttribute("data-severity", "info");
  await inPanel.getByTestId("notification-mark-read").click();
  await expect(inPanel).toHaveAttribute("data-unread", "false");
  await expect(count).toHaveCount(0);

  await panel.getByTestId("notifications-view-all").click();
  await expect(page).toHaveURL(/\/notifications$/);
  const inbox = page.getByTestId("notifications-page");
  const onPage = inbox.getByTestId("notification-item-quota.warn");
  await expect(onPage).toHaveAttribute("data-unread", "false");
  await onPage.getByTestId("notification-archive").click();
  await expect(onPage).toHaveCount(0);

  await page.getByTestId("notifications-tab-archived").click();
  await expect(onPage).toBeVisible();
  await expect(onPage.getByTestId("notification-unarchive")).toBeVisible();

  // The state is the server's: it survives a reload.
  await page.reload();
  await expect(inbox).toBeVisible();
  await expect(onPage).toHaveCount(0);
  await expect(count).toHaveCount(0);
  await page.getByTestId("notifications-tab-archived").click();
  await expect(onPage).toBeVisible();
});

test("a member over the quota follows the notification action to a plan page with the usage and who can change it", async ({
  page,
  context,
  seed,
  admin,
}) => {
  const tenant = await seed.emptyTenant("e2e-notifications-member");
  await seedUsage(admin, tenant, QUOTA + 1);
  await seed.signIn(context, tenant, undefined, "member");
  await page.goto(`${server.baseUrl}/`);
  // "/" redirects to the environment.
  await expect(page).toHaveURL(/\/environments\//);

  await page.getByTestId("notification-bell").click();
  await page
    .getByTestId("notification-panel")
    .getByTestId("notification-item-quota.cap")
    .getByTestId("notification-action")
    .click();

  await expect(page).toHaveURL(/\/license$/);
  await expect(page.getByTestId("org-usage")).toBeVisible();
  await expect(page.getByTestId("license-ask-admin")).toBeVisible();
  // The parts of the instance: activation, its license and the plan actions.
  for (const testId of [
    "license-key",
    "license-activate",
    "license-state",
    "license-unlicensed",
    "license-active",
    "license-plan",
    "license-buy",
    "license-manage",
  ]) {
    await expect(page.getByTestId(testId)).toHaveCount(0);
  }
});

test("a deleted notification comes back with Undo", async ({
  page,
  context,
  seed,
  admin,
}) => {
  await signInWarned(seed, admin, context);
  await page.goto(`${server.baseUrl}/notifications`);
  const item = page
    .getByTestId("notifications-page")
    .getByTestId("notification-item-quota.warn");
  const count = page.getByTestId("notification-bell-count");

  await item.getByTestId("notification-delete").click();
  await expect(item).toHaveCount(0);
  await expect(count).toHaveCount(0);

  await page.getByTestId("notification-undo").click();
  await expect(item).toBeVisible();
  await expect(item).toHaveAttribute("data-unread", "true");
  await expect(count).toHaveText("1");

  // The server brought it back: it survives a reload.
  await page.reload();
  await expect(item).toBeVisible();
});

/** The test ids of the three items of `openThreeItems`, in the order of the list, and of an Undo button. */
const UNVERIFIED = "notification-item-email.unverified";
const WARNING = "notification-item-quota.warn";
const EVENT = "notification-item-ledger.verify_failed";
const UNDO = "notification-undo";

/**
 * Opens /notifications for the owner of a new organization with three notifications of three kinds, so that each item
 * has a test id of its own: two conditions, then an event. `order` reads the test ids of the items and Undo buttons of
 * the list, in the order of the page.
 */
async function openThreeItems(
  page: Page,
  context: BrowserContext,
  seed: Seeder,
  admin: postgres.Sql,
): Promise<{ inbox: Locator; order: () => Promise<(string | null)[]> }> {
  const email = `e2e-three-items-${randomUUID()}@example.test`;
  const tenant = await seed.emptyTenant("e2e-notifications-undo");
  await seedUsage(admin, tenant, WARN_AT);
  await seed.signIn(context, tenant, email);
  await admin`update "user" set email_verified = false where email = ${email}`;
  // By SQL: a stored event otherwise needs a tampered ledger.
  await admin`insert into notification (id, tenant_id, user_id, kind, severity, dedup_key, title, created_at, last_at, expires_at)
    select ${randomUUID()}, ${tenant.tenantId}, id, 'ledger.verify_failed', 'critical', '', 'e2e', now(), now(), now() + interval '30 days'
    from "user" where email = ${email}`;
  await page.goto(`${server.baseUrl}/notifications`);

  const inbox = page.getByTestId("notifications-page");
  const rows = inbox.locator(
    `[data-testid^="notification-item-"], [data-testid="${UNDO}"]`,
  );
  const order = () =>
    rows.evaluateAll((elements) =>
      elements.map((element) => element.getAttribute("data-testid")),
    );
  await expect.poll(order).toEqual([UNVERIFIED, WARNING, EVENT]);
  return { inbox, order };
}

test("two deletes in a row keep each Undo in the place of its item", async ({
  page,
  context,
  seed,
  admin,
}) => {
  const { inbox, order } = await openThreeItems(page, context, seed, admin);

  await inbox.getByTestId(WARNING).getByTestId("notification-delete").click();
  await expect.poll(order).toEqual([UNVERIFIED, UNDO, EVENT]);
  await inbox
    .getByTestId(UNVERIFIED)
    .getByTestId("notification-delete")
    .click();
  await expect.poll(order).toEqual([UNDO, UNDO, EVENT]);

  // The older notice first: it brings back its own item, not the last one deleted.
  await inbox.getByTestId(UNDO).nth(1).click();
  await expect.poll(order).toEqual([UNDO, WARNING, EVENT]);
  await inbox.getByTestId(UNDO).click();
  await expect.poll(order).toEqual([UNVERIFIED, WARNING, EVENT]);
});

test("an archived condition comes back with Undo, and in the Archived tab says until when it stays there", async ({
  page,
  context,
  seed,
  admin,
}) => {
  const { inbox, order } = await openThreeItems(page, context, seed, admin);
  const warning = inbox.getByTestId(WARNING);
  const count = page.getByTestId("notification-bell-count");

  await warning.getByTestId("notification-archive").click();
  await expect.poll(order).toEqual([UNVERIFIED, UNDO, EVENT]);
  await expect(count).toHaveText("2");
  await inbox.getByTestId(UNDO).click();
  await expect.poll(order).toEqual([UNVERIFIED, WARNING, EVENT]);
  await expect(warning).toHaveAttribute("data-unread", "true");
  await expect(count).toHaveText("3");

  await warning.getByTestId("notification-archive").click();
  await expect(count).toHaveText("2");
  // A reload drops the pending Undo, so that the Archived tab holds the item alone.
  await page.reload();
  await page.getByTestId("notifications-tab-archived").click();
  await expect(warning).toBeVisible();
  await expect(warning.getByTestId("notification-hidden-until")).toBeVisible();
});

test("a pending Undo survives a change of tab", async ({
  page,
  context,
  seed,
  admin,
}) => {
  const { inbox, order } = await openThreeItems(page, context, seed, admin);

  await inbox.getByTestId(WARNING).getByTestId("notification-delete").click();
  await expect.poll(order).toEqual([UNVERIFIED, UNDO, EVENT]);

  await page.getByTestId("notifications-tab-archived").click();
  await expect(inbox.getByTestId(EVENT)).toHaveCount(0);
  await page.getByTestId("notifications-tab-inbox").click();
  await expect.poll(order).toEqual([UNVERIFIED, UNDO, EVENT]);

  await inbox.getByTestId(UNDO).click();
  await expect.poll(order).toEqual([UNVERIFIED, WARNING, EVENT]);
});

test("the open page shows what changed outside it once the window has the focus again", async ({
  page,
  context,
  seed,
  admin,
}) => {
  const tenant = await seed.emptyTenant("e2e-notifications-focus");
  await seedUsage(admin, tenant, WARN_AT);
  await seed.signIn(context, tenant);
  await page.goto(`${server.baseUrl}/notifications`);
  const inbox = page.getByTestId("notifications-page");
  const warning = inbox.getByTestId("notification-item-quota.warn");
  await expect(warning).toBeVisible();
  await expect(page.getByTestId("notification-bell-count")).toHaveText("1");

  // The month reaches the hard cap: another notification takes the place of the warning.
  await admin`update usage_counter set spans = ${QUOTA} where tenant_id = ${tenant.tenantId}`;
  await page.evaluate(() => {
    window.dispatchEvent(new Event("blur"));
    document.dispatchEvent(new Event("visibilitychange"));
    window.dispatchEvent(new Event("focus"));
  });

  // The bell has read the summary again; the list must agree with it, with no reload.
  await expect(page.getByTestId("notification-bell-critical")).toBeVisible();
  await expect(inbox.getByTestId("notification-item-quota.cap")).toBeVisible();
  await expect(warning).toHaveCount(0);
  await expect(page.getByTestId("notification-bell-count")).toHaveText("1");
});

test("a blocking notification says why it stays and offers no archive or delete", async ({
  page,
  context,
  seed,
  admin,
}) => {
  const tenant = await seed.emptyTenant("e2e-notifications-cap");
  await seedUsage(admin, tenant, QUOTA);
  await seed.signIn(context, tenant);
  await page.goto(`${server.baseUrl}/notifications`);

  const item = page
    .getByTestId("notifications-page")
    .getByTestId("notification-item-quota.cap");
  await expect(item.getByTestId("notification-blocking-reason")).toBeVisible();
  await expect(item.getByTestId("notification-archive")).toHaveCount(0);
  await expect(item.getByTestId("notification-delete")).toHaveCount(0);
});

test("an unverified email is notified with Resend, and the notification goes once the link verifies it", async ({
  page,
  context,
  seed,
  admin,
}) => {
  const email = `e2e-unverified-${Date.now()}@example.test`;
  await seed.signIn(
    context,
    await seed.emptyTenant("e2e-notifications-email"),
    email,
  );
  await admin`update "user" set email_verified = false where email = ${email}`;
  await page.goto(`${server.baseUrl}/`);
  await expect(page).toHaveURL(/\/environments\//);
  await expect(page.getByTestId("notification-bell-count")).toHaveText("1");
  await expect(page.getByTestId("verify-banner")).toHaveCount(0);

  await page.getByTestId("notification-bell").click();
  const item = page.getByTestId("notification-item-email.unverified");
  await item.getByTestId("notification-resend").click();
  await page.goto(await mailedLink(email, "Confirm your email for ctxflow"));

  await expect(page).toHaveURL(/\/environments\//);
  await page.getByTestId("notification-bell").click();
  await expect(page.getByTestId("notification-panel")).toBeVisible();
  await expect(item).toHaveCount(0);
  await expect(page.getByTestId("notification-bell-count")).toHaveCount(0);
});

test.describe("on a 375 px screen", () => {
  const viewport = { width: 375, height: 812 };
  test.use({ viewport });

  test("an expired license and the quota at the hard cap give one banner, the license first, with +1 more", async ({
    page,
    context,
    seed,
    admin,
  }) => {
    const tenant = await seed.emptyTenant("e2e-notifications-blocking");
    await seedUsage(admin, tenant, QUOTA);
    await seed.signIn(context, tenant, E2E_INSTANCE_ADMIN_EMAIL);
    await activateExpiredLicense(page);
    await page.goto(`${server.baseUrl}/`);
    // "/" redirects to the environment.
    await expect(page).toHaveURL(/\/environments\//);

    const banner = page.getByTestId("blocking-banner");
    await expect(banner).toHaveCount(1);
    await expect(banner).toBeInViewport();
    await expect(banner).toHaveAttribute("data-kind", "license.expired");
    await expect(page.getByTestId("blocking-banner-more")).toHaveText(
      "+1 more",
    );
    await expect(page.locator('[data-testid^="license-banner-"]')).toHaveCount(
      0,
    );
    await expect(page.getByTestId("rebuild-banner")).toHaveCount(0);

    await page.getByTestId("blocking-banner-more").click();
    await expect(page).toHaveURL(/\/notifications$/);
    const inbox = page.getByTestId("notifications-page");
    for (const kind of ["license.expired", "quota.cap"]) {
      const item = inbox.getByTestId(`notification-item-${kind}`);
      await expect(item).toBeVisible();
      await expect(item.getByTestId("notification-archive")).toHaveCount(0);
      await expect(item.getByTestId("notification-delete")).toHaveCount(0);
    }
  });

  test("the bell is visible and opens a full-screen panel", async ({
    page,
    context,
    seed,
    admin,
  }) => {
    await signInWarned(seed, admin, context);
    await page.goto(`${server.baseUrl}/`);
    // "/" redirects to the environment, and a change of page closes the panel.
    await expect(page).toHaveURL(/\/environments\//);

    const bell = page.getByTestId("notification-bell");
    await expect(bell).toBeInViewport();
    await expect(page.getByTestId("notification-bell-count")).toHaveText("1");
    await bell.click();

    const panel = page.getByTestId("notification-panel");
    await expect(
      panel.getByTestId("notification-item-quota.warn"),
    ).toBeVisible();
    // Polled: the sheet may slide in.
    await expect
      .poll(() => panel.boundingBox())
      .toEqual({ x: 0, y: 0, ...viewport });
  });
});
