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
  await page.goto("/login");
  await hydrated(page);
  const checkbox = page.getByTestId("login-terms-checkbox");
  const submit = page.getByTestId("login-magic-link-submit");
  await expect(checkbox).not.toBeChecked();
  await expect(submit).toBeDisabled();

  await page.getByTestId("login-email").fill("terms-e2e@example.com");
  await expect(submit).toBeDisabled();
  await checkbox.click();
  await expect(checkbox).toBeChecked();
  await expect(submit).toBeEnabled();
  await expect(page.getByTestId("login-terms-link")).toHaveAttribute(
    "target",
    "_blank",
  );

  await submit.click();
  await expect(page.getByTestId("login-sent")).toBeVisible();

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
