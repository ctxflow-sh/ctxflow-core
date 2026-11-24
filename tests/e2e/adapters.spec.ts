import type { Tenant } from "../integration/seed.ts";
import { expect, test } from "./fixtures.ts";

/** Path of the adapters page of the environment of `tenant`. */
function adaptersPath(tenant: Tenant): string {
  return `/projects/${tenant.projectId}/environments/${tenant.environmentId}/adapters`;
}

const VALID = {
  kind: "source",
  name: "e2e-docs",
  version: "1",
  connection: "docs",
  backend: "dir",
  level: "N1",
};

test("an owner creates an adapter, sees the 422 on its line, fixes it and publishes", async ({
  page,
  context,
  seed,
}) => {
  const tenant = await seed.emptyTenant("e2e-adapters");
  await seed.signIn(context, tenant);

  await page.goto(adaptersPath(tenant));
  await expect(page.getByTestId("state-empty")).toBeVisible();
  await expect(page.getByTestId("state-no-key")).toHaveCount(0);

  await page.getByTestId("new-adapter").click();
  const broken = JSON.stringify({ ...VALID, level: "N9" }, null, 2);
  await page.getByTestId("editor-textarea").fill(broken);
  await page.getByTestId("save-draft").click();
  await expect(page.getByTestId("adapter-row")).toHaveCount(1);

  await page.getByTestId("validate").click();
  const error = page.locator(
    '[data-testid="editor-error"][data-path="/level"]',
  );
  await expect(error).toBeVisible();
  const levelLine =
    broken.split("\n").findIndex((l) => l.includes('"level"')) + 1;
  await expect(error).toHaveAttribute("data-line", String(levelLine));
  await expect(
    page.locator(
      `[data-testid="editor-gutter"] [data-error-line="${levelLine}"]`,
    ),
  ).toBeVisible();

  await page
    .getByTestId("editor-textarea")
    .fill(JSON.stringify(VALID, null, 2));
  await page.getByTestId("go-review").click();
  await expect(page.getByTestId("adapter-review")).toBeVisible();
  await expect(page.getByTestId("review-config-version")).toContainText(
    "e2e-docs@1+",
  );

  await page.getByTestId("publish").click();
  await expect(page.getByTestId("adapter-config-version")).toContainText(
    "e2e-docs@1+",
  );
  await expect(
    page.locator('[data-testid="version-row"][data-status="published"]'),
  ).toHaveCount(1);
  await expect(page.getByTestId("worker-public-key")).toContainText(
    "BEGIN PUBLIC KEY",
  );
});
