import { z } from "zod";
import { licenseStatusSchema } from "../../shared/license.ts";
import { E2E_ENV } from "./global-setup.ts";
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
  await seed.signIn(context, await seed.emptyTenant("e2e-license-form"));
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

test("the activation link activates the instance and clears the token from the address", async ({
  page,
  context,
  seed,
}) => {
  await seed.signIn(context, await seed.emptyTenant("e2e-license-link"));
  const key = await newLicense();
  const { activation_token: token } = z
    .object({ activation_token: z.string() })
    .parse(await control("/control/activation-token", { key }));

  await page.goto(`/license/activate#token=${token}`);

  await expect(page.getByTestId("activate-success")).toBeVisible();
  expect(new URL(page.url()).hash).toBe("");
  const status = licenseStatusSchema.parse(
    await (await page.request.get("/api/license")).json(),
  );
  expect(status).toMatchObject({ state: "active", plan: "plan_a" });
});
