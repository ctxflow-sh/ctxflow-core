import { randomUUID } from "node:crypto";
import { startBuiltServer, type RunningServer } from "./support/server.ts";
import { expect, test } from "./fixtures.ts";
import { E2E_ENV, E2E_LEGAL_ENV } from "./global-setup.ts";

/** A server with email-link sign-in and sign-up open, on the database of the run. */
let server: RunningServer;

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

test("register: the mailed link creates the account and signs the new user in", async ({
  page,
  admin,
}) => {
  const email = `register-e2e-${randomUUID()}@example.test`;
  await page.goto(`${server.baseUrl}/register`);
  await expect(page.getByTestId("register-terms-checkbox")).toBeEnabled();
  await page.getByTestId("register-name").fill("Register E2E");
  await page.getByTestId("register-email").fill(email);
  await page.getByTestId("register-terms-checkbox").click();
  await page.getByTestId("register-submit").click();
  await expect(page.getByTestId("register-sent")).toBeVisible();

  // The account does not exist until the link is opened.
  const before = await admin`select id from "user" where email = ${email}`;
  expect(before).toHaveLength(0);

  await expect
    .poll(() => loggedLink(email, "Your ctxflow sign-in link"))
    .toContain(server.baseUrl);
  const link = loggedLink(email, "Your ctxflow sign-in link");
  if (link === undefined) throw new Error("no sign-in link was logged");
  await page.goto(link);

  // Signed in; a new user has no organization yet, so the app sends them to onboarding.
  await expect(page).toHaveURL(/\/onboarding/);
  const session = await page.request.get(
    `${server.baseUrl}/api/v1/auth/session`,
  );
  const body = (await session.json()) as {
    user: { email: string; name: string };
  } | null;
  expect(body?.user.email).toBe(email);
  expect(body?.user.name).toBe("Register E2E");
  const [row] = await admin`select name from "user" where email = ${email}`;
  expect(row?.name).toBe("Register E2E");
});

test("login: an unknown email creates no account and gets the no-account mail", async ({
  page,
  admin,
}) => {
  const email = `nobody-e2e-${randomUUID()}@example.test`;
  await page.goto(`${server.baseUrl}/login`);
  await page.getByTestId("login-email").fill(email);
  await page.getByTestId("login-magic-link-submit").click();
  await expect(page.getByTestId("login-sent")).toBeVisible();

  await expect
    .poll(() => loggedLink(email, "No ctxflow account for this email"))
    .toContain("/register?email=");
  expect(loggedLink(email, "Your ctxflow sign-in link")).toBeUndefined();
  const rows = await admin`select id from "user" where email = ${email}`;
  expect(rows).toHaveLength(0);
});
