import type { BrowserContext, Locator, Page } from "@playwright/test";
import type postgres from "postgres";
import type { OrgRole } from "../../shared/access";
import { startLicenseStub, type LicenseStub } from "./support/license-stub.ts";
import { startBuiltServer, type RunningServer } from "./support/server.ts";
import { seedSession, seedTenant } from "./support/seed.ts";
import { expect, test } from "./fixtures.ts";
import { E2E_ENV, E2E_INSTANCE_ADMIN_EMAIL } from "./global-setup.ts";

const OLD_VERSION = "0.8.0";
const NEW_VERSION = "0.8.1";

/** A server of the old version, with a stub as its hub (never the real one). */
let oldServer: RunningServer;
let stub: LicenseStub;

function requiredEnv(name: string): string {
  const value = process.env[name];
  if (value === undefined) throw new Error("the e2e stack is not set up");
  return value;
}

function startServer(version: string): Promise<RunningServer> {
  return startBuiltServer(
    requiredEnv(E2E_ENV.appUrl),
    requiredEnv(E2E_ENV.authSecret),
    {
      CTXFLOW_INSTANCE_ADMINS: E2E_INSTANCE_ADMIN_EMAIL,
      CTXFLOW_HUB_URL: stub.baseUrl,
      CTXFLOW_TEST_VERSION: version,
    },
  );
}

test.beforeAll(async () => {
  stub = await startLicenseStub();
  oldServer = await startServer(OLD_VERSION);
});

/** Forgets the check; the job counts as just run, so that only the test starts it. */
async function forgetCheck(admin: postgres.Sql): Promise<void> {
  await admin`delete from version_check`;
  await admin`update job_run set started_at = now() where name = 'version:check'`;
}

test.beforeEach(async ({ admin }) => {
  await forgetCheck(admin);
});

/** The database is shared by the whole run: leave no answer behind. */
test.afterEach(async ({ admin }) => {
  await forgetCheck(admin);
});

test.afterAll(() => {
  oldServer?.process.kill("SIGTERM");
  stub?.process.kill("SIGTERM");
});

const notesUrl = (version: string) =>
  `https://example.test/releases/${version}`;
const guideUrl = (version: string) =>
  `https://github.com/ctxflow-sh/ctxflow-core/blob/v${version}/deploy/README.md#upgrade`;

interface Advisory {
  severity: "low" | "medium" | "high" | "critical";
  fixed_in: string;
  advisory_url: string;
}

/** When the release of the hub's answer was published: nine days ago, in seconds since the epoch. */
const PUBLISHED_AT = Math.floor(Date.now() / 1000) - 9 * 24 * 60 * 60;

/** The answer of the hub: `latest` is the last release, `outdated` whether the asking server is behind it. */
function answer(
  latest: string,
  outdated: boolean,
  advisories: Advisory[] = [],
) {
  return {
    latest: {
      version: latest,
      published_at: PUBLISHED_AT,
      notes_url: notesUrl(latest),
    },
    outdated,
    supported: true,
    min_supported: "0.7.0",
    advisories,
  };
}

/** Makes `server` run a check that gets `body`. */
async function check(
  admin: postgres.Sql,
  server: RunningServer,
  body: ReturnType<typeof answer>,
): Promise<void> {
  await stub.control("/control/version-check", { body });
  await admin`update version_check set next_check_at = 'epoch'`;
  const response = await fetch(
    `${server.baseUrl}/api/_test/tasks/version:check`,
    { method: "POST", headers: { Origin: server.baseUrl } },
  );
  expect(response.ok).toBe(true);
  const [row] = await admin<{ latest: string }[]>`
    select answer -> 'latest' ->> 'version' as latest from version_check`;
  expect(row?.latest).toBe(body.latest.version);
}

/** Signs in a member of a new organization on `server`: the instance admin, or a user with a fresh email. */
async function signIn(
  admin: postgres.Sql,
  context: BrowserContext,
  server: RunningServer,
  role: OrgRole,
  email?: string,
): Promise<void> {
  const cookie = await seedSession(
    admin,
    await seedTenant(admin, "e2e-version-check"),
    requiredEnv(E2E_ENV.authSecret),
    role,
    email,
  );
  const [name = "", value = ""] = cookie.split(/=(.*)/s);
  await context.clearCookies();
  await context.addCookies([{ name, value, url: server.baseUrl }]);
}

/** Opens the app and waits until the page has asked for everything it shows. */
async function open(
  page: Page,
  server: RunningServer,
  path = "/",
): Promise<void> {
  await page.goto(`${server.baseUrl}${path}`);
  await expect(page.locator("#main-content")).toBeVisible();
  await page.waitForLoadState("networkidle");
}

/** The links go to `hrefs`, in order, each in a new tab that cannot reach the app. */
async function expectLinks(links: Locator, hrefs: string[]): Promise<void> {
  await expect(links).toHaveCount(hrefs.length);
  for (const [index, href] of hrefs.entries()) {
    const link = links.nth(index);
    await expect(link).toHaveAttribute("href", href);
    await expect(link).toHaveAttribute("target", "_blank");
    await expect(link).toHaveAttribute("rel", "noopener noreferrer");
  }
}

test("an instance admin sees the new version in the bell and archives it for every browser, until the next release", async ({
  page,
  context,
  browser,
  admin,
}) => {
  await check(admin, oldServer, answer(NEW_VERSION, true));
  await signIn(admin, context, oldServer, "owner", E2E_INSTANCE_ADMIN_EMAIL);
  await open(page, oldServer);

  const count = page.getByTestId("notification-bell-count");
  await expect(count).toHaveText("1");
  await expect(page.getByTestId("blocking-banner")).toHaveCount(0);
  await page.getByTestId("notification-bell").click();
  const item = page
    .getByTestId("notification-panel")
    .getByTestId("notification-item-version.outdated");
  await expect(item).toHaveAttribute("data-severity", "info");
  await expectLinks(item.getByTestId("notification-action"), [
    notesUrl(NEW_VERSION),
    guideUrl(NEW_VERSION),
  ]);
  await item.getByTestId("notification-archive").click();
  await expect(item).toHaveCount(0);
  await expect(count).toHaveCount(0);

  // A second browser of the same admin: it shares nothing that the first one kept.
  const second = await browser.newContext();
  try {
    await second.addCookies(await context.cookies());
    const other = await second.newPage();
    await open(other, oldServer, "/notifications");
    const inbox = other.getByTestId("notifications-page");
    const there = inbox.getByTestId("notification-item-version.outdated");
    await expect(other.getByTestId("notification-bell-count")).toHaveCount(0);
    await expect(there).toHaveCount(0);
    await other.getByTestId("notifications-tab-archived").click();
    await expect(there).toBeVisible();
    await expect(there.getByTestId("notification-hidden-until")).toBeVisible();

    // The next release brings it back.
    await check(admin, oldServer, answer("0.8.2", true));
    await open(other, oldServer, "/notifications");
    await expect(other.getByTestId("notification-bell-count")).toHaveText("1");
    await expect(there).toHaveAttribute("data-unread", "true");
    await expectLinks(there.getByTestId("notification-action"), [
      notesUrl("0.8.2"),
      guideUrl("0.8.2"),
    ]);
  } finally {
    await second.close();
  }
});

test("a serious advisory shows in the banner, opens in a new tab and cannot be closed", async ({
  page,
  context,
  admin,
}) => {
  const advisoryUrl = "https://example.test/advisories/first";
  // The advisory page is a third party: the browser gets a stand-in for it.
  await context.route(advisoryUrl, (route) =>
    route.fulfill({ contentType: "text/html", body: "<h1>advisory</h1>" }),
  );
  // The server is also outdated: security is the notification that applies.
  await check(
    admin,
    oldServer,
    answer(NEW_VERSION, true, [
      { severity: "high", fixed_in: NEW_VERSION, advisory_url: advisoryUrl },
    ]),
  );
  await signIn(admin, context, oldServer, "owner", E2E_INSTANCE_ADMIN_EMAIL);
  await open(page, oldServer);

  const banner = page.getByTestId("blocking-banner");
  await expect(banner).toHaveAttribute("data-kind", "version.security");
  const actions = banner.getByTestId("blocking-banner-action");
  await expectLinks(actions, [advisoryUrl, guideUrl(NEW_VERSION)]);

  const opened = context.waitForEvent("page");
  await actions.first().click();
  const tab = await opened;
  await expect(tab).toHaveURL(advisoryUrl);
  await tab.close();
  await expect(banner).toBeVisible();

  await page.getByTestId("notification-bell").click();
  const item = page
    .getByTestId("notification-panel")
    .getByTestId("notification-item-version.security");
  await expect(item.getByTestId("notification-blocking-reason")).toBeVisible();
  await expect(item.getByTestId("notification-archive")).toHaveCount(0);
  await expect(item.getByTestId("notification-delete")).toHaveCount(0);
  await expect(
    page.getByTestId("notification-item-version.outdated"),
  ).toHaveCount(0);

  // Read or not, it is still there after a reload.
  await item.getByTestId("notification-mark-read").click();
  await expect(item).toHaveAttribute("data-unread", "false");
  await open(page, oldServer);
  await expect(banner).toHaveAttribute("data-kind", "version.security");
});

test("a member sees nothing about the version", async ({
  page,
  context,
  admin,
}) => {
  await check(
    admin,
    oldServer,
    answer(NEW_VERSION, true, [
      {
        severity: "high",
        fixed_in: NEW_VERSION,
        advisory_url: "https://example.test/advisories/first",
      },
    ]),
  );
  await signIn(admin, context, oldServer, "member");

  await open(page, oldServer, "/notifications");

  await expect(page.getByTestId("notifications-page")).toBeVisible();
  await expect(page.locator('[data-testid^="notification-item-"]')).toHaveCount(
    0,
  );
  await expect(page.getByTestId("notification-bell-count")).toHaveCount(0);
  await expect(page.getByTestId("blocking-banner")).toHaveCount(0);
});
