import { shiftFixtureToNow } from "../integration/harness.ts";
import { expect, test } from "./fixtures.ts";

/** The traces explorer of an environment: a nested route, `projects/:id/environments/:environmentId/traces`. */
const tracesPath = (projectId: string, environmentId: string): string =>
  `/projects/${projectId}/environments/${environmentId}/traces`;

test("a deep link to a nested route renders, and again after a reload", async ({
  page,
  context,
  seed,
}) => {
  const tenant = await seed.ingestedTenant("ctxobs", {
    transform: shiftFixtureToNow,
  });
  await seed.signIn(context, tenant);
  await page.goto(tracesPath(tenant.projectId, tenant.environmentId));
  await expect(page.getByTestId("trace-explorer")).toBeVisible();
  await page.reload();
  await expect(page.getByTestId("trace-explorer")).toBeVisible();
  await expect(page).toHaveURL(
    new RegExp(`${tracesPath(tenant.projectId, tenant.environmentId)}$`),
  );
});

test("an anonymous visit to a deep link redirects to the login with the path to come back to", async ({
  page,
  seed,
}) => {
  const tenant = await seed.emptyTenant("spa-anonymous");
  const path = tracesPath(tenant.projectId, tenant.environmentId);
  await page.goto(path);
  await page.waitForURL((url) => url.pathname === "/login");
  expect(new URL(page.url()).searchParams.get("next")).toBe(path);
});
