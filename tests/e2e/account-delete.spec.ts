import { expect, test } from "./fixtures.ts";
import { seedSession } from "./support/seed.ts";
import { E2E_ENV } from "./global-setup.ts";

test("L3: the sole owner of an organization with viewers cannot delete the account and sees who stays", async ({
  page,
  context,
  seed,
  admin,
}) => {
  const tenant = await seed.emptyTenant("e2e-l3");
  await seed.signIn(context, tenant);
  const secret = process.env[E2E_ENV.authSecret] ?? "";
  for (let i = 0; i < 2; i++) {
    await seedSession(admin, tenant, secret, "viewer");
  }
  await page.goto("/account");

  await expect(page.getByTestId("danger-zone-account")).toBeVisible();
  await expect(page.getByTestId("danger-blocked")).toBeVisible();
  await expect(page.getByTestId("danger-blocked-roles")).toHaveText(
    "2 viewers",
  );
  await expect(page.getByTestId("delete-open-account")).toBeDisabled();
});
