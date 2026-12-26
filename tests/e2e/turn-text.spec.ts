import { postTraces } from "./support/harness.ts";
import { environmentPath } from "./support/turns.ts";
import { expect, test } from "./fixtures.ts";

const attribute = (key: string, value: string) => ({
  key,
  value: { stringValue: value },
});

const message = (role: string, content: string) => ({
  role,
  parts: [{ type: "text", content }],
});

/** One agent turn per reason of a question that is not found, on data where nothing was cut. */
const CASES = [
  {
    reason: "answered",
    messages: [message("user", "What is X?"), message("assistant", "A letter")],
  },
  { reason: "no_person", messages: [message("system", "Be brief.")] },
  {
    reason: "no_role",
    messages: [{ parts: [{ type: "text", content: "What is X?" }] }],
  },
];

/** The notice of a value of which only the start was kept. */
const KEPT_NOTICE = /First .+ of .+ kept/;

function turnBody(traceId: string, session: string, messages: unknown[]) {
  const start = BigInt(Date.now() - 60_000) * 1_000_000n;
  return {
    resourceSpans: [
      {
        resource: { attributes: [attribute("service.name", "turn-text")] },
        scopeSpans: [
          {
            scope: { name: "turn-text.e2e" },
            spans: [
              {
                traceId,
                spanId: traceId.slice(0, 16),
                name: "agent",
                kind: 1,
                startTimeUnixNano: String(start),
                endTimeUnixNano: String(start + 500_000_000n),
                status: { code: 1 },
                attributes: [
                  attribute("openinference.span.kind", "AGENT"),
                  attribute("session.id", session),
                  attribute("gen_ai.input.messages", JSON.stringify(messages)),
                  attribute("output.value", "The reply"),
                ],
              },
            ],
          },
        ],
      },
    ],
  };
}

test("a turn with no question says why in Chat and Detail, with no kept-size notice", async ({
  page,
  context,
  baseURL,
  seed,
  admin,
}) => {
  const tenant = await seed.emptyTenant("turn-text");
  const server = { baseUrl: baseURL ?? "" };
  for (const [i, c] of CASES.entries()) {
    const res = await postTraces(
      server,
      tenant.secret,
      turnBody(`${i + 1}`.repeat(32), `session-${c.reason}`, c.messages),
    );
    expect(res.status).toBe(200);
  }
  await seed.signIn(context, tenant);

  const lines: string[] = [];
  for (const [i, c] of CASES.entries()) {
    await test.step(c.reason, async () => {
      // The span rows catch up on read, so the conversation can take a moment to show.
      const conversation = async () => {
        await page.goto(`${environmentPath(tenant)}/conversations`);
        const [row] = await admin<{ ref: string; trace: string }[]>`
          select conversation_ref as ref, trace_id as trace from span
          where environment_id = ${tenant.environmentId}
            and trace_id = ${`${i + 1}`.repeat(32)}`;
        return row;
      };
      await expect.poll(async () => (await conversation())?.ref).toBeTruthy();
      const row = await conversation();
      const url = `${environmentPath(tenant)}/conversations/${row?.ref}`;

      await page.goto(url);
      const turn = page.locator(
        `[data-testid="chat-turn"][data-trace="${row?.trace}"]`,
      );
      await expect(turn).toBeVisible();
      const line = turn.getByTestId("turn-text-reason");
      await expect(line).toHaveCount(1);
      await expect(line).toBeVisible();
      await expect(turn).not.toContainText(KEPT_NOTICE);
      const chatLine = await line.innerText();

      await page.goto(`${url}?view=detail`);
      const question = page.getByTestId("turn-qa").getByTestId("turn-question");
      const detailLine = question.getByTestId("turn-text-reason");
      await expect(detailLine).toHaveCount(1);
      await expect(detailLine).toBeVisible();
      await expect(question.getByTestId("turn-qa-truncated")).toHaveCount(0);
      // Chat and Detail give the same reason line for the same turn.
      await expect(detailLine).toHaveText(chatLine);
      lines.push(chatLine);
    });
  }
  // Each reason has a line of its own.
  expect(new Set(lines).size).toBe(CASES.length);
});
