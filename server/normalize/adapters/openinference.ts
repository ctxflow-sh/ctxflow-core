import {
  CONVERSATION_TITLE,
  pickC1,
  titleOf,
  type DeclaredC1,
} from "../../semconv";
import { RETRIEVAL_SPAN } from "../../semconv/generated";
import {
  nanoToDate,
  statusOfCode,
  DERIVED_HASH_PREFIX,
  SHA256_HEX,
  docIndex,
  nonEmpty,
  stringifyScalars,
  tokenCount,
  isRemoteCall,
} from "../values";
import {
  emptyEntities,
  type Adapter,
  type AdapterInput,
  type Confidence,
  type ContextItemDraft,
  type Entities,
  type Provenance,
  type ToolCallDraft,
  type ToolKind,
} from "../types";

const NAME = "openinference";
// 5: S6 `content_hash` from the hash the ingest derives from the document text (plain sha256).
// 6: no output change; replays the ledger for the dedup rule that merges sibling retrievals.
// 7: the usage drafts carry the cache and reasoning sub-counts and the provider.
const VERSION = "7";

/** Document index segment; `docIndex` validates and bounds it. */
const INDEX = String.raw`(\d+)`;

/** Attribute prefix of the documents of a RETRIEVER and of a RERANKER (the documents it outputs). */
const RETRIEVER_DOCS = "retrieval.documents";
const RERANKER_DOCS = "reranker.output_documents";

/** Name of the tool call of a RERANKER span. */
const RERANK_TOOL = "rerank";

const escapeDots = (text: string): string =>
  text.replaceAll(".", String.raw`\.`);

/** Matchers of the document keys of one prefix: id, score, metadata and the hash the ingest derived from the content. */
function docMatchers(prefix: string): { key: RegExp; hash: RegExp } {
  return {
    key: new RegExp(
      `^${escapeDots(prefix)}\\.${INDEX}\\.document\\.(id|score|metadata)$`,
    ),
    hash: new RegExp(
      `^${escapeDots(DERIVED_HASH_PREFIX)}${escapeDots(prefix)}\\.${INDEX}\\.document\\.content$`,
    ),
  };
}

/** `openinference.instrumentation.langchain` -> `langchain`; undefined for other scope names. */
function runtimeOf(scopeName: string): string | undefined {
  const found = /^openinference\.instrumentation\.(.+)$/.exec(scopeName);
  return found?.[1];
}

/** Document metadata as a plain object: a JSON string (the OpenInference form) or a kvlist. */
function metadataOf(raw: unknown): unknown {
  if (typeof raw !== "string") return raw;
  try {
    return JSON.parse(raw) as unknown;
  } catch {
    return undefined;
  }
}

interface RetrievedDoc {
  id?: string;
  score?: number;
  declaredC1?: DeclaredC1;
  contentHash?: string;
}

/** Reads one `.document.{id,score,metadata}` field into the document. */
function readField(
  d: RetrievedDoc,
  field: string,
  attrs: AdapterInput["spanAttributes"],
  key: string,
): void {
  if (field === "id") {
    const id = nonEmpty(attrs.string(key));
    if (id !== undefined) d.id = id;
  } else if (field === "score") {
    const score = attrs.number(key);
    if (score !== undefined) d.score = score;
  } else {
    const metadata = metadataOf(attrs.json(key));
    const c1 = pickC1(stringifyScalars(metadata));
    if (c1 !== undefined) d.declaredC1 = c1;
  }
}

/** Documents of a span by index (`{prefix}.{i}.document.*`). */
function readDocuments(
  input: AdapterInput,
  prefix: string,
): Map<number, RetrievedDoc> {
  const attrs = input.spanAttributes;
  const { key: DOC_KEY, hash: DOC_CONTENT_HASH } = docMatchers(prefix);
  const docs = new Map<number, RetrievedDoc>();
  const doc = (i: number): RetrievedDoc => {
    let d = docs.get(i);
    if (d === undefined) {
      d = {};
      docs.set(i, d);
    }
    return d;
  };
  for (const key of attrs.keys()) {
    const derived = DOC_CONTENT_HASH.exec(key);
    if (derived?.[1] !== undefined) {
      const i = docIndex(derived[1]);
      const hash = attrs.string(key);
      if (i !== undefined && hash !== undefined && SHA256_HEX.test(hash)) {
        doc(i).contentHash = hash;
      }
      continue;
    }
    const found = DOC_KEY.exec(key);
    const i = found?.[1] === undefined ? undefined : docIndex(found[1]);
    if (found?.[2] !== undefined && i !== undefined) {
      readField(doc(i), found[2], attrs, key);
    }
  }
  return docs;
}

/**
 * OpenInference adapter (M06 T4, T6), semantic conventions 0.1.46. Detected by `openinference.span.kind`.
 *
 * - AGENT -> turn (declared); every CHAIN -> turn candidate (observed); `dedup` picks the turn
 *   of the trace (an AGENT beats a CHAIN; a trace with neither tool, retrieval nor LLM has none).
 * - TOOL -> tool call (`tool.name`); RETRIEVER -> tool call `retrieval` (kind retrieval) plus one
 *   context item per `retrieval.documents.{i}` (id, score, C1 declared in the metadata, content
 *   hash the ingest derived from the text); RERANKER -> tool call `rerank` (kind rerank) whose items are the
 *   documents it outputs, `reranker.output_documents.{i}.document.*`. Content keys never reach
 *   the core: only ids, scores, filtered metadata, hashes and lengths.
 * - LLM -> an LLM call (`llm.model_name`, `llm.token_count.*`): `dedup` sums them into the turn
 *   when the turn span has no usage. `llm.token_count.*` on a turn span is its own usage.
 * - Identity: `gen_ai.conversation.id` or else `session.id` -> conversation, `user.id` -> principal, `service.name` -> agent.
 * - Emits no signals: S1-S6 are derived from the canonical rows (`signals.ts`).
 */
export const openInferenceAdapter: Adapter = {
  name: NAME,
  version: VERSION,
  dialect: "openinference",
  // OpenInference declares no schema URL: the dialect is detected by attribute, any version.
  supports: () => true,
  normalize(input) {
    const kind = input.spanAttributes.string("openinference.span.kind");
    const out: Entities = emptyEntities();
    if (kind === undefined) return out;
    const ctx = contextOf(input, out);
    addIdentity(ctx);
    if (kind === "AGENT" || kind === "CHAIN") addTurn(ctx, kind);
    if (kind === "TOOL") addTool(ctx);
    if (kind === "RETRIEVER") addDocumentTool(ctx, "retrieval");
    if (kind === "RERANKER") addDocumentTool(ctx, "rerank");
    if (kind === "LLM") addLlm(ctx);
    return out;
  },
};

/** Per-span state shared by the steps of `normalize`. */
interface Ctx {
  input: AdapterInput;
  out: Entities;
  startedAt: Date;
  endedAt: Date;
  serviceName: string | undefined;
  sessionId: string | undefined;
  prov: (confidence: Confidence, method: string) => Provenance;
}

function contextOf(input: AdapterInput, out: Entities): Ctx {
  const { seq, span, spanAttributes: attrs } = input;
  const startedAt = nanoToDate(span.startTimeUnixNano);
  return {
    input,
    out,
    startedAt,
    endedAt: nanoToDate(span.endTimeUnixNano),
    serviceName: input.resourceAttributes.string("service.name"),
    // Same rule for every adapter: `gen_ai.conversation.id` first, then `session.id`.
    sessionId:
      attrs.string("gen_ai.conversation.id") ?? attrs.string("session.id"),
    prov: (confidence, method) => ({
      confidence,
      method,
      adapter: NAME,
      adapterVersion: VERSION,
      evidenceSeqs: [seq],
    }),
  };
}

/** Agent (from the service), principal and conversation of the span; S2. */
function addIdentity(ctx: Ctx): void {
  const { out, input, serviceName, sessionId } = ctx;
  const userId = input.spanAttributes.string("user.id");
  const declared = ctx.prov("declared", "attribute");
  if (serviceName !== undefined) {
    const runtime = runtimeOf(input.scope.name);
    out.agents.push({
      serviceName,
      ...(runtime === undefined ? {} : { runtime }),
      prov: ctx.prov("declared", "resource"),
    });
  }
  if (userId !== undefined) {
    out.principals.push({ userRef: userId, prov: declared });
  }
  if (sessionId !== undefined) {
    const title = titleOf(input.spanAttributes.string(CONVERSATION_TITLE));
    out.conversations.push({
      conversationKey: sessionId,
      ...(userId === undefined ? {} : { userRef: userId }),
      ...(title === undefined ? {} : { title }),
      firstSeen: ctx.startedAt,
      lastSeen: ctx.endedAt,
      prov: declared,
    });
  }
}

/**
 * Tokens, model and provider of a span (`llm.token_count.*`, `llm.model_name`, `llm.provider`, else
 * `llm.system`). Cache and reasoning tokens are sub-counts of the prompt and completion ones, kept as reported.
 */
function usageOf(input: AdapterInput): {
  tokensIn?: number;
  tokensOut?: number;
  tokensCacheRead?: number;
  tokensCacheWrite?: number;
  tokensReasoning?: number;
  model?: string;
  provider?: string;
} {
  const attrs = input.spanAttributes;
  const counts = {
    tokensIn: tokenCount(attrs.number("llm.token_count.prompt")),
    tokensOut: tokenCount(attrs.number("llm.token_count.completion")),
    tokensCacheRead: tokenCount(
      attrs.number("llm.token_count.prompt_details.cache_read"),
    ),
    tokensCacheWrite: tokenCount(
      attrs.number("llm.token_count.prompt_details.cache_write"),
    ),
    tokensReasoning: tokenCount(
      attrs.number("llm.token_count.completion_details.reasoning"),
    ),
  };
  const model = nonEmpty(attrs.string("llm.model_name"));
  const provider =
    nonEmpty(attrs.string("llm.provider")) ??
    nonEmpty(attrs.string("llm.system"));
  return {
    ...Object.fromEntries(
      Object.entries(counts).filter(([, n]) => n !== undefined),
    ),
    ...(model === undefined ? {} : { model }),
    ...(provider === undefined ? {} : { provider }),
  };
}

/** Every AGENT and CHAIN is a turn candidate; `dedup` chooses (see its header). */
function addTurn(ctx: Ctx, kind: "AGENT" | "CHAIN"): void {
  const { span } = ctx.input;
  const p =
    kind === "AGENT"
      ? ctx.prov("declared", "span-kind")
      : ctx.prov("observed", "chain");
  ctx.out.turns.push({
    traceId: span.traceId,
    rootSpanId: span.spanId,
    parentSpanId: span.parentSpanId,
    kind: kind === "AGENT" ? "agent" : "chain",
    ...(ctx.sessionId === undefined ? {} : { conversationKey: ctx.sessionId }),
    ...(ctx.serviceName === undefined ? {} : { serviceName: ctx.serviceName }),
    startedAt: ctx.startedAt,
    endedAt: ctx.endedAt,
    ...usageOf(ctx.input),
    status: statusOfCode(span.status.code),
    prov: p,
  });
}

function addLlm(ctx: Ctx): void {
  const { span } = ctx.input;
  ctx.out.llmCalls.push({
    traceId: span.traceId,
    spanId: span.spanId,
    parentSpanId: span.parentSpanId,
    startedAt: ctx.startedAt,
    endedAt: ctx.endedAt,
    ...usageOf(ctx.input),
    prov: ctx.prov("declared", "span-kind"),
  });
}

function toolCallOf(
  ctx: Ctx,
  toolName: string,
  kind: ToolKind,
  p: Provenance,
): ToolCallDraft {
  const { span } = ctx.input;
  return {
    traceId: span.traceId,
    spanRef: span.spanId,
    parentSpanId: span.parentSpanId,
    toolName,
    kind,
    side: "client",
    remote: isRemoteCall(span.kind, ctx.input.spanAttributes.keys()),
    startedAt: ctx.startedAt,
    endedAt: ctx.endedAt,
    status: statusOfCode(span.status.code),
    prov: p,
  };
}

function addTool(ctx: Ctx): void {
  const { span, spanAttributes: attrs } = ctx.input;
  const p = ctx.prov("declared", "span-kind");
  ctx.out.toolCalls.push(
    toolCallOf(ctx, attrs.string("tool.name") ?? span.name, "tool", p),
  );
}

/** RETRIEVER and RERANKER: a tool call with the documents it returns as context items. */
function addDocumentTool(ctx: Ctx, kind: "retrieval" | "rerank"): void {
  const p = ctx.prov("declared", "span-kind");
  const name = kind === "retrieval" ? RETRIEVAL_SPAN : RERANK_TOOL;
  ctx.out.toolCalls.push(toolCallOf(ctx, name, kind, p));
  const prefix = kind === "retrieval" ? RETRIEVER_DOCS : RERANKER_DOCS;
  const docs = [...readDocuments(ctx.input, prefix).entries()].sort(
    ([a], [b]) => a - b,
  );
  const items = docs.flatMap(([rank, d]) =>
    d.id === undefined ? [] : [itemOf(ctx, rank, { ...d, id: d.id }, p)],
  );
  ctx.out.contextItems.push(...items);
}

function itemOf(
  ctx: Ctx,
  rank: number,
  d: RetrievedDoc & { id: string },
  p: Provenance,
): ContextItemDraft {
  return {
    traceId: ctx.input.span.traceId,
    toolSpanRef: ctx.input.span.spanId,
    rank,
    kind: "chunk",
    itemRef: d.id,
    ...(d.score === undefined ? {} : { score: d.score }),
    ...(d.declaredC1 === undefined ? {} : { declaredC1: d.declaredC1 }),
    ...(d.contentHash === undefined ? {} : { contentHash: d.contentHash }),
    prov: p,
  };
}
