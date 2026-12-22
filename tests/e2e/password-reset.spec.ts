import { randomUUID } from "node:crypto";
import { startBuiltServer, type RunningServer } from "./support/server.ts";
import { expect, test } from "./fixtures.ts";
import { E2E_ENV, E2E_LEGAL_ENV } from "./global-setup.ts";

const PASSWORD = "an entirely sensible passphrase";
const NEW_PASSWORD = "a brand new passphrase";

/** A server with password and email-link sign-in (the log mail transport), on the database of the run. */
let server: RunningServer;
let email: string;

/** The first URL of the last logged mail to `to` whose subject starts with `subject`. */
function loggedLink(to: string, subject: string): string | undefined {
  const want = `mail: to ${to}: ${subject}`;
  const links = server
    .output()
    .split("\n")
    .filter((line) => line.includes(want))
    .map((line) => /https?:\/\/[^\s"\\]+/.exec(line)?.[0])
    .filter((link): link is string => link !== undefined);
  return links.at(-1);
}

test.beforeAll(async ({ admin }) => {
  const appUrl = process.env[E2E_ENV.appUrl];
  const authSecret = process.env[E2E_ENV.authSecret];
  if (appUrl === undefined || authSecret === undefined) {
    throw new Error("the e2e stack is not set up");
  }
  server = await startBuiltServer(appUrl, authSecret, {
    CTXFLOW_AUTH_METHODS: "password,magic-link",
    ...E2E_LEGAL_ENV,
  });
  // A password account created through the real join entry point, from an invitation.
  const id = randomUUID();
  const invitationId = id.replaceAll("-", "");
  email = `reset-e2e-${id}@example.test`;
  const organizationId = `org-rs-${id}`;
  const inviterId = `usr-rs-${id}`;
  await admin`insert into "user" (id, name, email, email_verified) values (${inviterId}, 'Inviter', ${`inviter-${id}@example.test`}, true)`;
  await admin`insert into organization (id, name, slug, created_at) values (${organizationId}, 'Reset e2e', ${organizationId}, now())`;
  await admin`insert into invitation (id, organization_id, email, role, status, expires_at, inviter_id)
    values (${invitationId}, ${organizationId}, ${email}, 'member', 'pending', now() + interval '1 day', ${inviterId})`;
  const res = await fetch(`${server.baseUrl}/api/v1/auth/join`, {
    method: "POST",
    headers: { origin: server.baseUrl, "content-type": "application/json" },
    body: JSON.stringify({
      name: "Reset User",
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

test("forgot password: the mailed link sets a new password and signs the user in", async ({
  page,
  admin,
}) => {
  // login -> "Forgot password?" -> /forgot-password
  await page.goto(`${server.baseUrl}/login`);
  await page.getByTestId("login-forgot").click();
  await expect(page).toHaveURL(/\/forgot-password/);
  await page.getByTestId("forgot-email").fill(email);
  await page.getByTestId("forgot-submit").click();
  await expect(page.getByTestId("forgot-sent")).toBeVisible();
  await expect(page.getByTestId("forgot-form")).toHaveCount(0);

  // The link in the server log opens the reset screen.
  await expect
    .poll(() => loggedLink(email, "Reset your ctxflow password"))
    .toContain("/reset-password?token=");
  const link = loggedLink(email, "Reset your ctxflow password");
  if (link === undefined) throw new Error("no reset link was logged");
  await page.goto(link);
  await page.getByTestId("reset-password").fill(NEW_PASSWORD);
  await page.getByTestId("reset-submit").click();

  // Signed in and in the app (`/`, or `/onboarding` for a user with no organization), with the notice.
  await expect(page).toHaveURL(/\/(onboarding)?$/);
  await expect(page.getByTestId("notice-password-updated")).toBeVisible();
  const session = await page.request.get(
    `${server.baseUrl}/api/v1/auth/session`,
  );
  const body = (await session.json()) as {
    user: { email: string; emailVerified: boolean };
  } | null;
  expect(body?.user.email).toBe(email);
  expect(body?.user.emailVerified).toBe(true);

  // Side effects: the email is verified and the link is single use.
  const [row] =
    await admin`select email_verified from "user" where email = ${email}`;
  expect(row?.email_verified).toBe(true);
  await page.goto(link);
  await page.getByTestId("reset-password").fill("yet another passphrase");
  await page.getByTestId("reset-submit").click();
  await expect(page.getByTestId("reset-expired")).toBeVisible();
});
