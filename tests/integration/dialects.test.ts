import postgres from "postgres";
import { afterAll, beforeAll, describe, expect, inject, it } from "vitest";
import { startServer, type RunningServer } from "./harness.ts";
import { ingestTrace, readTurn, type SpanSpec } from "./spans-body.ts";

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

const ROOT = "a000000000000001";

describe("OTel GenAI usage names", () => {
  it("maps cache_creation and cache_write input tokens to the cache write column", async () => {
    const llm = (id: string, usage: string): SpanSpec => ({
      id,
      parent: ROOT,
      name: "chat gpt-4o",
      scope: "genai",
      from: 100,
      to: 900,
      attrs: {
        "gen_ai.operation.name": "chat",
        "gen_ai.request.model": "gpt-4o",
        "gen_ai.usage.input_tokens": 50,
        [usage]: 7,
      },
    });
    const read = await ingestTrace(
      admin,
      server,
      "dialect-cache-write",
      "c1c1c1c1c1c1c1c1c1c1c1c1c1c1c1c1",
      [
        {
          id: ROOT,
          name: "invoke_agent",
          scope: "genai",
          from: 0,
          to: 1_000,
          attrs: {
            "gen_ai.operation.name": "invoke_agent",
            "gen_ai.agent.name": "cache-agent",
          },
        },
        llm("b000000000000001", "gen_ai.usage.cache_creation.input_tokens"),
        llm("b000000000000002", "gen_ai.usage.cache_write.input_tokens"),
      ],
    );
    const rows = await admin<{ span_id: string; written: string | null }[]>`
      select span_id, llm_tokens_cache_write::text as written from span
      where environment_id = ${read.tenant.environmentId} and llm_operation is not null
      order by span_id`;
    expect(rows.map((r) => [r.span_id, r.written])).toEqual([
      ["b000000000000001", "7"],
      ["b000000000000002", "7"],
    ]);
  });
});

describe("Vercel AI SDK telemetry (ai.* attributes)", () => {
  it("gives the model, the tokens once and the tool call of a generateText with a tool", async () => {
    const step = (
      id: string,
      from: number,
      to: number,
      usage: Record<string, number>,
    ): SpanSpec => ({
      id,
      parent: ROOT,
      name: "ai.generateText.doGenerate",
      scope: "ai",
      from,
      to,
      attrs: {
        "ai.operationId": "ai.generateText.doGenerate",
        "ai.model.provider": "openai.chat",
        "ai.model.id": "gpt-4o",
        "ai.response.model": "gpt-4o-2024-08-06",
        "ai.response.finishReason": "stop",
        ...usage,
      },
    });
    const read = await ingestTrace(
      admin,
      server,
      "dialect-vercel-ai",
      "c2c2c2c2c2c2c2c2c2c2c2c2c2c2c2c2",
      [
        {
          id: ROOT,
          name: "ai.generateText",
          scope: "ai",
          from: 0,
          to: 3_000,
          attrs: {
            "ai.operationId": "ai.generateText",
            "ai.model.provider": "openai.chat",
            "ai.model.id": "gpt-4o",
            // The outer span reports the total of its steps.
            "ai.usage.inputTokens": 100,
            "ai.usage.outputTokens": 30,
          },
        },
        step("b000000000000001", 100, 900, {
          "ai.usage.inputTokens": 60,
          "ai.usage.outputTokens": 10,
          "ai.usage.inputTokenDetails.cacheReadTokens": 20,
          "ai.usage.inputTokenDetails.cacheWriteTokens": 5,
        }),
        {
          id: "b000000000000002",
          parent: ROOT,
          name: "ai.toolCall",
          scope: "ai",
          from: 1_000,
          to: 1_500,
          attrs: {
            "ai.operationId": "ai.toolCall",
            "ai.toolCall.name": "weather",
            "ai.toolCall.id": "call_1",
          },
        },
        // The older names of the usage (before `inputTokens`).
        step("b000000000000003", 1_600, 2_800, {
          "ai.usage.promptTokens": 40,
          "ai.usage.completionTokens": 20,
        }),
      ],
      "ai-app",
    );
    const turn = await readTurn(server, read);
    expect([turn.tokensIn, turn.tokensOut, turn.model]).toEqual([
      100,
      30,
      "gpt-4o-2024-08-06",
    ]);
    expect(
      turn.toolCalls.map((c) => [c.toolName, c.kind, c.pairId, c.tool]),
    ).toEqual([["weather", "tool", "call_1", true]]);
    const llm = await admin<
      {
        span_id: string;
        cache_read: string | null;
        cache_write: string | null;
      }[]
    >`
      select span_id, llm_tokens_cache_read::text as cache_read, llm_tokens_cache_write::text as cache_write
      from span where environment_id = ${read.tenant.environmentId} and llm_operation is not null
      order by span_id`;
    // Only the two model calls are LLM spans: the outer span is not counted again.
    expect(llm.map((r) => [r.span_id, r.cache_read, r.cache_write])).toEqual([
      ["b000000000000001", "20", "5"],
      ["b000000000000003", null, null],
    ]);
  });

  it("drops the prompt, the answer and the tool arguments of an ai.* span before the ledger", async () => {
    const read = await ingestTrace(
      admin,
      server,
      "dialect-vercel-ai-content",
      "c3c3c3c3c3c3c3c3c3c3c3c3c3c3c3c3",
      [
        {
          id: ROOT,
          name: "ai.toolCall",
          scope: "ai",
          from: 0,
          to: 500,
          attrs: {
            "ai.operationId": "ai.toolCall",
            "ai.toolCall.name": "weather",
            "ai.toolCall.args": '{"city":"secret city"}',
            "ai.toolCall.result": "secret result",
            "ai.prompt.messages": "secret prompt",
            "ai.response.text": "secret answer",
            "ai.response.toolCalls": "secret call",
            "ai.response.providerMetadata": "secret metadata",
            "ai.settings.stopSequences": "secret stop",
            "ai.telemetry.metadata.note": "secret note",
          },
        },
      ],
      "ai-app",
    );
    const ledger = await admin<{ payload: string }[]>`
      select payload::text as payload from evidence_event
      where environment_id = ${read.tenant.environmentId} and kind = 'span'`;
    expect(ledger).toHaveLength(1);
    expect(ledger[0]?.payload).not.toContain("secret");
    expect(ledger[0]?.payload).toContain("ai.toolCall.name");
  });
});

describe("Langfuse observations", () => {
  it("names a tool and an agent by the span name, only for those observation types", async () => {
    const read = await ingestTrace(
      admin,
      server,
      "dialect-langfuse-names",
      "c4c4c4c4c4c4c4c4c4c4c4c4c4c4c4c4",
      [
        {
          id: ROOT,
          name: "support-bot",
          scope: "langfuse-sdk",
          from: 0,
          to: 3_000,
          attrs: { "langfuse.observation.type": "agent" },
        },
        {
          id: "b000000000000001",
          parent: ROOT,
          name: "lookup_policy",
          scope: "langfuse-sdk",
          from: 100,
          to: 900,
          attrs: { "langfuse.observation.type": "tool" },
        },
        {
          id: "b000000000000002",
          parent: ROOT,
          name: "openai-chat",
          scope: "langfuse-sdk",
          from: 1_000,
          to: 2_000,
          attrs: {
            "langfuse.observation.type": "generation",
            "langfuse.observation.model.name": "gpt-4o-mini",
            "langfuse.observation.usage_details":
              '{"prompt_tokens":128,"completion_tokens":20}',
          },
        },
        {
          id: "b000000000000003",
          parent: ROOT,
          name: "not-a-tool-name",
          scope: "langfuse-sdk",
          from: 2_100,
          to: 2_200,
          attrs: { "langfuse.observation.type": "span" },
        },
      ],
      "langfuse-app",
    );
    const turn = await readTurn(server, read);
    expect(turn.agent?.name).toBe("support-bot");
    expect(turn.toolCalls.map((c) => c.toolName)).toEqual(["lookup_policy"]);
    expect([turn.tokensIn, turn.tokensOut, turn.model]).toEqual([
      128,
      20,
      "gpt-4o-mini",
    ]);
  });
});
