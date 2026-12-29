import { randomUUID } from "node:crypto";
import { loggedLink, loggedLinks } from "./support/mail.ts";
import { startBuiltServer, type RunningServer } from "./support/server.ts";
import { expect, test } from "./fixtures.ts";
import { E2E_ENV, E2E_LEGAL_ENV } from "./global-setup.ts";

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
    // Each browser is its own client, so the sign-in limit is not shared between the tests.
    CTXFLOW_TRUSTED_IP_HEADER: "x-ctxflow-e2e-client-ip",
    ...E2E_LEGAL_ENV,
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

test("set-up: an unconfirmed user can resend the mail, leave the page and, once confirmed, create the organization", async ({
  page,
  admin,
}) => {
  const subject = "Confirm your email for ctxflow";
  const signIn = async (): Promise<void> => {
    await page.goto(`${server.baseUrl}/login`);
    await page.getByTestId("login-email").fill(email);
    await page.getByTestId("login-password").fill(PASSWORD);
    await page.getByTestId("login-password-submit").click();
    await expect(page).toHaveURL(/\/onboarding$/);
  };
  await signIn();

  // AC1: the notice is there from the start, with the email and the resend button.
  const notice = page.getByTestId("confirm-email-notice");
  await expect(notice).toContainText(email);
  await expect.poll(() => loggedLinks(server, email, subject)).toHaveLength(1);
  await page.getByTestId("confirm-email-resend").click();
  await expect(page.getByTestId("verify-sent")).toBeVisible();
  await expect.poll(() => loggedLinks(server, email, subject)).toHaveLength(2);

  // AC2: user menu -> account (with the resend), the logo back to the set-up, sign out.
  await page.getByTestId("setup-user-menu").click();
  await page.getByTestId("nav-account").click();
  await expect(page).toHaveURL(/\/account$/);
  await expect(page.getByTestId("account-resend-verification")).toBeVisible();
  await page.getByTestId("sidebar-logo-link").click();
  await expect(page).toHaveURL(/\/onboarding$/);
  await expect(notice).toBeVisible();

  await page.getByTestId("setup-user-menu").click();
  await page.getByTestId("sign-out").click();
  await expect(page).toHaveURL(/\/login/);
  const session = await page.request.get(
    `${server.baseUrl}/api/v1/auth/session`,
  );
  expect(await session.json()).toBeNull();

  // AC3: after the confirmation link, no notice and the organization can be created.
  const link = loggedLink(server, email, subject);
  if (link === undefined) throw new Error("no confirmation link was logged");
  await page.goto(link);
  await expect
    .poll(async () => {
      const [row] =
        await admin`select email_verified from "user" where email = ${email}`;
      return row?.email_verified === true;
    })
    .toBe(true);
  await signIn();
  await expect(page.getByTestId("org-name")).toBeVisible();
  await expect(notice).toHaveCount(0);
  const organization = `Set-up e2e ${randomUUID()}`;
  await page.getByTestId("org-name").fill(organization);
  await page.getByTestId("project-name").fill("First project");
  await page.getByTestId("first-run-create").click();
  await expect(page.getByTestId("org-name")).toHaveCount(0);
  await expect(page.getByTestId("first-run-title")).toBeVisible();
  const owned = await admin<{ role: string }[]>`select m.role from member m
    join organization o on o.id = m.organization_id
    join "user" u on u.id = m.user_id
    where u.email = ${email} and o.name = ${organization}`;
  expect(owned.map((row) => row.role)).toEqual(["owner"]);
});
