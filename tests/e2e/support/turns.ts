import { expect, type Page } from "@playwright/test";
import type { Tenant } from "./seed.ts";

/** The path of the environment of `tenant` in the web app. */
export const environmentPath = (tenant: Tenant) =>
  `/projects/${tenant.projectId}/environments/${tenant.environmentId}`;

/** A turn found in the web app: where its conversation links to, its own URL and its trace id. */
export interface OpenedTurn {
  conversationPath: string;
  url: string;
  traceId: string;
}

/** Opens the turn of the conversation at `index` of the list, as a person does. */
export async function openTurn(
  page: Page,
  tenant: Tenant,
  index: number,
): Promise<OpenedTurn> {
  await page.goto(`${environmentPath(tenant)}/conversations`);
  const link = page.getByTestId("conversation-link").nth(index);
  const conversationPath = (await link.getAttribute("href")) ?? "";
  await link.click();
  await expect(page).toHaveURL(/[?&]turn=/);
  const url = page.url();
  const turn = new URL(url).searchParams.get("turn") ?? "";
  return { conversationPath, url, traceId: turn.split("-")[0] ?? "" };
}
