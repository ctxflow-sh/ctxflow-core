/**
 * What the usage scorer keeps of a span: the model's answer, the `output.value`, the retrieved
 * items and the turn identity, read from the attributes of the three dialects (OpenInference,
 * OpenLLMetry, OTel GenAI). A port of the SDK and collector extraction; the turn vectors
 * (`server/semconv/conformance/usage-turns.json`) pin it. Pure.
 *
 * Attribute values are plain JSON values, with an integer as a `bigint` (or a whole `number`):
 * the type tells an integer id from a string id.
 */
import { asText, type Doc } from "./score";

const AGENT_TURN_SPAN = "agent.turn";
const RETRIEVAL_SPAN = "retrieval";
const SESSION_ID = "session.id";
const CONVERSATION_ID = "gen_ai.conversation.id";
const USER_ID = "user.id";
const TURN = "ctxflow.turn";
const GENAI_OPERATION = "gen_ai.operation.name";
const SPAN_KIND = "openinference.span.kind";
const RETRIEVAL_OPERATION = "retrieval";
/** Longest session or user id kept, in characters; a longer one is dropped. */
const MAX_IDENTITY_LENGTH = 256;
/** `SpanFlags.SPAN_FLAGS_PARENT_IS_REMOTE_MASK` of OTLP. */
export const PARENT_IS_REMOTE_MASK = 0x200;

const DOC_KEY =
  /^(?:retrieval\.documents|reranker\.output_documents)\.(\d+)\.document\.(id|content|score)$/;
const OI_CONTENT =
  /^llm\.output_messages\.(\d+)\.message\.(?:content|contents\.(\d+)\.message_content\.text)$/;
const OLL_CONTENT = /^gen_ai\.completion\.(\d+)\.content$/;

const RETRIEVAL_KINDS: ReadonlySet<unknown> = new Set([
  "RETRIEVER",
  "RERANKER",
]);
const NON_ANSWER_KINDS: ReadonlySet<unknown> = new Set([
  "RETRIEVER",
  "RERANKER",
  "TOOL",
  "EMBEDDING",
]);

const INT64_MIN = -(2n ** 63n);
const INT64_MAX = 2n ** 63n - 1n;

/** A span as the scorer reads it: ids as lowercase hex, `parentId` empty for a trace root. */
export interface RawSpan {
  spanId: string;
  parentId: string;
  endNs: bigint;
  name: string;
  remoteParent: boolean;
  attrs: Readonly<Record<string, unknown>>;
}

/** The turn identity found on a span; an absent value is `undefined`. */
export interface Identity {
  sessionId: string | undefined;
  userId: string | undefined;
  turn: number | undefined;
}

/** What is kept of a span (no attributes). An empty `llmAnswer` or `outputValue` means none. */
export interface SpanRecord {
  spanId: string;
  parentId: string;
  endNs: bigint;
  remoteParent: boolean;
  isAgent: boolean;
  isRetrieval: boolean;
  llmAnswer: string;
  outputValue: string;
  docs: Doc[];
  identity: Identity;
}

function isRecord(value: unknown): value is Record<string, unknown> {
  return typeof value === "object" && value !== null && !Array.isArray(value);
}

/** The id rule of the SDK: a string as stored, an integer as its digits, anything else no id (""). */
export function asId(value: unknown): string {
  if (typeof value === "string") return value;
  if (typeof value === "bigint") {
    return value >= INT64_MIN && value <= INT64_MAX ? value.toString() : "";
  }
  if (typeof value === "number" && Number.isSafeInteger(value)) {
    return value.toString();
  }
  return "";
}

/** Parses an index of a key; undefined when it is out of the safe range. */
function asIndex(digits: string | undefined): number | undefined {
  if (digits === undefined) return undefined;
  const n = Number(digits);
  return Number.isSafeInteger(n) ? n : undefined;
}

/** Texts by (i, j) joined in that order with newlines. */
function orderedText(
  found: ReadonlyMap<string, string>,
  order: Map<string, [number, number]>,
): string {
  return [...found.keys()]
    .sort((a, b) => {
      const [ai = 0, aj = 0] = order.get(a) ?? [];
      const [bi = 0, bj = 0] = order.get(b) ?? [];
      return ai - bi || aj - bj;
    })
    .map((k) => found.get(k) ?? "")
    .join("\n");
}

/** The text parts of `gen_ai.output.messages` (a JSON string or a structured value). */
function genaiText(raw: unknown): string {
  let parsed: unknown = raw;
  if (typeof raw === "string") {
    try {
      parsed = JSON.parse(raw);
    } catch {
      return asText(raw);
    }
  }
  const messages: unknown[] = Array.isArray(parsed) ? parsed : [parsed];
  const texts: string[] = [];
  for (const message of messages) {
    if (!isRecord(message)) continue;
    const parts = message.parts;
    if (Array.isArray(parts)) {
      for (const part of parts) {
        if (!isRecord(part)) continue;
        const text = asText(part.content);
        if (text !== "") texts.push(text);
      }
    } else {
      const text = asText(message.content);
      if (text !== "") texts.push(text);
    }
  }
  return texts.join("\n");
}

/** The model output text: message content, legacy completions or GenAI messages. */
function llmAnswer(attrs: Readonly<Record<string, unknown>>): string {
  const found = new Map<string, string>();
  const legacy = new Map<string, string>();
  const order = new Map<string, [number, number]>();
  for (const [key, value] of Object.entries(attrs)) {
    const text = asText(value);
    if (text === "") continue;
    const oi = OI_CONTENT.exec(key);
    if (oi !== null) {
      const i = asIndex(oi[1]);
      const j = oi[2] === undefined ? 0 : (asIndex(oi[2]) ?? 0);
      if (i !== undefined) {
        order.set(`o${i},${j}`, [i, j]);
        found.set(`o${i},${j}`, text);
      }
      continue;
    }
    const oll = OLL_CONTENT.exec(key);
    const i = asIndex(oll?.[1]);
    if (i !== undefined) {
      order.set(`l${i}`, [i, 0]);
      legacy.set(`l${i}`, text);
    }
  }
  return (
    orderedText(found, order) ||
    orderedText(legacy, order) ||
    genaiText(attrs["gen_ai.output.messages"])
  );
}

function outputValue(attrs: Readonly<Record<string, unknown>>): string {
  if (NON_ANSWER_KINDS.has(attrs[SPAN_KIND])) return "";
  return asText(attrs["output.value"]);
}

/** Items of `retrieval.documents.N.*` and `reranker.output_documents.N.*`, ordered by key group and index. */
function indexedDocs(attrs: Readonly<Record<string, unknown>>): Doc[] {
  interface Slot {
    prefix: string;
    index: number;
    fields: Map<string, unknown>;
  }
  const slots = new Map<string, Slot>();
  for (const [key, value] of Object.entries(attrs)) {
    const m = DOC_KEY.exec(key);
    if (m === null) continue;
    const index = asIndex(m[1]);
    const field = m[2];
    if (index === undefined || field === undefined) continue;
    const prefix = key.slice(0, key.indexOf(".document."));
    const group = prefix.slice(0, prefix.lastIndexOf("."));
    const id = `${group}\u0000${index}`;
    const slot = slots.get(id) ?? { prefix: group, index, fields: new Map() };
    slot.fields.set(field, value);
    slots.set(id, slot);
  }
  const ordered = [...slots.values()].sort((a, b) =>
    a.prefix === b.prefix ? a.index - b.index : a.prefix < b.prefix ? -1 : 1,
  );
  const docs: Doc[] = [];
  for (const slot of ordered) {
    const id = asId(slot.fields.get("id"));
    if (id !== "") docs.push({ id, text: asText(slot.fields.get("content")) });
  }
  return docs;
}

/** Reviver that keeps an integer literal as a `bigint`, so a large integer id keeps its digits. */
function keepIntegers(
  _key: string,
  value: unknown,
  context?: { source?: string },
): unknown {
  const source = context?.source;
  if (
    typeof value === "number" &&
    source !== undefined &&
    /^-?\d+$/.test(source)
  ) {
    return BigInt(source);
  }
  return value;
}

/** The documents of `gen_ai.retrieval.documents` (a JSON string or a native list). */
function genaiDocs(raw: unknown): Doc[] {
  let parsed: unknown = raw;
  if (typeof raw === "string") {
    try {
      parsed = JSON.parse(raw, keepIntegers);
    } catch {
      return [];
    }
  }
  if (!Array.isArray(parsed)) return [];
  const docs: Doc[] = [];
  for (const entry of parsed as unknown[]) {
    if (!isRecord(entry)) continue;
    const id = asId(entry.id);
    if (id === "") continue;
    const text = asText(entry.content) || asText(entry.text);
    docs.push({ id, text });
  }
  return docs;
}

function identityOf(attrs: Readonly<Record<string, unknown>>): Identity {
  const session = asText(attrs[SESSION_ID]) || asText(attrs[CONVERSATION_ID]);
  const user = asText(attrs[USER_ID]);
  const turn = attrs[TURN];
  const kept = (value: string): string | undefined =>
    value === "" || [...value].length > MAX_IDENTITY_LENGTH ? undefined : value;
  return {
    sessionId: kept(session),
    userId: kept(user),
    turn:
      typeof turn === "bigint"
        ? Number(turn)
        : typeof turn === "number" && Number.isSafeInteger(turn)
          ? turn
          : undefined,
  };
}

/** The compact record of a span. A span whose content cannot be parsed yields no text. */
export function extract(span: RawSpan): SpanRecord {
  const { attrs } = span;
  const docs = [
    ...indexedDocs(attrs),
    ...genaiDocs(attrs["gen_ai.retrieval.documents"]),
  ];
  return {
    spanId: span.spanId,
    parentId: span.parentId,
    endNs: span.endNs,
    remoteParent: span.remoteParent,
    isAgent: span.name === AGENT_TURN_SPAN,
    isRetrieval:
      docs.length > 0 ||
      RETRIEVAL_KINDS.has(attrs[SPAN_KIND]) ||
      span.name === RETRIEVAL_SPAN ||
      attrs[GENAI_OPERATION] === RETRIEVAL_OPERATION,
    llmAnswer: llmAnswer(attrs),
    outputValue: outputValue(attrs),
    docs,
    identity: identityOf(attrs),
  };
}
