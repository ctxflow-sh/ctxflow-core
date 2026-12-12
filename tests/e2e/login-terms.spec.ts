import type { Page } from "@playwright/test";
import { expect, test } from "./fixtures.ts";

/** Waits until Nuxt finished hydrating, so `onMounted` hooks (the stored-version check) have run. */
async function hydrated(page: Page): Promise<void> {
  await page.waitForFunction(
    () =>
      (window as { useNuxtApp?: () => { isHydrating: boolean } }).useNuxtApp?.()
        .isHydrating === false,
  );
}

test("login: the sign-in link needs the terms, and the accepted version is remembered", async ({
  page,
}) => {
  const sends: string[] = [];
  page.on("request", (request) => {
    if (
      request.method() === "POST" &&
      request.url().includes("/api/auth/sign-in/magic-link")
    )
      sends.push(request.url());
  });
  await page.goto("/login");
  await hydrated(page);
  const checkbox = page.getByTestId("login-terms-checkbox");
  const submit = page.getByTestId("login-magic-link-submit");
  await expect(checkbox).not.toBeChecked();

  // An invalid email plus Enter shows the inline error and sends nothing.
  const email = page.getByTestId("login-email");
  await email.fill("not-an-email");
  await email.press("Enter");
  await expect(page.getByTestId("login-email-error")).toBeVisible();
  await expect(email).toBeFocused();
  await page.waitForTimeout(500);
  expect(sends).toHaveLength(0);

  // Enter without the terms sends nothing and shows the inline warning.
  await email.fill("terms-e2e@example.com");
  await email.press("Enter");
  await expect(page.getByTestId("login-terms-error")).toBeVisible();
  await expect(checkbox).toBeFocused();
  await expect(checkbox).toHaveAttribute("aria-invalid", "true");
  await page.waitForTimeout(500);
  expect(sends).toHaveLength(0);

  await checkbox.click();
  await expect(checkbox).toBeChecked();
  await expect(page.getByTestId("login-terms-error")).toHaveCount(0);
  await expect(submit).toBeEnabled();
  await expect(page.getByTestId("login-terms-link")).toHaveAttribute(
    "target",
    "_blank",
  );

  await submit.click();
  await expect(page.getByTestId("login-sent")).toBeVisible();
  expect(sends).toHaveLength(1);

  // The sent state has a way back: the form returns with the email kept.
  await page.getByTestId("login-sent-back").click();
  await expect(page.getByTestId("login-sent")).toHaveCount(0);
  await expect(email).toBeFocused();
  await expect(email).toHaveValue("terms-e2e@example.com");

  await page.reload();
  await hydrated(page);
  await expect(page.getByTestId("login-terms-checkbox")).toBeChecked();

  // A different stored version (new terms) asks again.
  await page.evaluate(() =>
    localStorage.setItem("ctxflow-terms-accepted", "1999-01-01"),
  );
  await page.reload();
  await hydrated(page);
  await expect(page.getByTestId("login-terms-checkbox")).not.toBeChecked();
});
