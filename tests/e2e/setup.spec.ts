import { startBuiltServer, type RunningServer } from "../support/server.ts";
import { expect, test } from "./fixtures.ts";
import { E2E_ENV, E2E_LEGAL_ENV } from "./global-setup.ts";

const PASSWORD = "an entirely sensible passphrase";
const LISTED = "setup-e2e-admin@example.test";
const OTHER_LISTED = "setup-e2e-second@example.test";

/** A server on a database with no user, with password sign-in and two listed instance admins. */
let server: RunningServer;

test.beforeAll(async () => {
  const appUrl = process.env[E2E_ENV.emptyAppUrl];
  const authSecret = process.env[E2E_ENV.authSecret];
  if (appUrl === undefined || authSecret === undefined) {
    throw new Error("the e2e stack is not set up");
  }
  server = await startBuiltServer(appUrl, authSecret, {
    CTXFLOW_AUTH_METHODS: "password",
    CTXFLOW_MAIL_TRANSPORT: "",
    CTXFLOW_INSTANCE_ADMINS: `${LISTED}, ${OTHER_LISTED}`,
    ...E2E_LEGAL_ENV,
  });
});

test.afterAll(() => {
  server?.process.kill("SIGTERM");
});

test("setup: an empty instance sends the login to the setup page, which creates the first administrator once", async ({
  page,
}) => {
  await page.goto(`${server.baseUrl}/login`);
  await expect(page).toHaveURL(/\/setup$/);
  await expect(page.getByTestId("setup-form")).toBeVisible();
  await expect(page.getByTestId("setup-terms-checkbox")).toBeEnabled();
  await page.getByTestId("setup-terms-checkbox").click();

  // Inline errors: nothing is sent.
  await page.getByTestId("setup-submit").click();
  await expect(page.getByTestId("setup-name-error")).toBeVisible();
  await page.getByTestId("setup-name").fill("First Admin");
  await page.getByTestId("setup-email").fill("not-an-email");
  await page.getByTestId("setup-submit").click();
  await expect(page.getByTestId("setup-email-error")).toBeVisible();

  // An email that the server does not list: the banner, the email kept and focused.
  const email = page.getByTestId("setup-email");
  await email.fill("stranger@example.test");
  await page.getByTestId("setup-password").fill("short");
  await page.getByTestId("setup-submit").click();
  await expect(page.getByTestId("setup-password-error")).toBeVisible();
  await page.getByTestId("setup-password").fill(PASSWORD);
  await page.getByTestId("setup-submit").click();
  await expect(page.getByTestId("setup-error")).toHaveAttribute(
    "data-error-code",
    "not_instance_admin",
  );
  await expect(email).toHaveValue("stranger@example.test");
  await expect(email).toBeFocused();
  await expect(page.getByTestId("setup-submit")).toBeEnabled();

  // A listed email (any of them) creates the administrator and lands on onboarding.
  await email.fill(OTHER_LISTED);
  await page.getByTestId("setup-submit").click();
  await expect(page).toHaveURL(/\/onboarding/);

  // Set up: signed out, the setup page is the login.
  await page.context().clearCookies();
  await page.goto(`${server.baseUrl}/setup`);
  await expect(page).toHaveURL(/\/login$/);
  await expect(page.getByTestId("login-form")).toBeVisible();
});
