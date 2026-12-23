import { expect, type Locator, type Page } from "@playwright/test";
import type { Tenant } from "./seed.ts";

/** The path of the environment of `tenant` in the web app. */
export const environmentPath = (tenant: Tenant) =>
  `/projects/${tenant.projectId}/environments/${tenant.environmentId}`;

/** A turn found in the web app: where its conversation links to, the URL it opens and its trace id. */
export interface OpenedTurn {
  conversationPath: string;
  url: string;
  traceId: string;
}

/**
 * Opens the conversation at `index` of the list, as a person does: it opens in Chat, where the
 * first answer is the one selected, and that turn is returned.
 */
export async function openTurn(
  page: Page,
  tenant: Tenant,
  index: number,
): Promise<OpenedTurn> {
  await page.goto(`${environmentPath(tenant)}/conversations`);
  const link = page.getByTestId("conversation-link").nth(index);
  const conversationPath = (await link.getAttribute("href")) ?? "";
  await link.click();
  const turn = page.getByTestId("chat-turn").first();
  await expect(turn.getByTestId("chat-answer")).toHaveAttribute(
    "aria-current",
    "true",
  );
  const traceId = (await turn.getAttribute("data-trace")) ?? "";
  return { conversationPath, url: page.url(), traceId };
}

/**
 * Opens "All scores and history" of the answer selected in the side panel of Chat and returns the
 * list of its scores, those of every author.
 */
export async function openAllScores(page: Page): Promise<Locator> {
  const answer = page.getByTestId("chat-answer-scores");
  await answer.getByTestId("chat-all-scores-toggle").click();
  return answer.getByTestId("turn-scores");
}
