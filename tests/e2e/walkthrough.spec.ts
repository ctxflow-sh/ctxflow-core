import { expect, test } from "./fixtures.ts";

/** Conversation of the `ctxobs` spike fixture: turn 1 retrieves 3 chunks, turn 2 calls `write_note`. */
const CONVERSATION_KEY = "fb2f01c6-52f2-422d-9fe3-ec88c544abfa";

test("a user walks from the app entry to the timeline of a turn", async ({
  page,
  context,
  seed,
  admin,
}) => {
  test.setTimeout(240_000);
  const tenant = await seed.ingestedTenant("ctxobs");
  await seed.signIn(context, tenant);

  // Links use the stable `ref` of the conversation and the turns, not the row ids (a replay
  // gives the rows new ids): the SQL reads the refs, and the ids only find the chunks.
  const { conversation, first, second, refs } =
    await test.step("5-5 refs of the conversation and its turns", async () => {
      const [conversation] = await admin<{ id: string; ref: string }[]>`
      select id::text, ref from conversation
      where environment_id = ${tenant.environmentId} and conversation_key = ${CONVERSATION_KEY}`;
      const turns = await admin<{ id: string; ref: string; seq: number }[]>`
      select t.id::text, t.ref, t.seq from turn t
      where t.conversation_id = ${conversation?.id ?? "0"} order by t.seq`;
      const [first, second] = turns;
      expect(turns).toHaveLength(2);
      const refs = (
        await admin<{ item_ref: string }[]>`
        select i.item_ref from context_item i join tool_call c on c.id = i.tool_call_id
        where c.turn_id = ${first?.id ?? "0"} order by i.rank`
      ).map((r) => r.item_ref);
      expect(refs).toHaveLength(3);
      return { conversation, first, second, refs };
    });

  // Entry, as a new user would find it: the sidebar, then the project, then the environment.
  await page.goto("/");
  await page.getByTestId("nav-projects").click();
  await page.getByTestId("project-row-ctxobs").getByRole("link").click();
  await page.getByTestId("env-view-prod-conversations").click();

  // The 12 conversations of the fixture, newest first; open the one with a retrieval and a tool.
  await expect(page.getByTestId("conversation-list")).toBeVisible();
  await expect(page.getByTestId("conversation-row")).toHaveCount(12);
  const row = page.locator(
    `[data-testid="conversation-row"][data-conversation-ref="${conversation?.ref}"]`,
  );

  // The row is named by its first document (spec 5-1 section 7: turns that retrieved it, first
  // retrieval, `source_id`), never by the conversation key.
  await test.step("5-1 derived name of the conversation", async () => {
    const [firstDocument] = await admin<{ source_id: string }[]>`
      select nullif(i.declared_c1 ->> 'ctxflow.source_id', '') as source_id
      from context_item i
      join tool_call c on c.id = i.tool_call_id
      join turn t on t.id = c.turn_id
      where t.conversation_id = ${conversation?.id ?? "0"}
        and nullif(i.declared_c1 ->> 'ctxflow.source_id', '') is not null
      group by 1
      order by count(distinct t.id) desc, min(coalesce(c.started_at, t.started_at)) asc nulls last, 1 asc
      limit 1`;
    expect(firstDocument?.source_id).toBeTruthy();
    const name = row.getByTestId("conversation-name");
    await expect(name).toContainText(firstDocument?.source_id ?? "");
    await expect(name).not.toContainText(CONVERSATION_KEY);
  });
  await row.getByTestId("conversation-link").click();

  // The conversation opens on its first turn: one retrieval step with its 3 chunks.
  await expect(page).toHaveURL(new RegExp(`/turns/${first?.ref}$`));
  await expect(page.getByTestId(`turn-tab-${first?.ref}`)).toHaveAttribute(
    "aria-current",
    "step",
  );
  await page.getByTestId("answer-info").click();
  await expect(page.getByRole("dialog")).toContainText("82,207 tokens in");
  await page.keyboard.press("Escape");
  await expect(page.getByTestId("answer-tokens")).toHaveText("196 tokens");
  const context_ = page.getByTestId("turn-context");
  await expect(context_).toContainText("search_docs");
  await expect(context_.getByTestId("chunk-row")).toHaveCount(3);
  for (const ref of refs) {
    await expect(
      context_.locator(`[data-testid="chunk-row"][data-ref="${ref}"]`),
    ).toBeVisible();
  }

  // The next turn, through the tabs: a tool call and no chunks.
  await page.getByTestId(`turn-tab-${second?.ref}`).click();
  await expect(page).toHaveURL(new RegExp(`/turns/${second?.ref}$`));
  const tools = page.getByTestId("turn-tools");
  await expect(tools.getByTestId("call-row")).toHaveCount(1);
  await expect(tools).toContainText("write_note");
  // A call that went well carries no status mark: only a failed one does.
  await expect(tools.getByTestId("call-row")).toHaveAttribute(
    "data-status",
    "ok",
  );
  await expect(tools.getByTestId("call-status")).toHaveText("");
  await expect(page.getByTestId("chunk-row")).toHaveCount(0);

  // The way back keeps the list.
  await page.getByTestId("back-to-conversations").click();
  await expect(page.getByTestId("conversation-row")).toHaveCount(12);
});
