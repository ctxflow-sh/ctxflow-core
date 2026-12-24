import { randomBytes } from "node:crypto";
import { postTraces } from "./support/harness.ts";
import type { Tenant } from "./support/seed.ts";
import { openTurn } from "./support/turns.ts";
import { expect, test } from "./fixtures.ts";

const text = (key: string, value: string) => ({
  key,
  value: { stringValue: value },
});

const count = (key: string, value: number) => ({
  key,
  value: { intValue: String(value) },
});

/** One turn of a conversation that ends now, with one call of model-x: 1,000 input and 100 output tokens. */
async function sendTurn(baseUrl: string, tenant: Tenant): Promise<void> {
  const traceId = randomBytes(16).toString("hex");
  const agentId = randomBytes(8).toString("hex");
  const endMs = Date.now();
  const nanos = (ms: number) => String(BigInt(ms) * 1_000_000n);
  const span = (name: string, spanId: string, attributes: object[]) => ({
    traceId,
    spanId,
    name,
    kind: 1,
    startTimeUnixNano: nanos(endMs - 1000),
    endTimeUnixNano: nanos(endMs),
    attributes,
  });
  const res = await postTraces({ baseUrl }, tenant.secret, {
    resourceSpans: [
      {
        resource: { attributes: [text("service.name", "e2e-cost")] },
        scopeSpans: [
          {
            scope: { name: "e2e" },
            spans: [
              span("agent", agentId, [
                text("openinference.span.kind", "AGENT"),
                text("session.id", "cost-chat"),
                text("input.value", "What does it cost?"),
                text("output.value", "Let me check."),
              ]),
              {
                ...span("chat model-x", randomBytes(8).toString("hex"), [
                  text("gen_ai.operation.name", "chat"),
                  text("gen_ai.provider.name", "openai"),
                  text("gen_ai.request.model", "model-x"),
                  count("gen_ai.usage.input_tokens", 1000),
                  count("gen_ai.usage.output_tokens", 100),
                ]),
                parentSpanId: agentId,
              },
            ],
          },
        ],
      },
    ],
  });
  expect(res.status).toBe(200);
}

test("a turn with no cost gets one from the price its admin adds", async ({
  page,
  context,
  seed,
  baseURL,
}) => {
  const tenant = await seed.emptyTenant("model-prices");
  await seed.signIn(context, tenant, undefined, "admin");
  await sendTurn(baseURL ?? "", tenant);

  await openTurn(page, tenant, 0);
  await page.getByTestId("conversation-tab-detail").click();
  const cost = page.getByTestId("turn-cost");
  await expect(cost).toContainText("Cost not available");
  const turnUrl = page.url();

  // The form opens with the model of the turn already written.
  await page.getByTestId("turn-cost-about").click();
  await page.getByTestId("turn-cost-price-link").click();
  await expect(page.getByTestId("model-price-dialog")).toBeVisible();
  await expect(page.getByTestId("model-price-model")).toHaveValue("model-x");
  await expect(page.getByTestId("model-price-provider")).toHaveText(
    "Any provider",
  );

  await page.getByTestId("model-price-input").fill("2");
  await page.getByTestId("model-price-output").fill("10");
  await page.getByTestId("model-price-submit").click();
  await expect(page.getByTestId("model-price-notice")).toBeVisible();

  // Back on the same turn: 1,000 x $2 + 100 x $10 per 1M tokens.
  await page.getByTestId("model-price-back").click();
  await expect(page).toHaveURL(turnUrl);
  await expect(cost).toContainText("$0.0030");
  await page.getByTestId("turn-cost-about").click();
  await expect(page.getByTestId("turn-cost-source")).toContainText(
    "Your price",
  );
  await page.keyboard.press("Escape");

  await page.getByTestId("conversation-tab-chat").click();
  await expect(page.getByTestId("chat-cost")).toContainText("$0.0030");
});
