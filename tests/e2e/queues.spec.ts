import type { Page } from "@playwright/test";
import { shiftFixtureToNow } from "./support/harness.ts";
import { environmentPath, openAllScores, openTurn } from "./support/turns.ts";
import { expect, test } from "./fixtures.ts";

/** Presses Tab (or Shift+Tab) until the focus is on the element with `testId`. */
async function tabTo(page: Page, testId: string, key = "Tab"): Promise<void> {
  const target = page.getByTestId(testId);
  for (let presses = 0; presses < 80; presses++) {
    if (await target.evaluate((el) => el === document.activeElement)) return;
    await page.keyboard.press(key);
  }
  await expect(target).toBeFocused();
}

/** Sets the focused 0 to 1 control to `steps` steps of 0.05 above zero. */
async function setNumber(page: Page, steps: number): Promise<void> {
  await page.keyboard.press("Home");
  for (let step = 0; step < steps; step++) {
    await page.keyboard.press("ArrowRight");
  }
}

test("a person completes the conversations of a queue with the keyboard and does not see the scores of others before finishing each", async ({
  page,
  context,
  seed,
  admin,
  baseURL,
}) => {
  const tenant = await seed.ingestedTenant("ctxobs", {
    transform: shiftFixtureToNow,
  });
  const api = `/api/v1${environmentPath(tenant)}`;
  const headers = { origin: baseURL ?? "" };

  /** Signs in a member of the tenant with the given name, in place of who was signed in. */
  const signInAs = async (name: string) => {
    const email = `${name.replace(" ", ".")}-${tenant.tenantId}@example.test`;
    await context.clearCookies();
    await seed.signIn(context, tenant, email.toLowerCase(), "member");
    await admin`update "user" set name = ${name} where email = ${email.toLowerCase()}`;
  };

  // Another person scores a turn of one of the two conversations.
  await signInAs("Otto Other");
  const first = await openTurn(page, tenant, 0);
  const second = await openTurn(page, tenant, 1);
  const otherNote = "Otto thinks the policy is outdated";
  const otherScores = await page.request.post(`${api}/scores`, {
    headers,
    data: {
      traceId: second.traceId,
      scores: [
        { field: "rating", like: false },
        { field: "correctness", number: 0.15 },
        { field: "notes", text: otherNote },
      ],
    },
  });
  expect(otherScores.ok()).toBe(true);

  // A queue with one turn of each conversation and the fields rating, correctness and notes.
  await signInAs("Ana Reviewer");
  const configs = (await (
    await page.request.get(`/api/v1/projects/${tenant.projectId}/score-configs`)
  ).json()) as { id: string; name: string }[];
  const created = await page.request.post(`${api}/annotation-queues`, {
    headers,
    data: {
      name: "Weekly review",
      fieldIds: configs
        .filter((c) => ["rating", "correctness", "notes"].includes(c.name))
        .map((c) => c.id),
    },
  });
  expect(created.ok()).toBe(true);
  const queue = (await created.json()) as { id: string };
  const added = await page.request.post(
    `${api}/annotation-queues/${queue.id}/items`,
    { headers, data: { traceIds: [first.traceId, second.traceId] } },
  );
  expect(await added.json()).toMatchObject({ added: 2, leftOut: 0 });

  // From here to the last "Done", the keyboard only.
  await page.goto(`${environmentPath(tenant)}/evals/queues`);
  await expect(page.getByTestId("queue-open")).toBeVisible();
  await tabTo(page, "queue-open");
  await page.keyboard.press("Enter");

  const panel = page.getByTestId("chat-answer-scores");
  const field = (name: string) =>
    panel.locator(`[data-testid="annotation-field"][data-field="${name}"]`);
  const like = field("rating").getByTestId("annotation-like");
  const dislike = field("rating").getByTestId("annotation-dislike");
  const slider = field("correctness").getByTestId("annotation-number");
  const notes = field("notes").getByTestId("annotation-text");
  const open = page.getByTestId("queue-conversation");
  const progress = page.getByTestId("queue-progress");

  /** What the person gives to the queued turn of each conversation, by trace id. */
  const answers = new Map([
    [
      first.traceId,
      { key: "1", rating: "Like", steps: 16, number: "0.8", note: "Clear" },
    ],
    [
      second.traceId,
      { key: "2", rating: "Dislike", steps: 7, number: "0.35", note: "Vague" },
    ],
  ]);
  const seen: string[] = [];

  /** Asserts that the page shows nothing that the other person gave to the turn. */
  const expectOtherHidden = async () => {
    const body = page.locator("body");
    await expect(body).not.toContainText(otherNote);
    await expect(body).not.toContainText("0.15");
    await expect(body).not.toContainText("Otto Other");
    await expect(page.getByTestId("chat-all-scores")).toHaveCount(0);
  };

  for (const position of [0, 1]) {
    await expect(progress).toContainText(`${position} of 2 conversations done`);
    // The queued answer is the one selected.
    const queued = page.getByTestId("chat-turn").filter({
      has: page.locator('[data-testid="chat-answer"][aria-current="true"]'),
    });
    if (position === 1) {
      await expect(queued).not.toHaveAttribute("data-trace", seen[0] ?? "");
    }
    const traceId = (await queued.getAttribute("data-trace")) ?? "";
    const answer = answers.get(traceId);
    if (answer === undefined) throw new Error(`unknown turn ${traceId}`);
    seen.push(traceId);
    await expect(panel).toHaveAttribute("data-trace", traceId);

    // The keys count only once the text of the turn is on the page.
    await expect(queued.getByTestId("chat-question")).toContainText(
      "No text received",
    );

    // The form is empty, and nothing of the other person is on the page.
    await expect(like).toHaveAttribute("aria-pressed", "false");
    await expect(dislike).toHaveAttribute("aria-pressed", "false");
    await expect(slider).toHaveAttribute("aria-valuetext", "Not set");
    await expect(notes).toHaveValue("");
    if (traceId === second.traceId) await expectOtherHidden();

    await page.keyboard.press(answer.key);
    await expect(answer.key === "1" ? like : dislike).toHaveAttribute(
      "aria-pressed",
      "true",
    );
    await tabTo(page, "annotation-number");
    await setNumber(page, answer.steps);
    await expect(slider).toHaveValue(answer.number);
    await tabTo(page, "annotation-text");
    await page.keyboard.type(answer.note);
    await expect(notes).toHaveValue(answer.note);

    const saved = page.waitForResponse(
      (res) =>
        res.request().method() === "POST" && res.url().endsWith("/scores"),
    );
    if (position === 0) {
      // From a text box.
      await page.keyboard.press("Control+Enter");
    } else {
      await tabTo(page, "annotation-number", "Shift+Tab");
      await page.keyboard.press("Enter");
    }
    expect((await saved).ok()).toBe(true);
    // The person is told that the annotation was saved.
    await expect(page.getByTestId("annotation-notice")).not.toBeEmpty();

    // Saving does not close the turn: after a reload the conversation is still the open one, with
    // its values, and still without those of others.
    const conversation = (await open.getAttribute("data-conversation")) ?? "";
    await page.reload();
    await expect(open).toHaveAttribute("data-conversation", conversation);
    await expect(progress).toContainText(`${position} of 2 conversations done`);
    await expect(notes).toHaveValue(answer.note);
    await expect(slider).toHaveValue(answer.number);
    if (traceId === second.traceId) await expectOtherHidden();

    // "Done" finishes the conversation.
    await tabTo(page, "queue-done");
    await page.keyboard.press("Enter");
  }

  await expect(progress).toContainText("2 of 2 conversations done");
  // The queue is at its end: it says so, and no panel is left open.
  await expect(page.getByTestId("queue-empty")).toBeVisible();
  await expect(panel).toHaveCount(0);

  // Each turn shows the values, with this person as their author.
  for (const turn of [first, second]) {
    const answer = answers.get(turn.traceId);
    if (answer === undefined) throw new Error(`unknown turn ${turn.traceId}`);
    await page.goto(turn.url);
    const rows = (await openAllScores(page)).getByTestId("score-row");
    const own = (name: string) =>
      rows.and(page.locator(`[data-field="${name}"]`)).filter({
        has: page
          .getByTestId("score-author")
          .filter({ hasText: "Ana Reviewer" }),
      });
    await expect(own("rating").getByTestId("score-value")).toHaveText(
      answer.rating,
    );
    await expect(own("correctness").getByTestId("score-value")).toContainText(
      answer.number,
    );
    await expect(own("notes")).toContainText(answer.note);
  }

  // The counts of the queue, after a reload.
  await page.goto(`${environmentPath(tenant)}/evals/queues`);
  await page.reload();
  await expect(page.getByTestId("queue-counts")).toHaveText(
    "0 pending · 2 done · 0 skipped",
  );
});
