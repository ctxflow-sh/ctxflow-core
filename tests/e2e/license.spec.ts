import { z } from "zod";
import {
  zGetLicenseStatusResponse,
  zLicenseAdminStatusBody,
} from "../../app/src/generated/api/zod.gen";
import { E2E_ENV, E2E_INSTANCE_ADMIN_EMAIL } from "./global-setup.ts";
import { expect, test } from "./fixtures.ts";

const FEATURE = "ctxflow_test_paid_feature";

/** POSTs to the control API of the license-server stub that the built server talks to. */
async function control(path: string, body: unknown): Promise<unknown> {
  const base = process.env[E2E_ENV.licenseStubUrl];
  if (base === undefined) throw new Error("the license stub is not running");
  const res = await fetch(`${base}${path}`, {
    method: "POST",
    body: JSON.stringify(body),
  });
  if (!res.ok) throw new Error(`stub ${path} -> ${res.status}`);
  return res.json();
}

let keySeq = 0;
/** A license of the stub under a key of its own. */
async function newLicense(): Promise<string> {
  const key = `e2e-key-${process.pid}-${++keySeq}`;
  await control("/control/license", {
    key,
    plan: "plan_a",
    features: [FEATURE],
  });
  return key;
}

/** The instance starts each test without a license (the database is shared by the whole run). */
test.beforeEach(async ({ admin }) => {
  await admin`delete from licensing.instance_license`;
  await admin`delete from licensing.license_iat_seen`;
  await admin`update licensing.instance set max_seen_now = 0, lock_until = null, lock_owner = null,
    last_attempt_at = null, clock_skew_seconds = null`;
});

test("an instance admin activates the license with a key in the form", async ({
  page,
  context,
  seed,
}) => {
  await seed.signIn(
    context,
    await seed.emptyTenant("e2e-license-form"),
    E2E_INSTANCE_ADMIN_EMAIL,
  );
  const key = await newLicense();

  await page.goto("/license");
  await expect(page.getByTestId("license-unlicensed")).toBeVisible();
  await expect(page.getByTestId("license-state")).toHaveText("Not licensed");

  await page.getByTestId("license-key").fill(key);
  await page.getByTestId("license-activate").click();

  await expect(page.getByTestId("license-active")).toBeVisible();
  await expect(page.getByTestId("license-state")).toHaveText("Active");
  await expect(page.getByTestId("license-plan")).toHaveText("plan_a");
  await expect(page.getByTestId(`license-feature-${FEATURE}`)).toContainText(
    "Test paid feature",
  );
});

test("the activation link, opened signed out, activates the instance after sign-in and keeps the token out of the address", async ({
  page,
  context,
  seed,
}) => {
  const tenant = await seed.emptyTenant("e2e-license-link");
  const key = await newLicense();
  const { activation_token: token } = z
    .object({ activation_token: z.string() })
    .parse(await control("/control/activation-token", { key }));

  // Signed out: the guard sends the visitor to the login page.
  await page.goto(`/license/activate#token=${token}`);
  // The page moves the token out of the address once it has loaded.
  await expect(page).toHaveURL(/\/login\?next=[^#]*$/);

  // Sign in (a session cookie, no mailbox) and go where `next` points.
  await seed.signIn(context, tenant, E2E_INSTANCE_ADMIN_EMAIL);
  await page.goto("/license/activate");

  await page.getByTestId("activate-submit").click();
  await expect(page.getByTestId("activate-success")).toBeVisible();
  expect(new URL(page.url()).hash).toBe("");
  const status = zGetLicenseStatusResponse.parse(
    await (await page.request.get("/api/v1/license")).json(),
  );
  expect(status).toMatchObject({ state: "active", plan: "plan_a" });
});

test("the activation link asks for confirmation and activates only after the admin clicks Activate", async ({
  page,
  context,
  seed,
}) => {
  await seed.signIn(
    context,
    await seed.emptyTenant("e2e-license-confirm"),
    E2E_INSTANCE_ADMIN_EMAIL,
  );
  const key = await newLicense();
  const { activation_token: token } = z
    .object({ activation_token: z.string() })
    .parse(await control("/control/activation-token", { key }));
  const activations: string[] = [];
  page.on("request", (request) => {
    if (
      request.url().includes("/license/activate") &&
      request.method() === "POST"
    ) {
      activations.push(request.url());
    }
  });

  await page.goto(`/license/activate#token=${token}`);

  await expect(page.getByTestId("activate-submit")).toBeVisible();
  await expect(page.getByTestId("activate-dismiss")).toBeVisible();
  await expect(page.getByTestId("activate-no-current")).toBeVisible();
  expect(activations).toHaveLength(0);
  const before = zGetLicenseStatusResponse.parse(
    await (await page.request.get("/api/v1/license")).json(),
  );
  expect(before.state).toBe("unlicensed");

  await page.getByTestId("activate-submit").click();

  await expect(page.getByTestId("activate-success")).toBeVisible();
  expect(activations).toHaveLength(1);
  const after = zGetLicenseStatusResponse.parse(
    await (await page.request.get("/api/v1/license")).json(),
  );
  expect(after).toMatchObject({ state: "active", plan: "plan_a" });
});

test("an instance admin gets a Buy a license link to the account page of the license server, and Manage plan once licensed", async ({
  page,
  context,
  seed,
}) => {
  const tenant = await seed.emptyTenant("e2e-license-buy");
  await seed.signIn(context, tenant, E2E_INSTANCE_ADMIN_EMAIL);
  const serverUrl = process.env[E2E_ENV.licenseServerUrl];
  if (serverUrl === undefined) throw new Error("the license server is not set");

  await page.goto("/license");
  await expect(page.getByTestId("license-unlicensed")).toBeVisible();
  const buy = page.getByTestId("license-buy");
  await expect(buy).toHaveText("Buy a license");
  await expect(page.getByTestId("license-manage")).toHaveCount(0);

  const { instanceId } = zLicenseAdminStatusBody.parse(
    await (await page.request.get("/api/v1/license")).json(),
  );
  expect(instanceId).not.toBe("");
  const href = await buy.getAttribute("href");
  if (href === null) throw new Error("the Buy a license link has no href");
  const url = new URL(href);
  expect(url.origin).toBe(new URL(serverUrl).origin);
  expect(url.pathname).toBe("/account");
  expect(url.searchParams.get("instance_id")).toBe(instanceId);
  expect(url.searchParams.get("org_id")).toBe(tenant.tenantId);
  await expect(buy).toHaveAttribute("target", "_blank");
  await expect(buy).toHaveAttribute("rel", "noopener noreferrer");

  await page.getByTestId("license-key").fill(await newLicense());
  await page.getByTestId("license-activate").click();
  await expect(page.getByTestId("license-active")).toBeVisible();
  const manage = page.getByTestId("license-manage");
  await expect(manage).toHaveText("Manage plan");
  await expect(page.getByTestId("license-buy")).toHaveCount(0);
  await expect(manage).toHaveAttribute("href", href);
  await expect(manage).toHaveAttribute("target", "_blank");
  await expect(manage).toHaveAttribute("rel", "noopener noreferrer");
});
