import { expect, test } from "./fixtures.ts";

test("a signed-in user with one environment lands on its Overview", async ({
  page,
  context,
  seed,
}) => {
  const tenant = await seed.emptyTenant("e2e-smoke");
  await seed.signIn(context, tenant);

  await page.goto("/");

  await expect(page.getByTestId("app-shell")).toBeVisible();
  await expect(page).toHaveURL(
    new RegExp(
      `/projects/${tenant.projectId}/environments/${tenant.environmentId}$`,
    ),
  );
  await expect(page.getByTestId("view-title")).toHaveText("Overview");
});
