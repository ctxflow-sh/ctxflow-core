/**
 * The conversations of the sample: 25 conversations of three end users with the agent `trix`
 * over seven days, a peak on day 4. Each turn is one trace: the HTTP request, the agent span, its
 * model calls and its tool calls (a search over the index, an MCP tool and a ticket tool).
 */
import { docOf, chunkId, sourceHash, textHash } from "./corpus.ts";
import { KIND, type Attrs, type Rng, type SampleSpan } from "./otlp.ts";
import { servedVersion, type Ingestion } from "./pipelines.ts";
import {
  ORDERS,
  type OrderInfo,
  TOPICS,
  type AnswerContext,
  type TopicKey,
  type TopicSpec,
} from "./topics.ts";

const DAY = 86_400_000;
const HOUR = 3_600_000;
const AGENT_SERVICE = "trix-agent";
const API_SERVICE = "trix-api";
const MCP_SERVICE = "orders-mcp";

/** A turn of a conversation; `fail` makes its tool or the whole turn fail. */
interface TurnPlan {
  topic: TopicKey;
  fail?: "tool" | "turn";
}

/** A conversation: when it starts, who talks and what they ask. */
interface ConversationPlan {
  day: number;
  /** Hour of the day, decimal. */
  at: number;
  user: "ana.ruiz" | "luis.marin" | "marta.vidal";
  title: string;
  turns: readonly TurnPlan[];
}

const t = (topic: TopicKey, fail?: TurnPlan["fail"]): TurnPlan =>
  fail === undefined ? { topic } : { topic, fail };

/** The 25 conversations, by day: a peak of seven on day 4, and a quiet day 6. */
const PLAN: readonly ConversationPlan[] = [
  {
    day: 0,
    at: 8.7,
    user: "ana.ruiz",
    title: "Vacation days",
    turns: [t("vac_days"), t("vac_request")],
  },
  {
    day: 0,
    at: 10.2,
    user: "luis.marin",
    title: "Training budget",
    turns: [t("training")],
  },
  {
    day: 0,
    at: 15.1,
    user: "marta.vidal",
    title: "Order status",
    turns: [t("order")],
  },
  {
    day: 1,
    at: 9.5,
    user: "ana.ruiz",
    title: "Weekly remote work",
    turns: [t("remote_work")],
  },
  {
    day: 1,
    at: 11.8,
    user: "luis.marin",
    title: "Laptop will not boot",
    turns: [t("support"), t("ticket")],
  },
  {
    day: 1,
    at: 16.3,
    user: "marta.vidal",
    title: "Travel expenses",
    turns: [t("expenses")],
  },
  {
    day: 2,
    at: 8.2,
    user: "ana.ruiz",
    title: "Vacation this year",
    turns: [t("vac_days"), t("vac_request")],
  },
  {
    day: 2,
    at: 12.0,
    user: "marta.vidal",
    title: "Critical incident",
    turns: [t("support")],
  },
  {
    day: 2,
    at: 17.6,
    user: "luis.marin",
    title: "First contact",
    turns: [t("hello")],
  },
  {
    day: 3,
    at: 9.0,
    user: "ana.ruiz",
    title: "Delayed order",
    turns: [t("order"), t("order"), t("customer_service")],
  },
  {
    day: 3,
    at: 10.7,
    user: "luis.marin",
    title: "Purchases and approvals",
    turns: [t("procurement")],
  },
  {
    day: 3,
    at: 13.3,
    user: "marta.vidal",
    title: "Data breach",
    turns: [t("breaches"), t("password")],
  },
  {
    day: 3,
    at: 16.8,
    user: "luis.marin",
    title: "Remote work questions",
    turns: [t("order"), t("remote_work", "turn")],
  },
  {
    day: 4,
    at: 8.1,
    user: "ana.ruiz",
    title: "Corporate password",
    turns: [t("password")],
  },
  {
    day: 4,
    at: 8.5,
    user: "marta.vidal",
    title: "Order 48215",
    turns: [t("order"), t("ticket", "tool")],
  },
  {
    day: 4,
    at: 9.3,
    user: "luis.marin",
    title: "Vacation and training",
    turns: [t("vac_days"), t("remote_work"), t("training")],
  },
  {
    day: 4,
    at: 10.2,
    user: "ana.ruiz",
    title: "Broken device",
    turns: [t("support"), t("ticket", "tool")],
  },
  {
    day: 4,
    at: 11.5,
    user: "marta.vidal",
    title: "Customer service",
    turns: [t("customer_service"), t("order"), t("order"), t("breaches")],
  },
  {
    day: 4,
    at: 13.0,
    user: "luis.marin",
    title: "Expenses and purchases",
    turns: [t("expenses"), t("procurement")],
  },
  {
    day: 4,
    at: 15.8,
    user: "ana.ruiz",
    title: "Several HR questions",
    turns: [
      t("vac_request"),
      t("training"),
      t("remote_work"),
      t("expenses"),
      t("support"),
      t("procurement"),
    ],
  },
  {
    day: 5,
    at: 9.0,
    user: "marta.vidal",
    title: "Shipment not updating",
    turns: [t("order"), t("customer_service")],
  },
  {
    day: 5,
    at: 11.3,
    user: "luis.marin",
    title: "Critical support",
    turns: [t("support"), t("ticket")],
  },
  {
    day: 5,
    at: 14.5,
    user: "ana.ruiz",
    title: "Order statuses",
    turns: [t("order")],
  },
  {
    day: 6,
    at: 7.2,
    user: "marta.vidal",
    title: "Vacation",
    turns: [t("vac_days")],
  },
  {
    day: 6,
    at: 8.1,
    user: "luis.marin",
    title: "Morning orders",
    turns: [t("order"), t("order")],
  },
];

/** Mutable state shared by the turns: how many times each topic was asked, orders and tickets used. */
interface State {
  asked: Map<TopicKey, number>;
  orders: number;
  tickets: number;
  pair: number;
}

interface TurnContext {
  rng: Rng;
  index: Ingestion;
  state: State;
  spans: SampleSpan[];
  traceId: string;
  rootId: string;
  agentId: string;
  conversation: string;
  user: string;
  title: string;
}

const hexId = (rng: Rng): string => rng.hex(16);

/** A duration in ms with a long tail: now and then a call is several times slower. */
function lapse(rng: Rng, min: number, max: number): number {
  const base = rng.int(min, max);
  return rng.next() < 0.05 ? base * 4 : base;
}

/** Tokens of a model call. */
function tokens(rng: Rng, input: [number, number], output: [number, number]) {
  return {
    "ctxflow.llm.tokens.input": rng.int(...input),
    "ctxflow.llm.tokens.output": rng.int(...output),
  };
}

function llmSpan(
  ctx: TurnContext,
  model: string,
  startMs: number,
  endMs: number,
  usage: Attrs,
  failure?: { type: string; message: string },
): SampleSpan {
  return {
    service: AGENT_SERVICE,
    traceId: ctx.traceId,
    spanId: hexId(ctx.rng),
    parentSpanId: ctx.agentId,
    name: `chat ${model}`,
    kind: KIND.client,
    startMs,
    endMs,
    attrs: {
      "ctxflow.llm.operation": "chat",
      "ctxflow.llm.model": model,
      "ctxflow.llm.provider": "openai",
      ...usage,
    },
    ...(failure === undefined
      ? {}
      : { error: failure.message, exception: failure }),
  };
}

/** A database call of `service` under `parentSpanId`. */
function dbSpan(
  ctx: TurnContext,
  service: string,
  parentSpanId: string,
  startMs: number,
  endMs: number,
  operation: string,
  target: string,
): SampleSpan {
  return {
    service,
    traceId: ctx.traceId,
    spanId: hexId(ctx.rng),
    parentSpanId,
    name: `${operation} ${target}`,
    kind: KIND.client,
    startMs,
    endMs,
    attrs: dbAttrs(operation, target),
  };
}

/** Attributes of a call to the PostgreSQL database of the company. */
export function dbAttrs(operation: string, target: string): Attrs {
  return {
    "ctxflow.call.protocol": "db",
    "ctxflow.call.system": "postgresql",
    "ctxflow.call.operation": operation,
    "ctxflow.call.target": target,
    "ctxflow.call.host": "db.altamira.example",
    "ctxflow.call.port": 5432,
  };
}

/** The search over the index: a retrieval tool call with the chunks it returned. */
function searchSpans(
  ctx: TurnContext,
  spec: NonNullable<TopicSpec["search"]>,
  startMs: number,
): { spans: SampleSpan[]; endMs: number } {
  const { rng } = ctx;
  const callId = hexId(rng);
  const endMs = startMs + lapse(rng, 90, 260);
  const items = spec.items.map(([docId, position], rank) => {
    const doc = docOf(docId);
    const version = servedVersion(doc, ctx.index, startMs);
    const text = version.chunks[position] ?? "";
    return {
      id: chunkId(doc, position),
      text,
      hash: textHash(text),
      score: Math.round((0.93 - rank * 0.09 - rng.next() * 0.04) * 1000) / 1000,
      metadata: JSON.stringify({
        "ctxflow.source_id": doc.id,
        "ctxflow.source_title": doc.title,
        "ctxflow.source_version": version.label,
        "ctxflow.source_hash": sourceHash(doc, version),
      }),
    };
  });
  const content = Object.fromEntries(
    items.map((item, i) => [
      `retrieval.documents.${i}.document.content`,
      item.text,
    ]),
  );
  const search: SampleSpan = {
    service: AGENT_SERVICE,
    traceId: ctx.traceId,
    spanId: callId,
    parentSpanId: ctx.agentId,
    name: "search_docs",
    kind: KIND.internal,
    startMs,
    endMs,
    attrs: {
      "ctxflow.tool.kind": "retrieval",
      "ctxflow.tool.name": "search_docs",
      "ctxflow.tool.call_id": `call_${callId}`,
      "ctxflow.data.operation": "read",
      "input.value": spec.query,
      "ctxflow.retrieval.item_ids": items.map((i) => i.id),
      "ctxflow.retrieval.item_hashes": items.map((i) => i.hash),
      "ctxflow.retrieval.item_scores": items.map((i) => i.score),
      "ctxflow.retrieval.item_metadata": items.map((i) => i.metadata),
      ...content,
    },
  };
  const query = dbSpan(
    ctx,
    AGENT_SERVICE,
    callId,
    startMs + 5,
    endMs - 10,
    "SELECT",
    "kb_chunks",
  );
  return { spans: [search, query], endMs };
}

/** The MCP tool `get_order_status`: the client call, its server twin, and the records it read. */
function orderSpans(
  ctx: TurnContext,
  startMs: number,
  failed: boolean,
  order: { id: string },
): { spans: SampleSpan[]; endMs: number } {
  const { rng } = ctx;
  const clientId = hexId(rng);
  const pair = `sess-${ctx.conversation.slice(-6)}:${++ctx.state.pair}`;
  const endMs = startMs + (failed ? 3000 : lapse(rng, 140, 420));
  const revision = `rev-${Math.floor(startMs / DAY)}`;
  const mcp: Attrs = {
    "ctxflow.call.protocol": "mcp",
    "ctxflow.call.operation": "tools/call",
    "ctxflow.call.pair_id": pair,
    "ctxflow.tool.name": "get_order_status",
  };
  const failure = {
    type: "TimeoutError",
    message: "orders-mcp did not answer within 3 s",
  };
  const client: SampleSpan = {
    service: AGENT_SERVICE,
    traceId: ctx.traceId,
    spanId: clientId,
    parentSpanId: ctx.agentId,
    name: "get_order_status",
    kind: KIND.client,
    startMs,
    endMs,
    attrs: {
      ...mcp,
      "ctxflow.tool.kind": "tool",
      "ctxflow.call.server": MCP_SERVICE,
      "ctxflow.data.operation": "read",
      "ctxflow.data.kind": "sql",
      "ctxflow.data.source": "client.orders",
      "ctxflow.data.record_ids": [order.id],
      "ctxflow.data.record_versions": [revision],
      "ctxflow.data.row_count": 1,
      "ctxflow.data.status": "OK",
      "input.value": JSON.stringify({ order_id: order.id }),
    },
    ...(failed ? { error: failure.message, exception: failure } : {}),
  };
  const serverId = hexId(rng);
  const server: SampleSpan = {
    service: MCP_SERVICE,
    traceId: ctx.traceId,
    spanId: serverId,
    parentSpanId: clientId,
    name: "tools/call get_order_status",
    kind: KIND.server,
    startMs: startMs + 12,
    endMs: failed ? endMs - 5 : endMs - 10,
    attrs: { ...mcp, "ctxflow.tool.kind": "tool" },
    ...(failed ? { error: failure.message } : {}),
  };
  const query = dbSpan(
    ctx,
    MCP_SERVICE,
    serverId,
    startMs + 25,
    failed ? endMs - 10 : endMs - 25,
    "SELECT",
    "orders",
  );
  return { spans: [client, server, query], endMs };
}

/** The local tool `create_ticket`, which calls the helpdesk API and sometimes fails. */
function ticketSpans(
  ctx: TurnContext,
  startMs: number,
  failed: boolean,
  ticket: string,
): { spans: SampleSpan[]; endMs: number } {
  const { rng } = ctx;
  const callId = hexId(rng);
  const endMs = startMs + (failed ? 2600 : lapse(rng, 380, 900));
  const failure = {
    type: "HTTPStatusError",
    message: "helpdesk API answered 503 Service Unavailable",
  };
  const tool: SampleSpan = {
    service: AGENT_SERVICE,
    traceId: ctx.traceId,
    spanId: callId,
    parentSpanId: ctx.agentId,
    name: "create_ticket",
    kind: KIND.internal,
    startMs,
    endMs,
    attrs: {
      "ctxflow.tool.kind": "tool",
      "ctxflow.tool.name": "create_ticket",
      "ctxflow.tool.call_id": `call_${callId}`,
      "ctxflow.data.operation": "write",
      "output.value": failed ? undefined : JSON.stringify({ ticket }),
    },
    ...(failed ? { error: failure.message, exception: failure } : {}),
  };
  const http: SampleSpan = {
    service: AGENT_SERVICE,
    traceId: ctx.traceId,
    spanId: hexId(rng),
    parentSpanId: callId,
    name: "POST /api/tickets",
    kind: KIND.client,
    startMs: startMs + 15,
    endMs: endMs - 10,
    attrs: {
      "ctxflow.call.protocol": "http",
      "ctxflow.call.operation": "POST",
      "ctxflow.call.scheme": "https",
      "ctxflow.call.host": "helpdesk.altamira.example",
      "ctxflow.call.port": 443,
      "ctxflow.call.target": "/api/tickets",
      "ctxflow.call.target_template": "/api/tickets",
      "ctxflow.call.status_code": failed ? 503 : 201,
      "ctxflow.call.status": failed ? "error" : "ok",
    },
    ...(failed ? { error: failure.message } : {}),
  };
  return { spans: [tool, http], endMs };
}

/** The provider error of the turn that fails. */
const overloaded = {
  type: "APIStatusError",
  message: "model provider answered 529 overloaded",
};

/** Spans of the search and tool calls a topic needs, one after the other. */
function callSpans(
  ctx: TurnContext,
  spec: TopicSpec,
  startMs: number,
  what: { failTool: boolean; order?: OrderInfo; ticket?: string },
): { spans: SampleSpan[]; endMs: number } {
  const spans: SampleSpan[] = [];
  let cursor = startMs;
  const steps: Array<() => { spans: SampleSpan[]; endMs: number }> = [];
  if (spec.search !== undefined) {
    const search = spec.search;
    steps.push(() => searchSpans(ctx, search, cursor));
  }
  if (what.order !== undefined) {
    const order = what.order;
    steps.push(() => orderSpans(ctx, cursor, what.failTool, order));
  }
  if (spec.tool === "ticket") {
    steps.push(() =>
      ticketSpans(ctx, cursor, what.failTool, what.ticket ?? ""),
    );
  }
  for (const step of steps) {
    const found = step();
    spans.push(...found.spans);
    cursor = found.endMs + 6;
  }
  return { spans, endMs: cursor };
}

/** The LLM span that writes the answer; when the turn fails it ends in the provider error. */
function answerSpan(
  ctx: TurnContext,
  model: string,
  startMs: number,
  fail: boolean,
): SampleSpan {
  const endMs = startMs + (fail ? 4200 : lapse(ctx.rng, 900, 2400));
  return llmSpan(
    ctx,
    model,
    startMs,
    endMs,
    fail ? {} : tokens(ctx.rng, [700, 2600], [70, 280]),
    fail ? overloaded : undefined,
  );
}

/** Emits one turn and returns the time it ends. */
function emitTurn(
  ctx: TurnContext,
  spec: TopicSpec,
  plan: TurnPlan,
  question: string,
  startMs: number,
): number {
  const { rng, state } = ctx;
  const model = spec.model;
  const failTurn = plan.fail === "turn";
  const failTool = plan.fail === "tool";
  const order =
    spec.tool === "order" ? ORDERS[state.orders++ % ORDERS.length] : undefined;
  const ticket =
    spec.tool === "ticket" && !failTool
      ? `TCK-${3100 + ++state.tickets}`
      : undefined;
  const served = (docId: string): string =>
    servedVersion(docOf(docId), ctx.index, startMs).label;
  const answerCtx: AnswerContext = {
    served,
    ...(order === undefined ? {} : { order }),
    ...(ticket === undefined ? {} : { ticket }),
  };
  const answer = spec.answer(answerCtx);

  const body: SampleSpan[] = [];
  let cursor = startMs + 8;
  const hasTool = spec.search !== undefined || spec.tool !== undefined;
  const planEnd = cursor + lapse(rng, 380, 880);
  body.push(
    llmSpan(
      ctx,
      model,
      cursor,
      planEnd,
      tokens(rng, [420, 900], hasTool ? [18, 60] : [60, 180]),
    ),
  );
  cursor = planEnd + 6;
  const calls = callSpans(ctx, spec, cursor, { failTool, order, ticket });
  body.push(...calls.spans);
  cursor = calls.endMs;
  if (hasTool || failTurn) {
    const last = answerSpan(ctx, model, cursor, failTurn);
    body.push(last);
    cursor = last.endMs;
  }
  const endMs = cursor + 10;
  const agentAttrs: Attrs = {
    "ctxflow.agent.operation": "invoke",
    "ctxflow.agent.name": "trix",
    "ctxflow.agent.id": "trix",
    "ctxflow.conversation.id": ctx.conversation,
    "ctxflow.conversation.title": ctx.title,
    "ctxflow.end_user.id": ctx.user,
    "input.value": question,
    "output.value": failTurn ? undefined : answer,
  };
  const agent: SampleSpan = {
    service: AGENT_SERVICE,
    traceId: ctx.traceId,
    spanId: ctx.agentId,
    parentSpanId: ctx.rootId,
    name: "invoke_agent trix",
    kind: KIND.internal,
    startMs: startMs + 4,
    endMs: endMs - 3,
    attrs: agentAttrs,
    ...(failTurn ? { error: overloaded.message, exception: overloaded } : {}),
  };
  const root: SampleSpan = {
    service: API_SERVICE,
    traceId: ctx.traceId,
    spanId: ctx.rootId,
    name: "POST /v1/chat",
    kind: KIND.server,
    startMs,
    endMs,
    attrs: {
      "ctxflow.call.protocol": "http",
      "ctxflow.call.operation": "POST",
      "ctxflow.call.target": "/v1/chat",
      "ctxflow.call.target_template": "/v1/chat",
      "ctxflow.call.status_code": failTurn ? 500 : 200,
    },
    ...(failTurn ? { error: overloaded.message } : {}),
  };
  ctx.spans.push(root, agent, ...body);
  return endMs;
}

/** Spans of every conversation of the plan, in the order of the plan. */
export function conversationSpans(rng: Rng, index: Ingestion): SampleSpan[] {
  const spans: SampleSpan[] = [];
  const state: State = { asked: new Map(), orders: 0, tickets: 0, pair: 0 };
  for (const plan of PLAN) {
    const conversation = `conv-${rng.hex(10)}`;
    let at = plan.day * DAY + plan.at * HOUR;
    for (const turn of plan.turns) {
      const spec: TopicSpec = TOPICS[turn.topic];
      const count = state.asked.get(turn.topic) ?? 0;
      state.asked.set(turn.topic, count + 1);
      const question = spec.questions[count % spec.questions.length] ?? "";
      const ctx: TurnContext = {
        rng,
        index,
        state,
        spans,
        traceId: rng.hex(32),
        rootId: hexId(rng),
        agentId: hexId(rng),
        conversation,
        user: plan.user,
        title: plan.title,
      };
      const end = emitTurn(ctx, spec, turn, question, at);
      at = end + rng.int(50, 170) * 1000;
    }
  }
  return spans;
}
