import { expect, test } from "./fixtures.ts";
import { seedSession } from "../integration/seed.ts";
import { E2E_ENV } from "./global-setup.ts";

test("an admin creates and revokes a service key and creates a personal token", async ({
  page,
  context,
  request,
  seed,
}) => {
  const tenant = await seed.emptyTenant("credentials");
  await seed.signIn(context, tenant);
  await page.goto("/credentials");

  // Service key: name, role, whole organization, expiry.
  const create = page.getByTestId("service-key-create");
  // Retried until the page has hydrated: a click before that opens nothing.
  await expect(async () => {
    await create.click();
    await expect(page.getByTestId("service-key-create-name")).toBeVisible({
      timeout: 1000,
    });
  }).toPass();
  await page.getByTestId("service-key-create-name").fill("ci-deploy");
  await page.getByTestId("service-key-create-role").click();
  await page.getByTestId("service-key-create-role-option-member").click();
  await page.getByTestId("service-key-create-project").click();
  await page.getByTestId("service-key-create-project-option-all").click();
  await page.getByTestId("service-key-create-expiry").fill("30");
  await page.getByTestId("service-key-create-submit").click();

  const secret = page.getByTestId("credential-secret");
  await expect(secret).toBeVisible();
  const keySecret = (await secret.textContent()) ?? "";
  expect(keySecret.startsWith("ctxs_")).toBe(true);

  // The secret works while the key is live.
  const live = await request.get("/api/v1/projects", {
    headers: { authorization: `Bearer ${keySecret}` },
  });
  expect(live.status()).toBe(200);

  await page.getByTestId("credential-done").click();
  await expect(secret).toBeHidden();

  const rows = page.getByTestId("service-key-rows");
  const row = rows.locator('[data-testid^="service-key-row-"]');
  await expect(row).toHaveCount(1);
  await expect(row.locator('[data-testid^="service-key-name-"]')).toHaveText(
    "ci-deploy",
  );
  await expect(row.locator('[data-testid^="service-key-role-"]')).toHaveText(
    "member",
  );
  await expect(row.locator('[data-testid^="service-key-scope-"]')).toHaveText(
    "Whole organization",
  );

  // Revoke through the confirmation.
  await row.locator('[data-testid^="service-key-revoke-"]').click();
  await page.getByTestId("credential-revoke-confirm").click();
  await expect(
    row.locator('[data-testid^="service-key-state-"]'),
  ).toContainText("revoked");
  await expect(row.locator('[data-testid^="service-key-revoke-"]')).toHaveCount(
    0,
  );

  const revoked = await request.get("/api/v1/projects", {
    headers: { authorization: `Bearer ${keySecret}` },
  });
  expect(revoked.status()).toBe(401);

  // Personal access token.
  await page.getByTestId("personal-token-create").click();
  await page.getByTestId("personal-token-create-name").fill("laptop-script");
  await page.getByTestId("personal-token-create-submit").click();
  const tokenSecret = page.getByTestId("credential-secret");
  await expect(tokenSecret).toBeVisible();
  expect((await tokenSecret.textContent()) ?? "").toMatch(/^ctxp_/);
  await page.getByTestId("credential-done").click();
  const tokenRow = page
    .getByTestId("personal-token-rows")
    .locator('[data-testid^="personal-token-row-"]');
  await expect(tokenRow).toHaveCount(1);
  await expect(
    tokenRow.locator('[data-testid^="personal-token-name-"]'),
  ).toHaveText("laptop-script");
});

test("a viewer sees the service keys but cannot create or revoke them", async ({
  page,
  context,
  seed,
  admin,
}) => {
  const tenant = await seed.emptyTenant("credentials-viewer");
  // A live service key, created by an owner through the UI.
  await seed.signIn(context, tenant);
  await page.goto("/credentials");
  const create = page.getByTestId("service-key-create");
  await expect(async () => {
    await create.click();
    await expect(page.getByTestId("service-key-create-name")).toBeVisible({
      timeout: 1000,
    });
  }).toPass();
  await page.getByTestId("service-key-create-name").fill("shared-key");
  await page.getByTestId("service-key-create-submit").click();
  await expect(page.getByTestId("credential-secret")).toBeVisible();
  await page.getByTestId("credential-done").click();
  await expect(page.locator('[data-testid^="service-key-row-"]')).toHaveCount(
    1,
  );

  // The viewer of the same organization, in a fresh browser context.
  const viewerContext = await page
    .context()
    .browser()!
    .newContext({
      baseURL: page.url().split("/credentials")[0],
      extraHTTPHeaders: { "x-ctxflow-e2e-client-ip": "fd00::7:1" },
    });
  const cookie = await seedSession(
    admin,
    tenant,
    process.env[E2E_ENV.authSecret] ?? "",
    "viewer",
  );
  const [name = "", value = ""] = cookie.split(/=(.*)/s);
  await viewerContext.addCookies([
    { name, value, url: page.url().split("/credentials")[0] ?? "" },
  ]);
  const viewerPage = await viewerContext.newPage();
  await viewerPage.goto("/credentials");

  const note = viewerPage.getByTestId("service-keys-note");
  await expect(note).toBeVisible();
  const noteId = await note.getAttribute("id");
  const createButton = viewerPage.getByTestId("service-key-create");
  await expect(createButton).toBeDisabled();
  await expect(createButton).toHaveAttribute("aria-describedby", noteId ?? "");
  const revoke = viewerPage.locator('[data-testid^="service-key-revoke-"]');
  await expect(revoke).toHaveCount(1);
  await expect(revoke).toBeDisabled();
  await expect(revoke).toHaveAttribute("aria-describedby", noteId ?? "");
  await viewerContext.close();
});
