import type { Page } from "@playwright/test";
import { startBuiltServer, type RunningServer } from "./support/server.ts";
import { expect, test } from "./fixtures.ts";
import { E2E_ENV, E2E_LEGAL_ENV } from "./global-setup.ts";

/** A server with email-link sign-in, sign-up open and terms, on the database of the run. */
let server: RunningServer;

test.beforeAll(async () => {
  const appUrl = process.env[E2E_ENV.appUrl];
  const authSecret = process.env[E2E_ENV.authSecret];
  if (appUrl === undefined || authSecret === undefined) {
    throw new Error("the e2e stack is not set up");
  }
  server = await startBuiltServer(appUrl, authSecret, {
    CTXFLOW_AUTH_METHODS: "magic-link",
    CTXFLOW_SIGNUP: "open",
    ...E2E_LEGAL_ENV,
  });
});

test.afterAll(() => {
  server?.process.kill("SIGTERM");
});

/** Waits until the terms checkbox of /register is on screen and enabled, so the app is mounted and its `onMounted` hooks (the stored-version check) have run. */
async function hydrated(page: Page): Promise<void> {
  await expect(page.getByTestId("register-terms-checkbox")).toBeEnabled();
}

test("login: asks for no terms and sends the sign-in intent", async ({
  page,
}) => {
  const bodies: string[] = [];
  page.on("request", (request) => {
    if (
      request.method() === "POST" &&
      request.url().includes("/api/v1/auth/sign-in/magic-link")
    )
      bodies.push(request.postData() ?? "");
  });
  await page.goto(`${server.baseUrl}/login`);
  await expect(page.getByTestId("login-email")).toBeEnabled();
  await expect(page.getByTestId("login-terms-checkbox")).toHaveCount(0);
  await expect(page.getByTestId("login-terms-error")).toHaveCount(0);
  await expect(page.getByTestId("login-to-register")).toBeVisible();

  // An invalid email plus Enter shows the inline error and sends nothing.
  const email = page.getByTestId("login-email");
  await email.fill("not-an-email");
  await email.press("Enter");
  await expect(page.getByTestId("login-email-error")).toBeVisible();
  await expect(email).toBeFocused();
  await page.waitForTimeout(500);
  expect(bodies).toHaveLength(0);

  // No terms in the way: the email alone sends the request, with the sign-in intent.
  await email.fill("terms-login-e2e@example.com");
  await page.getByTestId("login-magic-link-submit").click();
  await expect(page.getByTestId("login-sent")).toBeVisible();
  expect(bodies).toHaveLength(1);
  expect(JSON.parse(bodies[0] ?? "{}")).toMatchObject({ intent: "signin" });

  // The sent state has a way back: the form returns with the email kept.
  await page.getByTestId("login-sent-back").click();
  await expect(page.getByTestId("login-sent")).toHaveCount(0);
  await expect(email).toBeFocused();
  await expect(email).toHaveValue("terms-login-e2e@example.com");
});

test("register: the sign-up link needs the terms, and the accepted version is remembered", async ({
  page,
}) => {
  const bodies: string[] = [];
  page.on("request", (request) => {
    if (
      request.method() === "POST" &&
      request.url().includes("/api/v1/auth/sign-in/magic-link")
    )
      bodies.push(request.postData() ?? "");
  });
  await page.goto(`${server.baseUrl}/register`);
  await hydrated(page);
  const checkbox = page.getByTestId("register-terms-checkbox");
  const submit = page.getByTestId("register-submit");
  await expect(checkbox).not.toBeChecked();

  // Submitting without the terms sends nothing and shows the inline warning.
  await page.getByTestId("register-name").fill("Terms E2E");
  const email = page.getByTestId("register-email");
  await email.fill("terms-e2e@example.com");
  await email.press("Enter");
  await expect(page.getByTestId("register-terms-error")).toBeVisible();
  await expect(checkbox).toBeFocused();
  await expect(checkbox).toHaveAttribute("aria-invalid", "true");
  await page.waitForTimeout(500);
  expect(bodies).toHaveLength(0);

  await checkbox.click();
  await expect(checkbox).toBeChecked();
  await expect(page.getByTestId("register-terms-error")).toHaveCount(0);
  await expect(submit).toBeEnabled();
  await expect(page.getByTestId("register-terms-link")).toHaveAttribute(
    "target",
    "_blank",
  );

  await submit.click();
  await expect(page.getByTestId("register-sent")).toBeVisible();
  expect(bodies).toHaveLength(1);
  expect(JSON.parse(bodies[0] ?? "{}")).toMatchObject({ intent: "signup" });

  await page.reload();
  await hydrated(page);
  await expect(page.getByTestId("register-terms-checkbox")).toBeChecked();

  // A different stored version (new terms) asks again.
  await page.evaluate(() =>
    localStorage.setItem("ctxflow-terms-accepted", "1999-01-01"),
  );
  await page.reload();
  await hydrated(page);
  await expect(page.getByTestId("register-terms-checkbox")).not.toBeChecked();
});
