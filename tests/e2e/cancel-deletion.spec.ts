import { expect, test } from "./fixtures.ts";

test("a deleted environment stays pending on the project page and its deletion can be cancelled", async ({
  page,
  context,
  seed,
}) => {
  const tenant = await seed.emptyTenant("e2e-cancel");
  const doomed = await seed.emptyEnvironment(tenant, "qa");
  await seed.signIn(context, tenant);

  await page.goto(
    `/projects/${tenant.projectId}/environments/${doomed.environmentId}/settings`,
  );
  await page.getByTestId("delete-open-environment").click();
  await page.getByTestId("delete-environment-input").fill("qa");
  await page.getByTestId("delete-environment-submit").click();

  await expect(page).toHaveURL(new RegExp(`/projects/${tenant.projectId}$`));
  const pending = page.getByTestId(`env-pending-${doomed.environmentId}`);
  await expect(pending).toBeVisible();
  await expect(pending).toContainText("Deleted · purged on");
  await expect(page.getByTestId("env-row-qa")).toHaveCount(0);

  await page.getByTestId(`env-cancel-deletion-${doomed.environmentId}`).click();

  await expect(page.getByTestId("env-row-qa")).toBeVisible();
  await expect(pending).toHaveCount(0);
});
