import { expect, test } from "./fixtures.ts";

test("login: a used or expired sign-in link lands on /login with a message and keeps the page it was for", async ({
  page,
}) => {
  // A link with no error page of its own (the case that used to end on the callback, then on /login with no message).
  await page.goto(
    "/api/auth/magic-link/verify?token=not-a-live-token&callbackURL=%2Fprojects%3Ftab%3Dall",
  );
  await expect(page).toHaveURL(/\/login\?/);
  const url = new URL(page.url());
  expect(url.searchParams.get("next")).toBe("/projects?tab=all");
  await expect(page.getByTestId("login-error")).toHaveAttribute(
    "data-error-code",
    "expired",
  );
  await expect(page.getByTestId("login-error")).toContainText(
    "already used or has expired",
  );
});
