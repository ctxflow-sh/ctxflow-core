import { pickC1, type DeclaredC1 } from "../../semconv";
import { CUSTODY_HMAC_PREFIX, RETRIEVAL_SPAN } from "../../semconv/generated";
import {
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
  type Entities,
  type Provenance,
  type SignalKind,
} from "../types";

const NAME = "openinference";
const VERSION = "1";

/** Document index segment; `docIndex` validates and bounds it. */
const INDEX = String.raw`(\d+)`;
const DOC_KEY = new RegExp(
  `^retrieval\\.documents\\.${INDEX}\\.document\\.(id|score|metadata)$`,
);
const HMAC_DOC_CONTENT = new RegExp(
  `^${CUSTODY_HMAC_PREFIX.replaceAll(".", "\\.")}retrieval\\.documents\\.${INDEX}\\.document\\.content$`,
);

const nanosToDate = (nanos: string): Date =>
  new Date(Number(BigInt(nanos) / 1_000_000n));

const statusOf = (code: number): "ok" | "error" | "unset" =>
  code === 1 ? "ok" : code === 2 ? "error" : "unset";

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

/** Documents of a RETRIEVER span by index (`retrieval.documents.{i}.document.*`). */
function readDocuments(input: AdapterInput): Map<number, RetrievedDoc> {
  const attrs = input.spanAttributes;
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
    if (found === null || i === undefined) continue;
    const d = doc(i);
    if (found[2] === "id") {
      const id = nonEmpty(attrs.string(key));
      if (id !== undefined) d.id = id;
    } else if (found[2] === "score") {
      const score = attrs.number(key);
      if (score !== undefined) d.score = score;
    } else {
      const metadata = metadataOf(attrs.json(key));
      d.hasMetadata = isNonEmptyObject(metadata);
      const c1 = pickC1(stringifyScalars(metadata));
      if (c1 !== undefined) d.declaredC1 = c1;
    }
  }
  return docs;
}

/**
 * OpenInference adapter (M06 T4), semantic conventions 0.1.46. Detected by `openinference.span.kind`.
 *
 * - AGENT -> turn (declared); every CHAIN -> turn candidate (observed): the stage `dedup` keeps the
 *   outermost root of the trace.
 * - TOOL -> tool call (`tool.name`); RETRIEVER -> tool call named `retrieval` plus one context
 *   item per `retrieval.documents.{i}` (id, score, C1 declared in the metadata, content hash from
 *   the custody key). Content keys never reach the core: only ids, scores, filtered metadata,
 *   hashes and lengths.
 * - `llm.token_count.*` is read on the turn span only (an LLM span is not the turn).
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
    const { seq, span, scope, spanAttributes: attrs } = input;
    const kind = attrs.string("openinference.span.kind");
    const out: Entities = emptyEntities();
    if (kind === undefined) return out;

    const prov = (confidence: Confidence, method: string): Provenance => ({
      confidence,
      method,
      adapter: NAME,
      adapterVersion: VERSION,
      evidenceSeqs: [seq],
    });
    const startedAt = nanosToDate(span.startTimeUnixNano);
    const endedAt = nanosToDate(span.endTimeUnixNano);
    const signal = (s: SignalKind, p: Provenance): void => {
      out.signals.push({ signal: s, seenAt: startedAt, prov: p });
    };

    const serviceName = input.resourceAttributes.string("service.name");
    // Same rule for every adapter: `gen_ai.conversation.id` first, then `session.id`.
    const sessionId =
      attrs.string("gen_ai.conversation.id") ?? attrs.string("session.id");
    const userId = attrs.string("user.id");
    const declared = prov("declared", "attribute");
    if (serviceName !== undefined) {
      const runtime = runtimeOf(scope.name);
      out.agents.push({
        serviceName,
        ...(runtime === undefined ? {} : { runtime }),
        prov: prov("declared", "resource"),
      });
    }
    if (userId !== undefined) {
      out.principals.push({ userRef: userId, prov: declared });
    }
    if (sessionId !== undefined) {
      out.conversations.push({
        conversationKey: sessionId,
        ...(serviceName === undefined ? {} : { serviceName }),
        ...(userId === undefined ? {} : { userRef: userId }),
        firstSeen: startedAt,
        lastSeen: endedAt,
        prov: declared,
      });
    }
    if (sessionId !== undefined || userId !== undefined) signal("S2", declared);

    // Every CHAIN is a candidate: the root rule of `dedup` keeps the outermost.
    if (kind === "AGENT" || kind === "CHAIN") {
      const p =
        kind === "AGENT"
          ? prov("declared", "span-kind")
          : prov("observed", "chain");
      const tokensIn = tokenCount(attrs.number("llm.token_count.prompt"));
      const tokensOut = tokenCount(attrs.number("llm.token_count.completion"));
      out.turns.push({
        traceId: span.traceId,
        rootSpanId: span.spanId,
        parentSpanId: span.parentSpanId,
        ...(sessionId === undefined ? {} : { conversationKey: sessionId }),
        ...(serviceName === undefined ? {} : { serviceName }),
        startedAt,
        endedAt,
        ...(tokensIn === undefined ? {} : { tokensIn }),
        ...(tokensOut === undefined ? {} : { tokensOut }),
        status: statusOf(span.status.code),
        prov: p,
      });
      signal("S1", p);
    }

    if (kind === "TOOL") {
      const p = prov("declared", "span-kind");
      out.toolCalls.push({
        traceId: span.traceId,
        spanRef: span.spanId,
        parentSpanId: span.parentSpanId,
        toolName: attrs.string("tool.name") ?? span.name,
        side: "client",
        status: statusOf(span.status.code),
        prov: p,
      });
      signal("S3", p);
    }

    if (kind === "RETRIEVER") {
      const p = prov("declared", "span-kind");
      out.toolCalls.push({
        traceId: span.traceId,
        spanRef: span.spanId,
        parentSpanId: span.parentSpanId,
        toolName: RETRIEVAL_SPAN,
        side: "client",
        status: statusOf(span.status.code),
        prov: p,
      });
      let withScoredId = false;
      let withMetadata = false;
      let withHash = false;
      const docs = [...readDocuments(input).entries()].sort(
        ([a], [b]) => a - b,
      );
      for (const [rank, d] of docs) {
        if (d.id === undefined) continue;
        withScoredId ||= d.score !== undefined;
        withMetadata ||= d.hasMetadata;
        withHash ||= d.contentHash !== undefined;
        out.contextItems.push({
          traceId: span.traceId,
          toolSpanRef: span.spanId,
          rank,
          kind: "chunk",
          itemRef: d.id,
          ...(d.score === undefined ? {} : { score: d.score }),
          ...(d.declaredC1 === undefined ? {} : { declaredC1: d.declaredC1 }),
          ...(d.contentHash === undefined
            ? {}
            : { contentHash: d.contentHash }),
          prov: p,
        });
      }
      if (withScoredId) signal("S4", p);
      if (withMetadata) signal("S5", p);
      if (withHash) signal("S6", p);
    }
    return out;
  },
};
