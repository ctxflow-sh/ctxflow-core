import postgres from "postgres";
import { afterAll, beforeAll, describe, expect, inject, it } from "vitest";
import {
  WINDOW,
  getJson,
  postTraces,
  startServer,
  type RunningServer,
} from "./harness.ts";
import { seedSession, seedTenant } from "./seed.ts";
import type { Page } from "../../shared/agent-read";
import type {
  AnalyticsActionCallPageBody,
  AnalyticsConversationSummaryBody,
} from "../../app/src/generated/api/types.gen";

let admin: postgres.Sql;
let server: RunningServer;

beforeAll(async () => {
  admin = postgres(inject("adminUrl"));
  server = await startServer();
});

afterAll(async () => {
  server?.process.kill("SIGTERM");
  await admin.end();
});

const T0 = 1_800_000_000_000n; // ms, 2027-01-15
const HOUR = 3_600_000n;

const attr = (key: string, value: string) => ({
  key,
  value: { stringValue: value },
});

/** One turn of `session` that declares `title` and makes one tool call, `hour` hours after T0. */
function turn(n: number, hour: number, session: string, title: string) {
  const hex = n.toString(16).padStart(2, "0");
  const identity = [
    attr("user.id", "alice"),
    attr("session.id", session),
    attr("ctxflow.conversation.title", title),
  ];
  const at = T0 + BigInt(hour) * HOUR;
  const ns = (ms: bigint) => String(ms * 1_000_000n);
  const span = (
    id: string,
    parent: string,
    name: string,
    from: bigint,
    to: bigint,
    attributes: ReturnType<typeof attr>[],
  ) => ({
    traceId: `${hex}${"ab".repeat(15)}`,
    spanId: `${hex}${id.padStart(14, "0")}`,
    parentSpanId: parent === "" ? "" : `${hex}${parent.padStart(14, "0")}`,
    name,
    kind: 1,
    startTimeUnixNano: ns(at + from),
    endTimeUnixNano: ns(at + to),
    attributes,
    status: { code: 0 },
  });
  return {
    resourceSpans: [
      {
        resource: { attributes: [attr("service.name", "title-agent")] },
        scopeSpans: [
          {
            scope: { name: "ctxflow-otel" },
            spans: [
              span("1", "", "agent.turn", 0n, 9000n, [
                ...identity,
                attr("ctxflow.agent.operation", "invoke"),
              ]),
              span("2", "1", "agent.tool_call", 1000n, 1800n, [
                ...identity,
                attr("ctxflow.tool.name", "lookup"),
                attr("ctxflow.tool.kind", "tool"),
                attr("ctxflow.tool.status", "OK"),
              ]),
            ],
          },
        ],
      },
    ],
  };
}

describe("conversation title on the conversations list and the actions calls (the title of the most recently received span wins)", () => {
  it("both screens show the title declared by the span received last (arrival order, not event time)", async () => {
    const t = await seedTenant(admin, "title-newest");
    const cookie = await seedSession(admin, t);
    const send = async (body: unknown) =>
      expect((await postTraces(server, t.secret, body)).status).toBe(200);

    // Conversation "in-order": the older title arrives first.
    await send(turn(1, 0, "conv-in-order", "Old title"));
    await send(turn(2, 1, "conv-in-order", "New title"));
    // Conversation "reversed": the title of the later event arrives first, the older one arrives last.
    await send(turn(3, 1, "conv-reversed", "New title"));
    await send(turn(4, 0, "conv-reversed", "Old title"));

    const env = `/api/v1/environments/${t.environmentId}`;
    const list = await getJson<Page<AnalyticsConversationSummaryBody>>(
      server,
      cookie,
      `${env}/conversations?${WINDOW}&limit=100`,
    );
    const calls = await getJson<AnalyticsActionCallPageBody>(
      server,
      cookie,
      `${env}/actions/calls?${WINDOW}&limit=100`,
    );

    const expected = {
      "conv-in-order": "New title",
      "conv-reversed": "Old title",
    } as const;
    for (const [key, title] of Object.entries(expected)) {
      const conversation = list.items.find((c) => c.key === key);
      expect(conversation, key).toBeDefined();
      expect(conversation?.title, `list title of ${key}`).toBe(title);
      const own = calls.items.filter((c) => c.conversationKey === key);
      // One call per turn, and every call shows the conversation's newest title.
      expect(own, key).toHaveLength(2);
      expect(
        own.map((c) => c.conversationTitle),
        `actions title of ${key}`,
      ).toEqual([title, title]);
      expect(own.every((c) => c.conversationRef === conversation?.ref)).toBe(
        true,
      );
    }
  }, 120_000);
});
