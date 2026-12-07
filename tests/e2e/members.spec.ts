import { randomUUID } from "node:crypto";
import { expect, test } from "./fixtures.ts";

test("the keyboard promotes a member to owner through a confirmation that stays open", async ({
  page,
  context,
  seed,
  admin,
}) => {
  const tenant = await seed.emptyTenant("members");
  await seed.signIn(context, tenant);
  const id = randomUUID();
  const email = `teammate-${id}@example.test`;
  await admin`insert into "user" (id, name, email, email_verified) values (${`usr-${id}`}, 'teammate', ${email}, true)`;
  await admin`insert into member (id, organization_id, user_id, role, created_at) values (${`mem-${id}`}, ${tenant.tenantId}, ${`usr-${id}`}, 'member', now())`;

  await page.goto("/members");
  const select = page.getByTestId(`role-select-${email}`);
  // Retried until the page has hydrated: a key pressed before that opens nothing.
  await expect(async () => {
    await select.focus();
    await select.press("Enter");
    await expect(page.getByRole("listbox")).toBeVisible({ timeout: 1000 });
  }).toPass();
  // The list focuses its selected option once it is placed; arrows pressed earlier are lost.
  await expect(page.getByTestId(`role-option-${email}-member`)).toBeFocused();
  await page.keyboard.press("ArrowUp");
  await expect(page.getByTestId(`role-option-${email}-admin`)).toBeFocused();
  await page.keyboard.press("ArrowUp");
  await expect(page.getByTestId(`role-option-${email}-owner`)).toBeFocused();
  await page.keyboard.press("Enter");

  const dialog = page.getByTestId("member-confirm-dialog");
  await expect(dialog).toBeVisible();
  await expect(dialog).toHaveAttribute("role", "alertdialog");
  // It used to close again after about 200 ms, when the select returned focus to its trigger.
  await page.waitForTimeout(800);
  await expect(dialog).toBeVisible();
  await expect(dialog.locator(":focus")).toHaveCount(1);

  await page.getByTestId("member-confirm-submit").click();
  await expect(dialog).toBeHidden();
  await expect(select).toContainText("owner");
  await expect(select).toBeFocused();
  const [row] = await admin<{ role: string }[]>`
    select role from member where id = ${`mem-${id}`}`;
  expect(row?.role).toBe("owner");
});
