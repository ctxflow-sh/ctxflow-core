import { randomUUID } from "node:crypto";
import type { BrowserContext, Page } from "@playwright/test";
import type postgres from "postgres";
import { E2E_INSTANCE_ADMIN_EMAIL } from "./global-setup.ts";
import { expect, test, type Seeder } from "./fixtures.ts";
import { newLicense, removeLicense } from "./support/license.ts";
import type { Tenant } from "./support/seed.ts";

test.beforeEach(async ({ admin }) => {
  await removeLicense(admin);
});
test.afterEach(async ({ admin }) => {
  await removeLicense(admin);
});

/**
 * Activates an instance license with `audit_log`, as the instance admin, from an organization of its own: the
 * organization under test has never read its entitlements without it.
 */
async function licenseAuditLog(
  page: Page,
  context: BrowserContext,
  seed: Seeder,
): Promise<void> {
  await seed.signIn(
    context,
    await seed.emptyTenant("e2e-audit-licensing"),
    E2E_INSTANCE_ADMIN_EMAIL,
  );
  await page.goto("/license");
  await page.getByTestId("license-key").fill(await newLicense(["audit_log"]));
  await page.getByTestId("license-activate").click();
  await expect(page.getByTestId("license-active")).toBeVisible();
  await context.clearCookies();
}

/** A member of `tenant` with the role `member` and no session. */
async function addMember(
  admin: postgres.Sql,
  tenant: Tenant,
  email: string,
): Promise<void> {
  const id = randomUUID();
  await admin`insert into "user" (id, name, email, email_verified) values (${`usr-${id}`}, 'teammate', ${email}, true)`;
  await admin`insert into member (id, organization_id, user_id, role, created_at) values (${`mem-${id}`}, ${tenant.tenantId}, ${`usr-${id}`}, 'member', now())`;
}

/** The id of the one audit row of `action` in `tenant`, once it is written. */
async function auditRowId(
  admin: postgres.Sql,
  tenant: Tenant,
  action: string,
): Promise<string> {
  const ids = async () =>
    admin<{ id: string }[]>`
      select id from audit_event where tenant_id = ${tenant.tenantId} and action = ${action}`;
  await expect.poll(async () => (await ids()).length).toBe(1);
  const [row] = await ids();
  if (row === undefined) throw new Error(`no audit row of ${action}`);
  return row.id;
}

test("AC-7: an admin changes a role, finds it in the audit log by who, and opens its detail", async ({
  page,
  context,
  seed,
  admin,
  baseURL,
}) => {
  await licenseAuditLog(page, context, seed);
  const tenant = await seed.emptyTenant("e2e-audit");
  const run = randomUUID();
  const ownerEmail = `audit-owner-${run}@example.test`;
  const adminEmail = `audit-admin-${run}@example.test`;
  const memberEmail = `audit-member-${run}@example.test`;
  await addMember(admin, tenant, memberEmail);

  // Someone else changes something first, for the Who filter to leave out.
  await seed.signIn(context, tenant, ownerEmail, "owner");
  const renamed = await page.request.patch(
    `/api/v1/projects/${tenant.projectId}`,
    { data: { name: "renamed by owner" }, headers: { origin: baseURL ?? "" } },
  );
  expect(renamed.status()).toBe(200);
  const otherRow = await auditRowId(admin, tenant, "project.renamed");

  await context.clearCookies();
  await seed.signIn(context, tenant, adminEmail, "admin");
  await page.goto("/members");
  await page.getByTestId(`role-select-${memberEmail}`).click();
  await page.getByTestId(`role-option-${memberEmail}-admin`).click();
  const row = await auditRowId(admin, tenant, "member.role_updated");

  await page.goto("/organization/audit");
  await expect(page.getByTestId("audit-page")).toBeVisible();
  const changed = page.getByTestId(`audit-row-${row}`);
  await expect(changed).toContainText(memberEmail);
  await expect(changed).toContainText(adminEmail);
  await expect(page.getByTestId(`audit-row-${otherRow}`)).toBeVisible();

  const [actor] = await admin<{ id: string }[]>`
    select id from "user" where email = ${adminEmail}`;
  if (actor === undefined) throw new Error("the admin has no user row");
  await page.getByTestId("audit-filter-who").click();
  await page.getByTestId(`audit-filter-who-${actor.id}`).click();
  await expect(page.getByTestId(`audit-row-${otherRow}`)).toHaveCount(0);
  await expect(changed).toBeVisible();
  await expect.poll(() => new URL(page.url()).search).toContain(actor.id);

  await changed.click();
  const detail = page.getByTestId("audit-detail");
  await expect(detail).toContainText("member.role_updated");
  await expect(detail).toContainText(adminEmail);
  await expect(detail.getByTestId("audit-field-role-before")).toHaveText(
    "member",
  );
  await expect(detail.getByTestId("audit-field-role-after")).toHaveText(
    "admin",
  );
});

test("AC-5, AC-7: without audit_log the page shows the feature gate and no row", async ({
  page,
  context,
  seed,
}) => {
  await seed.signIn(
    context,
    await seed.emptyTenant("e2e-audit-unlicensed"),
    undefined,
    "admin",
  );

  await page.goto("/organization/audit");
  await expect(
    page.getByTestId("feature-gate-feature_not_licensed"),
  ).toBeVisible();
  await expect(page.getByTestId(/^audit-row-/)).toHaveCount(0);
});
