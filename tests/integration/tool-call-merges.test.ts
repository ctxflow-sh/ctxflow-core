import postgres from "postgres";
import { afterAll, beforeAll, describe, expect, inject, it } from "vitest";
import { getJson, startServer, WINDOW, type RunningServer } from "./harness.ts";
import {
  ingestTrace,
  readTurn,
  type Attr,
  type SpanSpec,
} from "./spans-body.ts";
import type { Page } from "../../shared/agent-read";
import type {
  AnalyticsConversationSummaryBody,
  AnalyticsTurnDetailBody,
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

/** Ingests one trace and reads its turn through the API. */
async function turnOf(
  label: string,
  traceId: string,
  spans: SpanSpec[],
): Promise<AnalyticsTurnDetailBody> {
  const read = await ingestTrace(admin, server, label, traceId, spans);
  return readTurn(server, read);
}

const turnSpan = (to: number): SpanSpec => ({
  id: "a000000000000001",
  name: "invoke_agent",
  scope: "agent",
  from: 0,
  to,
  attrs: {
    "session.id": "merge-session",
    "gen_ai.operation.name": "invoke_agent",
    "gen_ai.agent.name": "merge-agent",
  },
});

const docs = (...ids: string[]): Record<string, Attr> =>
  Object.fromEntries(
    ids.flatMap((id, i) => [
      [`retrieval.documents.${i}.document.id`, id],
      [
        `retrieval.documents.${i}.document.metadata`,
        JSON.stringify({ "ctxflow.source_id": `src-${id}` }),
      ],
    ]),
  );

/** An OpenInference retriever span and a GenAI `execute_tool` span: two instrumentations of one call. */
function retrievalTwins(
  suffix: string,
  callId: string,
  from: number,
): SpanSpec[] {
  return [
    {
      id: `b0000000000000${suffix}`,
      parent: "a000000000000001",
      name: "retriever",
      scope: "openinference.instrumentation.llama_index",
      from,
      to: from + 800,
      attrs: {
        "openinference.span.kind": "RETRIEVER",
        "gen_ai.tool.call.id": callId,
        ...docs(`chunk-${suffix}`),
      },
    },
    {
      id: `c0000000000000${suffix}`,
      parent: "a000000000000001",
      name: "execute_tool search",
      scope: "genai",
      from: from + 50,
      to: from + 750,
      attrs: {
        "gen_ai.operation.name": "execute_tool",
        "gen_ai.tool.name": "search",
        "gen_ai.tool.call.id": callId,
        ...docs(`chunk-${suffix}`),
      },
    },
  ];
}

describe("one call is one call; two calls are two calls", () => {
  it("pairs OpenInference retriever twins by gen_ai.tool.call.id", async () => {
    const same = await turnOf(
      "merge-oi-same",
      "e1e1e1e1e1e1e1e1e1e1e1e1e1e1e1e1",
      [turnSpan(5_000), ...retrievalTwins("01", "call-1", 100)],
    );
    expect(new Set(same.toolCalls.map((c) => c.callKey))).toEqual(
      new Set(["pair:call-1"]),
    );
    expect(same.toolCalls.map((c) => c.pairId)).toEqual(["call-1", "call-1"]);

    const distinct = await turnOf(
      "merge-oi-diff",
      "e2e2e2e2e2e2e2e2e2e2e2e2e2e2e2e2",
      [
        turnSpan(5_000),
        ...retrievalTwins("01", "call-1", 100),
        ...retrievalTwins("02", "call-2", 1_000),
      ],
    );
    expect(new Set(distinct.toolCalls.map((c) => c.callKey))).toEqual(
      new Set(["pair:call-1", "pair:call-2"]),
    );
  });

  it("keeps a nested tool call with the same name and another id as its own call", async () => {
    const turn = await turnOf(
      "merge-nested",
      "e3e3e3e3e3e3e3e3e3e3e3e3e3e3e3e3",
      [
        turnSpan(5_000),
        {
          id: "d000000000000001",
          parent: "a000000000000001",
          name: "execute_tool ask",
          scope: "genai",
          from: 100,
          to: 4_000,
          attrs: {
            "gen_ai.operation.name": "execute_tool",
            "gen_ai.tool.name": "ask",
            "gen_ai.tool.call.id": "ask-outer",
          },
        },
        {
          id: "d000000000000002",
          parent: "d000000000000001",
          name: "execute_tool ask",
          scope: "genai",
          from: 200,
          to: 3_000,
          attrs: {
            "gen_ai.operation.name": "execute_tool",
            "gen_ai.tool.name": "ask",
            "gen_ai.tool.call.id": "ask-inner",
          },
        },
      ],
    );
    expect(
      turn.toolCalls.map((c) => [c.id, c.pairId, c.callKey]).sort(),
    ).toEqual([
      ["d000000000000001", "ask-outer", "pair:ask-outer"],
      ["d000000000000002", "ask-inner", "pair:ask-inner"],
    ]);
  });
});

const LI_SCOPE = "openinference.instrumentation.llama_index";

/** The spans of a LlamaIndex FunctionAgent turn whose tool retrieves, as OpenInference emits them. */
function llamaIndexTurn(): SpanSpec[] {
  const base = (kind: string): Record<string, Attr> => ({
    "ctxflow.conversation.id": "li-conversation",
    "openinference.span.kind": kind,
  });
  return [
    {
      id: "a000000000000001",
      name: "FunctionAgent.run",
      scope: LI_SCOPE,
      from: 0,
      to: 5_000,
      attrs: base("CHAIN"),
    },
    {
      id: "a000000000000002",
      parent: "a000000000000001",
      name: "BaseWorkflowAgent.run_agent_step",
      scope: LI_SCOPE,
      from: 100,
      to: 1_000,
      attrs: base("CHAIN"),
    },
    {
      id: "a000000000000003",
      parent: "a000000000000002",
      name: "OpenAI.astream_chat",
      scope: LI_SCOPE,
      from: 150,
      to: 900,
      attrs: {
        ...base("LLM"),
        "llm.model_name": "gpt-4o-mini",
        "llm.token_count.prompt": 40,
        "llm.token_count.completion": 9,
      },
    },
    {
      id: "a000000000000004",
      parent: "a000000000000001",
      name: "BaseWorkflowAgent.call_tool",
      scope: LI_SCOPE,
      from: 1_100,
      to: 2_000,
      attrs: base("CHAIN"),
    },
    {
      id: "a000000000000005",
      parent: "a000000000000004",
      name: "FunctionTool.acall",
      scope: LI_SCOPE,
      from: 1_150,
      to: 1_950,
      attrs: { ...base("TOOL"), "tool.name": "lookup_policy" },
    },
    {
      id: "a000000000000006",
      parent: "a000000000000005",
      name: "VectorIndexRetriever.aretrieve",
      scope: LI_SCOPE,
      from: 1_200,
      to: 1_900,
      attrs: { ...base("RETRIEVER"), ...docs("chunk-1", "chunk-2") },
    },
    {
      id: "a000000000000007",
      parent: "a000000000000006",
      name: "VectorIndexRetriever._aretrieve",
      scope: LI_SCOPE,
      from: 1_250,
      to: 1_850,
      attrs: base("RETRIEVER"),
    },
  ];
}

describe("a LlamaIndex agent whose tool retrieves", () => {
  const envOf = (t: { tenant: { environmentId: string } }) =>
    `/api/v1/environments/${t.tenant.environmentId}`;

  it("keeps the retrievals of the tool in the call of the tool", async () => {
    const turn = await turnOf(
      "merge-llamaindex",
      "f1f1f1f1f1f1f1f1f1f1f1f1f1f1f1f1",
      llamaIndexTurn(),
    );
    // One call: the three rows share its key (the client groups by it), the tool row names it.
    expect(new Set(turn.toolCalls.map((c) => c.callKey))).toEqual(
      new Set(["span:a000000000000005"]),
    );
    expect(turn.toolCalls.filter((c) => c.tool).map((c) => c.toolName)).toEqual(
      ["lookup_policy"],
    );
    // The items are on one retrieval row; the retriever it wraps adds no item.
    expect(
      turn.toolCalls.map((c) => [c.id, c.kind, c.contextItems.length]),
    ).toEqual([
      ["a000000000000005", "tool", 0],
      ["a000000000000006", "retrieval", 2],
      ["a000000000000007", "retrieval", 0],
    ]);
  });

  it("lists a tool that retrieves as a tool and its chunks as documents", async () => {
    const read = await ingestTrace(
      admin,
      server,
      "merge-llamaindex-conv",
      "f3f3f3f3f3f3f3f3f3f3f3f3f3f3f3f3",
      llamaIndexTurn(),
    );
    const list = await getJson<Page<AnalyticsConversationSummaryBody>>(
      server,
      read.cookie,
      `${envOf(read)}/conversations?${WINDOW}&limit=10`,
    );
    expect(list.items).toHaveLength(1);
    expect(list.items[0]?.topics).toMatchObject({
      tools: ["lookup_policy"],
      toolCount: 1,
      documentCount: 2,
    });
  });

  it("lists a bare retrieval with no tool as documents only", async () => {
    const read = await ingestTrace(
      admin,
      server,
      "merge-bare-retrieval-conv",
      "f4f4f4f4f4f4f4f4f4f4f4f4f4f4f4f4",
      [
        turnSpan(2_000),
        {
          id: "a000000000000002",
          parent: "a000000000000001",
          name: "VectorStoreRetriever",
          scope: "openinference.instrumentation.llama_index",
          from: 100,
          to: 900,
          attrs: {
            "openinference.span.kind": "RETRIEVER",
            ...docs("chunk-1", "chunk-2"),
          },
        },
      ],
    );
    const list = await getJson<Page<AnalyticsConversationSummaryBody>>(
      server,
      read.cookie,
      `${envOf(read)}/conversations?${WINDOW}&limit=10`,
    );
    expect(list.items[0]?.topics).toMatchObject({
      tools: [],
      toolCount: 0,
      documentCount: 2,
    });
  });

  it("names the agent only when a span declares it", async () => {
    const withName = llamaIndexTurn().map((s) =>
      s.name === "FunctionAgent.run"
        ? {
            ...s,
            attrs: {
              ...s.attrs,
              "openinference.span.kind": "AGENT",
              "ctxflow.agent.name": "support-bot",
            },
          }
        : s,
    );
    expect(
      (
        await turnOf(
          "merge-llamaindex-agent",
          "f4f4f4f4f4f4f4f4f4f4f4f4f4f4f4f4",
          withName,
        )
      ).agent?.name,
    ).toBe("support-bot");
    // The OpenInference LlamaIndex spans carry no agent name: the root is a CHAIN with no name attribute.
    expect(
      (
        await turnOf(
          "merge-llamaindex-noagent",
          "f5f5f5f5f5f5f5f5f5f5f5f5f5f5f5f5",
          llamaIndexTurn(),
        )
      ).agent,
    ).toBeNull();
  });
});

describe("a GenAI execute_tool span that wraps an MCP request", () => {
  it("is one call with the MCP client and server rows", async () => {
    const mcp = {
      "mcp.method.name": "tools/call",
      "mcp.session.id": "sess",
      "jsonrpc.request.id": "1",
    };
    const turn = await turnOf(
      "merge-mcp-wrap",
      "f2f2f2f2f2f2f2f2f2f2f2f2f2f2f2f2",
      [
        turnSpan(5_000),
        {
          id: "d000000000000001",
          parent: "a000000000000001",
          name: "execute_tool search",
          scope: "genai",
          from: 100,
          to: 3_000,
          attrs: {
            "gen_ai.operation.name": "execute_tool",
            "gen_ai.tool.name": "search",
            "gen_ai.tool.call.id": "call-x",
          },
        },
        {
          id: "d000000000000002",
          parent: "d000000000000001",
          name: "tools/call",
          scope: "mcp-client",
          kind: 3,
          from: 200,
          to: 2_900,
          attrs: mcp,
        },
        {
          id: "d000000000000003",
          parent: "d000000000000002",
          name: "tools/call search",
          scope: "mcp-server",
          kind: 2,
          from: 300,
          to: 2_800,
          attrs: { ...mcp, "gen_ai.tool.name": "search" },
        },
      ],
    );
    expect(new Set(turn.toolCalls.map((c) => c.callKey))).toEqual(
      new Set(["pair:call-x"]),
    );
  });
});

describe("the status of a finished turn and tool call", () => {
  it("reads ok when the span left its status unset, and error when it failed", async () => {
    const tool = (id: string, name: string, status: number): SpanSpec => ({
      id,
      parent: "a000000000000001",
      name: `execute_tool ${name}`,
      scope: "genai",
      from: 100,
      to: 900,
      status,
      attrs: {
        "gen_ai.operation.name": "execute_tool",
        "gen_ai.tool.name": name,
        "gen_ai.tool.call.id": name,
      },
    });
    const turn = await turnOf(
      "status-unset",
      "f6f6f6f6f6f6f6f6f6f6f6f6f6f6f6f6",
      [
        turnSpan(5_000),
        tool("d000000000000001", "unsetTool", 0),
        tool("d000000000000002", "okTool", 1),
        tool("d000000000000003", "failedTool", 2),
      ],
    );
    expect(turn.status).toBe("ok");
    expect(
      Object.fromEntries(turn.toolCalls.map((c) => [c.toolName, c.status])),
    ).toEqual({ unsetTool: "ok", okTool: "ok", failedTool: "error" });
  });
});
