import { shiftFixtureToNow } from "../integration/harness.ts";
import { expect, test } from "./fixtures.ts";

test("a deleted project can be purged at once with Delete now", async ({
  page,
  context,
  seed,
  admin,
}) => {
  // The purge wait below is 90 s so that the background sweep can stand in for a failed kick: it must fit.
  test.setTimeout(150_000);
  const tenant = await seed.ingestedTenant("ctxobs", {
    transform: shiftFixtureToNow,
  });
  const [project] = await admin<{ name: string }[]>`
    select name from project where id = ${tenant.projectId}`;
  const name = project?.name ?? "";
  await seed.signIn(context, tenant);

  // 1. Request the deletion through the UI.
  await page.goto(`/projects/${tenant.projectId}`);
  await page.getByTestId("project-tab-settings").click();
  await page.getByTestId("delete-open-project").click();
  await page.getByTestId("delete-project-input").fill(name);
  await page.getByTestId("delete-project-submit").click();
  await expect(page).toHaveURL(/\/projects$/);

  // 2. It is pending: in the database and in the UI.
  const [marked] = await admin<{ deleted_at: Date | null }[]>`
    select deleted_at from project where id = ${tenant.projectId}`;
  expect(marked?.deleted_at).not.toBeNull();
  const [requested] = await admin<{ n: string }[]>`
    select count(*) as n from purge_audit
    where tenant_id = ${tenant.tenantId} and scope = 'project' and event = 'requested'`;
  expect(Number(requested?.n)).toBe(1);
  const row = page.getByTestId(`project-pending-${tenant.projectId}`);
  await expect(row).toBeVisible();
  await expect(row.getByTestId("pending-badge")).toBeVisible();
  await expect(row.getByTestId("pending-time-left")).toBeVisible();

  // 3. Delete now, confirmed with the typed name.
  await page.getByTestId(`project-purge-now-${tenant.projectId}`).click();
  await page.getByTestId("purge-now-input").fill(name);
  await page.getByTestId("purge-now-submit").click();

  // 4. The purge runs: the row goes (the kick makes it fast; the background sweep is the fallback) and the data is gone.
  await expect(row).toHaveCount(0, { timeout: 90_000 });
  const [left] = await admin<{ projects: string; environments: string }[]>`
    select (select count(*) from project where id = ${tenant.projectId}) as projects,
           (select count(*) from environment where tenant_id = ${tenant.tenantId}) as environments`;
  expect(Number(left?.projects)).toBe(0);
  expect(Number(left?.environments)).toBe(0);
  const audit = await admin<
    { event: string; scope: string; complete: boolean }[]
  >`
    select event, scope, complete from purge_audit
    where tenant_id = ${tenant.tenantId} and event in ('expedited', 'purged')`;
  expect(
    audit.some((a) => a.event === "expedited" && a.scope === "project"),
  ).toBe(true);
  expect(
    audit.some((a) => a.event === "purged" && a.scope === "environment"),
  ).toBe(true);
  expect(
    audit.some(
      (a) => a.event === "purged" && a.scope === "project" && a.complete,
    ),
  ).toBe(true);
});
