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

test("the Docs item of the user menu opens the documentation site in a new tab", async ({
  page,
  context,
  seed,
}) => {
  const docsUrl = "https://docs.ctxflow.sh/";
  // The documentation site is outside the app: the browser gets a stand-in for it.
  await context.route(docsUrl, (route) =>
    route.fulfill({ contentType: "text/html", body: "<h1>docs</h1>" }),
  );
  const tenant = await seed.emptyTenant("e2e-smoke-docs");
  await seed.signIn(context, tenant);
  await page.goto("/");
  await expect(page).toHaveURL(
    new RegExp(`/environments/${tenant.environmentId}$`),
  );
  const appUrl = page.url();

  await page.getByTestId("user-menu").click();
  const opened = context.waitForEvent("page", { timeout: 10_000 });
  await page.getByTestId("nav-docs").click();
  const tab = await opened;

  await expect(tab).toHaveURL(docsUrl);
  await expect(page).toHaveURL(appUrl);
});
