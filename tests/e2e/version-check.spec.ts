import type { BrowserContext, Page } from "@playwright/test";
import type postgres from "postgres";
import { zGetVersionCheckResponse } from "../../app/src/generated/api/zod.gen";
import type { OrgRole } from "../../shared/access";
import { startLicenseStub, type LicenseStub } from "./support/license-stub.ts";
import { startBuiltServer, type RunningServer } from "./support/server.ts";
import { seedSession, seedTenant } from "./support/seed.ts";
import { expect, test } from "./fixtures.ts";
import { E2E_ENV, E2E_INSTANCE_ADMIN_EMAIL } from "./global-setup.ts";

const OLD_VERSION = "0.8.0";
const NEW_VERSION = "0.8.1";

/** A server of each version, with a license stub as their license server (never a real one). */
let oldServer: RunningServer;
let newServer: RunningServer;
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
      CTXFLOW_LICENSE_SERVER_URL: stub.baseUrl,
      CTXFLOW_TEST_VERSION: version,
    },
  );
}

test.beforeAll(async () => {
  stub = await startLicenseStub();
  oldServer = await startServer(OLD_VERSION);
  newServer = await startServer(NEW_VERSION);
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
  newServer?.process.kill("SIGTERM");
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

/** The answer of the license server: `latest` is the last release, `outdated` whether the asking server is behind it. */
function answer(
  latest: string,
  outdated: boolean,
  advisories: Advisory[] = [],
) {
  return {
    latest: {
      version: latest,
      published_at: 1_797_950_000,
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
async function open(page: Page, server: RunningServer): Promise<void> {
  await page.goto(`${server.baseUrl}/`);
  await expect(page.locator("#main-content")).toBeVisible();
  await page.waitForLoadState("networkidle");
}

/** The next answer the page gets about the version check. */
function statusRead(page: Page) {
  return page.waitForResponse(
    (response) => new URL(response.url()).pathname === "/api/v1/version-check",
  );
}

/** The root test ids of the three states of the banner. */
const STATES = ["security", "unsupported", "outdated"] as const;

async function expectNoBanner(page: Page): Promise<void> {
  for (const state of STATES) {
    await expect(page.getByTestId(`version-banner-${state}`)).toHaveCount(0);
  }
}

/** A link of the banner goes to `href`, in a new tab that cannot reach the app. */
async function expectLink(
  page: Page,
  testId: string,
  href: string,
): Promise<void> {
  const link = page.getByTestId(testId);
  await expect(link).toBeVisible();
  await expect(link).toHaveAttribute("href", href);
  await expect(link).toHaveAttribute("target", "_blank");
  await expect(link).toHaveAttribute("rel", "noopener noreferrer");
}

test("an instance admin sees that a newer version is out, dismisses it until the next one, and a member sees nothing", async ({
  page,
  context,
  admin,
}) => {
  await check(admin, oldServer, answer(NEW_VERSION, true));
  const banner = page.getByTestId("version-banner-outdated");

  // A regular member: no banner, and the page does not even ask.
  const asked: string[] = [];
  page.on("request", (request) => {
    if (new URL(request.url()).pathname === "/api/v1/version-check") {
      asked.push(request.url());
    }
  });
  await signIn(admin, context, oldServer, "member");
  await open(page, oldServer);
  await expectNoBanner(page);
  expect(asked).toHaveLength(0);

  await signIn(admin, context, oldServer, "owner", E2E_INSTANCE_ADMIN_EMAIL);
  await open(page, oldServer);
  await expect(banner).toBeVisible();
  await expectLink(page, "version-banner-notes", notesUrl(NEW_VERSION));
  await expectLink(page, "version-banner-guide", guideUrl(NEW_VERSION));
  await expect(page.getByTestId("version-banner-advisory")).toHaveCount(0);

  await page.getByTestId("version-banner-dismiss").click();
  await expect(banner).toHaveCount(0);
  await expect(page.locator("#main-content")).toBeFocused();
  const reread = statusRead(page);
  await page.reload();
  await reread;
  await page.waitForLoadState("networkidle");
  await expect(page.locator("#main-content")).toBeVisible();
  await expectNoBanner(page);

  // A newer version brings it back.
  await check(admin, oldServer, answer("0.8.2", true));
  await open(page, oldServer);
  await expect(banner).toBeVisible();
  await expectLink(page, "version-banner-notes", notesUrl("0.8.2"));
  await expectLink(page, "version-banner-guide", guideUrl("0.8.2"));
});

test("on the latest version there is no banner", async ({
  page,
  context,
  admin,
}) => {
  await check(admin, newServer, answer(NEW_VERSION, false));
  await signIn(admin, context, newServer, "owner", E2E_INSTANCE_ADMIN_EMAIL);
  const status = statusRead(page);

  await open(page, newServer);

  // The page got the answer and had nothing to say.
  expect(
    zGetVersionCheckResponse.parse(await (await status).json()),
  ).toMatchObject({
    currentVersion: NEW_VERSION,
    latest: { version: NEW_VERSION },
    outdated: false,
  });
  await expectNoBanner(page);
});

test("a security advisory shows the security banner, which cannot be dismissed", async ({
  page,
  context,
  admin,
}) => {
  const advisoryUrl = "https://example.test/advisories/first";
  // The server is also outdated: security is the state that applies.
  await check(
    admin,
    oldServer,
    answer(NEW_VERSION, true, [
      { severity: "high", fixed_in: NEW_VERSION, advisory_url: advisoryUrl },
    ]),
  );
  await signIn(admin, context, oldServer, "owner", E2E_INSTANCE_ADMIN_EMAIL);

  await open(page, oldServer);

  await expect(page.getByTestId("version-banner-security")).toBeVisible();
  await expectLink(page, "version-banner-advisory", advisoryUrl);
  await expectLink(page, "version-banner-guide", guideUrl(NEW_VERSION));
  await expect(page.getByTestId("version-banner-notes")).toHaveCount(0);
  await expect(page.getByTestId("version-banner-dismiss")).toHaveCount(0);
  await expect(page.getByTestId("version-banner-outdated")).toHaveCount(0);
  await expect(page.getByTestId("version-banner-unsupported")).toHaveCount(0);
});
