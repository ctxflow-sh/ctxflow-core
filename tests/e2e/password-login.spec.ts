import { randomUUID } from "node:crypto";
import { startBuiltServer, type RunningServer } from "../support/server.ts";
import { expect, test } from "./fixtures.ts";
import { E2E_ENV } from "./global-setup.ts";

const PASSWORD = "an entirely sensible passphrase";

/** A server with password and email-link sign-in, on the database of the run (the main one pins the email link). */
let server: RunningServer;
let email: string;

test.beforeAll(async ({ admin }) => {
  const appUrl = process.env[E2E_ENV.appUrl];
  const authSecret = process.env[E2E_ENV.authSecret];
  if (appUrl === undefined || authSecret === undefined) {
    throw new Error("the e2e stack is not set up");
  }
  server = await startBuiltServer(appUrl, authSecret, {
    CTXFLOW_AUTH_METHODS: "password,magic-link",
    CTXFLOW_LEGAL_TERMS_URL: "https://ctxflow.sh/terms",
    CTXFLOW_LEGAL_TERMS_VERSION: "2026-12-05",
  });
  // An invitation, as an owner sends one, and the account it creates through the real join entry point.
  const id = randomUUID();
  const invitationId = id.replaceAll("-", "");
  email = `password-e2e-${id}@example.test`;
  const organizationId = `org-pw-${id}`;
  const inviterId = `usr-pw-${id}`;
  await admin`insert into "user" (id, name, email, email_verified) values (${inviterId}, 'Inviter', ${`inviter-${id}@example.test`}, true)`;
  await admin`insert into organization (id, name, slug, created_at) values (${organizationId}, 'Password e2e', ${organizationId}, now())`;
  await admin`insert into invitation (id, organization_id, email, role, status, expires_at, inviter_id)
    values (${invitationId}, ${organizationId}, ${email}, 'member', 'pending', now() + interval '1 day', ${inviterId})`;
  const res = await fetch(`${server.baseUrl}/api/v1/auth/join`, {
    method: "POST",
    headers: { origin: server.baseUrl, "content-type": "application/json" },
    body: JSON.stringify({
      name: "Password User",
      email,
      password: PASSWORD,
      invitationId,
    }),
  });
  expect(res.status).toBe(200);
});

test.afterAll(() => {
  server?.process.kill("SIGTERM");
});

test("login: a wrong password shows one banner, the right one signs in", async ({
  page,
}) => {
  await page.goto(`${server.baseUrl}/login`);
  await expect(page.getByTestId("login-terms-checkbox")).toBeEnabled();
  await page.getByTestId("login-terms-checkbox").click();
  await expect(page.getByTestId("login-magic-link-instead")).toBeVisible();

  const emailField = page.getByTestId("login-email");
  const password = page.getByTestId("login-password");
  await emailField.fill(email);

  // No password: the inline error, nothing is sent.
  await page.getByTestId("login-password-submit").click();
  await expect(page.getByTestId("login-password-error")).toBeVisible();

  await password.fill("not the right password");
  await page.getByTestId("login-password-submit").click();
  await expect(page.getByTestId("login-error")).toHaveAttribute(
    "data-error-code",
    "invalid_credentials",
  );

  // The toggle shows what was typed.
  await page.getByTestId("login-password-toggle").click();
  await expect(password).toHaveAttribute("type", "text");
  await expect(page.getByTestId("login-password-toggle")).toHaveAttribute(
    "aria-pressed",
    "true",
  );

  await password.fill(PASSWORD);
  await page.getByTestId("login-password-submit").click();
  // The new user has no organization yet: the app sends them to onboarding.
  await expect(page).toHaveURL(/\/onboarding/);
});
