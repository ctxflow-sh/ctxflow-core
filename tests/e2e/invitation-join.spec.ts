import { startBuiltServer, type RunningServer } from "../support/server.ts";
import { expect, test } from "./fixtures.ts";
import { E2E_ENV, E2E_LEGAL_ENV } from "./global-setup.ts";

const PASSWORD = "an entirely sensible passphrase";

/** A server with password sign-in and no mail transport, on the database of the run. */
let server: RunningServer;

test.beforeAll(() => {
  const appUrl = process.env[E2E_ENV.appUrl];
  const authSecret = process.env[E2E_ENV.authSecret];
  if (appUrl === undefined || authSecret === undefined) {
    throw new Error("the e2e stack is not set up");
  }
  return startBuiltServer(appUrl, authSecret, {
    CTXFLOW_AUTH_METHODS: "password",
    CTXFLOW_MAIL_TRANSPORT: "",
    ...E2E_LEGAL_ENV,
  }).then((started) => {
    server = started;
  });
});

test.afterAll(() => {
  server?.process.kill("SIGTERM");
});

test("without mail, a member copies the invitation link and a new person joins from it", async ({
  page,
  context,
  browser,
  seed,
  admin,
}) => {
  const tenant = await seed.emptyTenant("invitation-join");
  await seed.signIn(context, tenant);
  const invited = `invited-${tenant.tenantId}@example.test`;

  await page.goto(`${server.baseUrl}/members`);
  await page.getByTestId("invite-email").fill(invited);
  await page.getByTestId("invite-submit").click();
  await expect(page.getByTestId("invitation-link")).toContainText(invited);
  const link = await page.getByTestId("invitation-link-url").inputValue();
  expect(link).toMatch(/\/accept-invitation\/[A-Za-z0-9_-]{16,64}$/);
  await expect(page.getByTestId("invitation-copy-link")).toHaveCount(1);

  // A new person, with no session, opens the link.
  const guest = await browser.newContext();
  const guestPage = await guest.newPage();
  await guestPage.goto(link);
  await expect(guestPage.getByTestId("invitation-email")).toHaveValue(invited);
  await expect(guestPage.getByTestId("invitation-email")).toHaveAttribute(
    "aria-readonly",
    "true",
  );
  await guestPage.getByTestId("invitation-name").fill("New Person");
  await guestPage.getByTestId("invitation-password").fill(PASSWORD);
  // The terms are not accepted yet: nothing is sent.
  await guestPage.getByTestId("invitation-create").click();
  await expect(guestPage.getByTestId("invitation-terms-error")).toBeVisible();
  await guestPage.getByTestId("invitation-terms-checkbox").click();
  await guestPage.getByTestId("invitation-create").click();
  await expect(guestPage).toHaveURL(/\/projects/);

  const [row] = await admin<{ role: string }[]>`
    select m.role from member m join "user" u on u.id = m.user_id
    where u.email = ${invited} and m.organization_id = ${tenant.tenantId}`;
  expect(row?.role).toBe("viewer");
  await guest.close();
});

test("an invalid invitation id shows the missing notice", async ({ page }) => {
  await page.goto(`${server.baseUrl}/accept-invitation/${"a".repeat(24)}`);
  await expect(page.getByTestId("invitation-missing")).toBeVisible();
  await expect(page.getByTestId("invitation-create")).toHaveCount(0);
});
