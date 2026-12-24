import type { BrowserContext } from "@playwright/test";
import type postgres from "postgres";
import { startBuiltServer, type RunningServer } from "./support/server.ts";
import { seedUsage } from "./support/seed.ts";
import { expect, test, type Seeder } from "./fixtures.ts";
import { E2E_ENV } from "./global-setup.ts";

const QUOTA = 10;
/** 80 percent of the quota: where the warning starts. */
const WARN_AT = 8;

/** A server of its own with a small span quota. */
let server: RunningServer;

test.beforeAll(async () => {
  const appUrl = process.env[E2E_ENV.appUrl];
  const authSecret = process.env[E2E_ENV.authSecret];
  if (appUrl === undefined || authSecret === undefined) {
    throw new Error("the e2e stack is not set up");
  }
  server = await startBuiltServer(appUrl, authSecret, {
    CTXFLOW_LIMITS_SPANS_PER_MONTH: String(QUOTA),
  });
});

test.afterAll(() => {
  server?.process.kill("SIGTERM");
});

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

test.describe("on a 375 px screen", () => {
  const viewport = { width: 375, height: 812 };
  test.use({ viewport });

  test("the bell is visible and opens a full-screen panel", async ({
    page,
    context,
    seed,
    admin,
  }) => {
    await signInWarned(seed, admin, context);
    await page.goto(`${server.baseUrl}/`);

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
