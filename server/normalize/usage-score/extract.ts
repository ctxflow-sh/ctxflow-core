/**
 * What the usage scorer keeps of a span: the model's answer, the `output.value`, the retrieved
 * items and the turn identity, read from the attributes of the three dialects (OpenInference,
 * OpenLLMetry, OTel GenAI). A port of the SDK and collector extraction; the turn vectors
 * (`server/semconv/conformance/usage-turns.json`) pin it. Pure.
 *
 * Attribute values are plain JSON values, with an integer as a `bigint` and a float as a
 * `number`: the type tells an integer id from a float, which is no id, and from a string id.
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
function asId(value: unknown): string {
  if (typeof value === "string") return value;
  if (typeof value === "bigint") {
    return value >= INT64_MIN && value <= INT64_MAX ? value.toString() : "";
  }
  return "";
}

/** Parses an index of a key; undefined when it is out of the safe range. */
function asIndex(digits: string | undefined): number | undefined {
  if (digits === undefined) return undefined;
  const n = Number(digits);
  return Number.isSafeInteger(n) ? n : undefined;
}

/** A text at position (i, j) of the model output. */
interface Positioned {
  i: number;
  j: number;
  text: string;
}

/** The texts in order of (i, j), joined with newlines; a repeated position keeps the last text. */
function orderedText(found: readonly Positioned[]): string {
  const byPosition = new Map<string, Positioned>();
  for (const p of found) byPosition.set(`${p.i},${p.j}`, p);
  return [...byPosition.values()]
    .sort((a, b) => a.i - b.i || a.j - b.j)
    .map((p) => p.text)
    .join("\n");
}

/** The text parts of one GenAI output message: its `parts` contents, or its own content. */
function messageTexts(message: unknown): string[] {
  if (!isRecord(message)) return [];
  const contents: unknown[] = Array.isArray(message.parts)
    ? message.parts.map((part: unknown) =>
        isRecord(part) ? part.content : undefined,
      )
    : [message.content];
  return contents.map(asText).filter((text) => text !== "");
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
  return messages.flatMap(messageTexts).join("\n");
}

/** The model output text: message content, legacy completions or GenAI messages. */
function llmAnswer(attrs: Readonly<Record<string, unknown>>): string {
  const found: Positioned[] = [];
  const legacy: Positioned[] = [];
  for (const [key, value] of Object.entries(attrs)) {
    const text = asText(value);
    if (text === "") continue;
    const oi = OI_CONTENT.exec(key);
    const i = asIndex((oi ?? OLL_CONTENT.exec(key))?.[1]);
    if (i === undefined) continue;
    if (oi === null) legacy.push({ i, j: 0, text });
    else found.push({ i, j: asIndex(oi[2]) ?? 0, text });
  }
  return (
    orderedText(found) ||
    orderedText(legacy) ||
    genaiText(attrs["gen_ai.output.messages"])
  );
}

function outputValue(attrs: Readonly<Record<string, unknown>>): string {
  if (NON_ANSWER_KINDS.has(attrs[SPAN_KIND])) return "";
  return asText(attrs["output.value"]);
}

function compareText(a: string, b: string): number {
  if (a === b) return 0;
  return a < b ? -1 : 1;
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
  const ordered = [...slots.values()].sort(
    (a, b) => compareText(a.prefix, b.prefix) || a.index - b.index,
  );
  const docs: Doc[] = [];
  for (const slot of ordered) {
    const id = asId(slot.fields.get("id"));
    if (id !== "") docs.push({ id, text: asText(slot.fields.get("content")) });
  }
  return docs;
}

/**
 * Reviver that turns an integer literal into a `bigint` (so a large id keeps its digits) and
 * leaves any other number (`1.0`, `1e3`) a float, which is no id. A runtime that gives no source
 * text of the literal reads a whole safe number as an integer.
 */
function keepIntegers(
  _key: string,
  value: unknown,
  context?: { source?: string },
): unknown {
  if (typeof value !== "number") return value;
  const source = context?.source;
  if (source === undefined) {
    return Number.isSafeInteger(value) ? BigInt(value) : value;
  }
  return /^-?\d+$/.test(source) ? BigInt(source) : value;
}

/** Parses JSON with every integer literal as a `bigint`; throws like `JSON.parse`. */
export function parseJsonKeepingIntegers(text: string): unknown {
  return JSON.parse(text, keepIntegers);
}

/** The documents of `gen_ai.retrieval.documents` (a JSON string or a native list). */
function genaiDocs(raw: unknown): Doc[] {
  let parsed: unknown = raw;
  if (typeof raw === "string") {
    try {
      parsed = parseJsonKeepingIntegers(raw);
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

/** The turn number: an integer attribute, else undefined. */
function turnOf(value: unknown): number | undefined {
  return typeof value === "bigint" ? Number(value) : undefined;
}

/** A session or user id kept as is, or undefined when it is empty or over the limit. */
function keptId(value: string): string | undefined {
  if (value === "" || [...value].length > MAX_IDENTITY_LENGTH) return undefined;
  return value;
}

function identityOf(attrs: Readonly<Record<string, unknown>>): Identity {
  return {
    sessionId: keptId(
      asText(attrs[SESSION_ID]) || asText(attrs[CONVERSATION_ID]),
    ),
    userId: keptId(asText(attrs[USER_ID])),
    turn: turnOf(attrs[TURN]),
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
