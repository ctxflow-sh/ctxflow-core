import { pickC1, type DeclaredC1 } from "../../semconv";
import { CUSTODY_HMAC_PREFIX, RETRIEVAL_SPAN } from "../../semconv/generated";
import {
  nanoToDate,
  statusOfCode,
  SHA256_HEX,
  docIndex,
  nonEmpty,
  stringifyScalars,
  tokenCount,
} from "../values";
import {
  emptyEntities,
  type Adapter,
  type AdapterInput,
  type Confidence,
  type ContextItemDraft,
  type Entities,
  type Provenance,
  type SignalKind,
  type ToolCallDraft,
  type ToolKind,
} from "../types";

const NAME = "openinference";
const VERSION = "2";

/** Document index segment; `docIndex` validates and bounds it. */
const INDEX = String.raw`(\d+)`;

/** Attribute prefix of the documents of a RETRIEVER and of a RERANKER (the documents it outputs). */
const RETRIEVER_DOCS = "retrieval.documents";
const RERANKER_DOCS = "reranker.output_documents";

/** Name of the tool call of a RERANKER span. */
const RERANK_TOOL = "rerank";

const escapeDots = (text: string): string =>
  text.replaceAll(".", String.raw`\.`);

/** Matchers of the document keys of one prefix: id, score, metadata and the custody hash of the content. */
function docMatchers(prefix: string): { key: RegExp; hmac: RegExp } {
  return {
    key: new RegExp(
      `^${escapeDots(prefix)}\\.${INDEX}\\.document\\.(id|score|metadata)$`,
    ),
    hmac: new RegExp(
      `^${escapeDots(CUSTODY_HMAC_PREFIX)}${escapeDots(prefix)}\\.${INDEX}\\.document\\.content$`,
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

const isNonEmptyObject = (v: unknown): boolean =>
  typeof v === "object" &&
  v !== null &&
  !Array.isArray(v) &&
  Object.keys(v).length > 0;

interface RetrievedDoc {
  id?: string;
  score?: number;
  declaredC1?: DeclaredC1;
  hasMetadata: boolean;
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
    d.hasMetadata = isNonEmptyObject(metadata);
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
  const { key: DOC_KEY, hmac: HMAC_DOC_CONTENT } = docMatchers(prefix);
  const docs = new Map<number, RetrievedDoc>();
  const doc = (i: number): RetrievedDoc => {
    let d = docs.get(i);
    if (d === undefined) {
      d = { hasMetadata: false };
      docs.set(i, d);
    }
    return d;
  };
  for (const key of attrs.keys()) {
    const hmac = HMAC_DOC_CONTENT.exec(key);
    if (hmac?.[1] !== undefined) {
      const i = docIndex(hmac[1]);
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
 *   hash from the custody key); RERANKER -> tool call `rerank` (kind rerank) whose items are the
 *   documents it outputs, `reranker.output_documents.{i}.document.*`. Content keys never reach
 *   the core: only ids, scores, filtered metadata, hashes and lengths.
 * - LLM -> an LLM call (`llm.model_name`, `llm.token_count.*`): `dedup` sums them into the turn
 *   when the turn span has no usage. `llm.token_count.*` on a turn span is its own usage.
 * - Identity: `gen_ai.conversation.id` or else `session.id` -> conversation, `user.id` -> principal, `service.name` -> agent.
 * - Signals per section 2.5: S1 turn, S2 identity, S3 tool, S4 documents with id and score, S5 item metadata,
 *   S6 content hash.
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
  signal: (s: SignalKind, p: Provenance) => void;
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
    signal: (s, p) => {
      out.signals.push({ signal: s, seenAt: startedAt, prov: p });
    },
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
    out.conversations.push({
      conversationKey: sessionId,
      ...(userId === undefined ? {} : { userRef: userId }),
      firstSeen: ctx.startedAt,
      lastSeen: ctx.endedAt,
      prov: declared,
    });
  }
  if (sessionId !== undefined || userId !== undefined) {
    ctx.signal("S2", declared);
  }
}

/** Tokens and model of a span (`llm.token_count.*`, `llm.model_name`). */
function usageOf(input: AdapterInput): {
  tokensIn?: number;
  tokensOut?: number;
  model?: string;
} {
  const attrs = input.spanAttributes;
  const tokensIn = tokenCount(attrs.number("llm.token_count.prompt"));
  const tokensOut = tokenCount(attrs.number("llm.token_count.completion"));
  const model = nonEmpty(attrs.string("llm.model_name"));
  return {
    ...(tokensIn === undefined ? {} : { tokensIn }),
    ...(tokensOut === undefined ? {} : { tokensOut }),
    ...(model === undefined ? {} : { model }),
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
  ctx.signal("S1", p);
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
  ctx.signal("S3", p);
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
  const shown = docs.filter(([, d]) => d.id !== undefined).map(([, d]) => d);
  if (shown.some((d) => d.score !== undefined)) ctx.signal("S4", p);
  if (shown.some((d) => d.hasMetadata)) ctx.signal("S5", p);
  if (shown.some((d) => d.contentHash !== undefined)) ctx.signal("S6", p);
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
