import type { Locator, Page } from "@playwright/test";
import { shiftFixtureToNow } from "./support/harness.ts";
import type { Tenant } from "./support/seed.ts";
import { environmentPath, openAllScores, openTurn } from "./support/turns.ts";
import { expect, test } from "./fixtures.ts";

/** Sends one score as the customer's application does, with the ingest key. */
async function sendScore(
  baseUrl: string,
  tenant: Tenant,
  score: Record<string, unknown>,
): Promise<void> {
  const res = await fetch(`${baseUrl}/v1/scores`, {
    method: "POST",
    headers: {
      "content-type": "application/json",
      authorization: `Bearer ${tenant.secret}`,
    },
    body: JSON.stringify({ scores: [score] }),
  });
  expect(await res.json()).toEqual({ accepted: 1, errors: [] });
}

async function choose(page: Page, select: Locator, option: string) {
  await select.click();
  await page.getByRole("option", { name: option, exact: true }).click();
}

test("a score of the customer's application shows on its turn and filters the conversations", async ({
  page,
  context,
  seed,
  baseURL,
}) => {
  const tenant = await seed.ingestedTenant("ctxobs", {
    transform: shiftFixtureToNow,
  });
  await seed.signIn(context, tenant);
  const disliked = await openTurn(page, tenant, 0);
  const liked = await openTurn(page, tenant, 1);
  const otherSource = await openTurn(page, tenant, 2);

  const server = baseURL ?? "";
  await sendScore(server, tenant, {
    traceId: disliked.traceId,
    field: "rating",
    like: false,
    comment: "It quoted the old policy",
  });
  // Same field with another value, and same value from another source: the filter must leave both out.
  await sendScore(server, tenant, {
    traceId: liked.traceId,
    field: "rating",
    like: true,
  });
  await sendScore(server, tenant, {
    traceId: otherSource.traceId,
    field: "rating",
    like: false,
    source: "api",
  });

  // The side panel of Chat lists the score with its source, value and comment.
  await page.goto(disliked.url);
  const row = (await openAllScores(page)).getByTestId("score-row");
  await expect(row).toHaveCount(1);
  await expect(row).toHaveAttribute("data-source", "end_user");
  await expect(row).toHaveAttribute("data-field", "rating");
  await expect(row.getByTestId("score-value")).toHaveText("Dislike");
  await expect(row.getByTestId("score-author")).toHaveText("End user");
  await expect(row.getByTestId("score-comment")).toHaveText(
    "It quoted the old policy",
  );

  // The tab Scores of the conversation shows it on its answer.
  await page.getByTestId("conversation-tab-scores").click();
  const scored = page
    .getByTestId("scores-answer")
    .and(page.locator(`[data-turn^="${disliked.traceId}-"]`))
    .locator('[data-testid="score-by-author"][data-source="end_user"]');
  await expect(scored.getByTestId("score-value")).toHaveText("Dislike");
  await expect(scored.getByTestId("score-author")).toHaveText("End user");

  // The old view has no tab for scores any more.
  await page.getByTestId("conversation-tab-detail").click();
  await expect(page.getByTestId("panel-tab-timeline")).toBeVisible();
  await expect(page.getByTestId("panel-tab-scores")).toHaveCount(0);

  // Filter by field, source and value: only the matching conversation is left.
  await page.goto(`${environmentPath(tenant)}/conversations`);
  const rows = page.getByTestId("conversation-row");
  await expect(rows.nth(2)).toBeVisible();
  await page.getByTestId("score-filter-open").click();
  await choose(page, page.getByTestId("score-filter-field"), "rating");
  await choose(page, page.getByTestId("score-filter-source"), "End user");
  await choose(page, page.getByTestId("score-filter-like"), "Dislike");
  await page.getByTestId("score-filter-apply").click();

  const expectOnlyDisliked = async () => {
    await expect(page.getByTestId("filter-chip-score")).toBeVisible();
    await expect(rows).toHaveCount(1);
    await expect(rows.getByTestId("conversation-link")).toHaveAttribute(
      "href",
      disliked.conversationPath,
    );
  };
  await expectOnlyDisliked();
  await page.reload();
  await expectOnlyDisliked();
});

test("annotation follows the fields of the project and keeps the history of a correction", async ({
  page,
  context,
  seed,
}) => {
  const tenant = await seed.ingestedTenant("ctxobs", {
    transform: shiftFixtureToNow,
  });
  await seed.signIn(context, tenant, undefined, "admin");

  // An admin adds a number field and removes another one.
  await page.goto(`/projects/${tenant.projectId}/settings/evals`);
  const fieldRow = (name: string) =>
    page.locator(`[data-testid="score-field-row"][data-field="${name}"]`);
  await expect(fieldRow("groundedness")).toBeVisible();
  await page.getByTestId("score-field-add").click();
  await page.getByTestId("score-field-name").fill("completeness");
  await page
    .getByTestId("score-field-description")
    .fill("Does it answer the whole question?");
  await page.getByTestId("score-field-type-number").click();
  await page.getByTestId("score-field-save").click();
  await expect(fieldRow("completeness")).toBeVisible();
  await fieldRow("groundedness").getByTestId("score-field-remove").click();
  await page.getByTestId("score-field-remove-submit").click();
  await expect(fieldRow("groundedness")).toHaveCount(0);

  // A member annotates a turn: the form offers the new field and not the removed one.
  await context.clearCookies();
  await seed.signIn(context, tenant, undefined, "member");
  const turn = await openTurn(page, tenant, 0);
  const panel = page.getByTestId("chat-answer-scores");
  const form = panel.getByTestId("annotation-form");
  const input = (name: string) =>
    form.locator(`[data-testid="annotation-field"][data-field="${name}"]`);
  await expect(input("completeness")).toBeVisible();
  await expect(input("completeness")).toContainText(
    "Does it answer the whole question?",
  );
  await expect(input("groundedness")).toHaveCount(0);

  const like = input("rating").getByTestId("annotation-like");
  const slider = input("completeness").getByTestId("annotation-number");
  const notes = input("notes").getByTestId("annotation-text");
  /** Saves the form, with `completeness` as written under the answer, once the server takes it. */
  const save = async (completeness: string) => {
    const saved = page.waitForResponse(
      (res) =>
        res.request().method() === "POST" && res.url().endsWith("/scores"),
    );
    await page.getByTestId("annotation-save").click();
    expect((await saved).ok()).toBe(true);
    // The person sees what was saved, under the answer it was given to.
    await expect(
      page
        .getByTestId("chat-turn")
        .and(page.locator(`[data-trace="${turn.traceId}"]`))
        .getByTestId("chat-own-scores"),
    ).toContainText(`completeness ${completeness}`);
  };
  await like.click();
  await slider.fill("0.8");
  await notes.fill("Misses the exceptions");
  await save("0.80");
  // Saving moves on to the next answer of the conversation.
  await expect(panel).not.toHaveAttribute("data-trace", turn.traceId);

  const scores = panel.getByTestId("turn-scores");
  const scoreRow = (name: string) =>
    scores.locator(`[data-testid="score-row"][data-field="${name}"]`);
  const expectSaved = async (completeness: string) => {
    await page.reload();
    await expect(panel).toHaveAttribute("data-trace", turn.traceId);
    await expect(like).toHaveAttribute("aria-pressed", "true");
    await expect(slider).toHaveValue(completeness);
    await expect(notes).toHaveValue("Misses the exceptions");
    await openAllScores(page);
    await expect(scoreRow("completeness")).toHaveCount(1);
    await expect(scoreRow("completeness")).toHaveAttribute(
      "data-source",
      "human",
    );
    await expect(
      scoreRow("completeness").getByTestId("score-value"),
    ).toContainText(completeness);
    await expect(scoreRow("rating").getByTestId("score-value")).toHaveText(
      "Like",
    );
    await expect(scoreRow("notes")).toContainText("Misses the exceptions");
    // A field left empty stays without a score.
    await expect(scoreRow("correctness")).toHaveCount(0);
  };
  await expectSaved("0.8");

  // Correcting one value keeps the earlier one in its history.
  await slider.fill("0.3");
  await save("0.30");
  await expectSaved("0.3");
  const history = scores.getByTestId("score-history-toggle");
  await expect(history).toHaveCount(1);
  await history.click();
  await expect(scores.getByTestId("score-history-row").last()).toContainText(
    "0.8",
  );
});
