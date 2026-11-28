/**
 * Turn evaluation: picks the answer and the items of the span records of a trace and scores
 * them. A port of the SDK and collector evaluation; the turn vectors pin it. Pure.
 */
import type { Identity, SpanRecord } from "./extract";
import { scoreItems, trimStartBlank, type Doc, type ItemScore } from "./score";

/** The result for one turn: ids and scores only, no text. */
export interface TurnUsage {
  traceId: string;
  parentSpanId: string;
  identity: Identity;
  items: ItemScore[];
  threshold: number;
  complete: boolean;
  expectedRetrievals: number;
  foundRetrievals: number;
  /** The span the usage hangs from. */
  anchor: SpanRecord;
}

/** The record that ended last that `keep` accepts (the first of equals). */
function lastEnded(
  records: readonly SpanRecord[],
  keep: (r: SpanRecord) => boolean,
): SpanRecord | undefined {
  let best: SpanRecord | undefined;
  for (const r of records) {
    if (keep(r) && (best === undefined || r.endNs > best.endNs)) best = r;
  }
  return best;
}

/**
 * The turn's root: empty parent or remote-parent flag, else an `agent.turn` span; the one that
 * ended last. A span whose parent has not arrived is not a root.
 */
export function findRoot(
  records: readonly SpanRecord[],
): SpanRecord | undefined {
  const tops = records.filter((r) => r.parentId === "" || r.remoteParent);
  const pool = tops.length > 0 ? tops : records.filter((r) => r.isAgent);
  return lastEnded(pool, () => true);
}

function isJson(text: string): boolean {
  const t = trimStartBlank(text);
  return t.startsWith("{") || t.startsWith("[");
}

/**
 * A plain-text root `output.value` wins; else the output of the last model span; else a JSON
 * root output; else the `output.value` of the span that ended last.
 */
function pickAnswer(
  records: readonly SpanRecord[],
  root: SpanRecord | undefined,
): string {
  if (
    root !== undefined &&
    root.outputValue !== "" &&
    !isJson(root.outputValue)
  ) {
    return root.outputValue;
  }
  const llm = lastEnded(records, (r) => r.llmAnswer !== "");
  if (llm !== undefined) return llm.llmAnswer;
  if (root !== undefined && root.outputValue !== "") return root.outputValue;
  return lastEnded(records, (r) => r.outputValue !== "")?.outputValue ?? "";
}

/** The first value found per identity field, looking at the root first. */
function turnIdentity(
  records: readonly SpanRecord[],
  root: SpanRecord | undefined,
): Identity {
  const ordered = root === undefined ? records : [root, ...records];
  return {
    sessionId: ordered.find((r) => r.identity.sessionId !== undefined)?.identity
      .sessionId,
    userId: ordered.find((r) => r.identity.userId !== undefined)?.identity
      .userId,
    turn: ordered.find((r) => r.identity.turn !== undefined)?.identity.turn,
  };
}

/** One doc per id in first-seen order; a later duplicate only fills a missing text. */
function mergeDocs(docs: readonly Doc[]): Doc[] {
  const merged = new Map<string, Doc>();
  for (const d of docs) {
    const known = merged.get(d.id);
    if (known === undefined) merged.set(d.id, { ...d });
    else if (known.text === "") known.text = d.text;
  }
  return [...merged.values()];
}

/**
 * Scores the retrieved items of a turn against its answer. Returns undefined when there is no
 * answer text. The turn is complete when a root was seen, nothing was truncated and every
 * expected retrieval and item has text.
 */
export function evaluate(
  traceId: string,
  records: readonly SpanRecord[],
  root: SpanRecord | undefined,
  threshold: number,
  truncated: boolean,
): TurnUsage | undefined {
  const answer = pickAnswer(records, root);
  const anchor = root ?? lastEnded(records, () => true);
  if (answer === "" || anchor === undefined) return undefined;
  const docs = mergeDocs(records.flatMap((r) => r.docs));
  const scorable = docs.filter((d) => d.text !== "");
  const retrievals = records.filter((r) => r.isRetrieval);
  const found = retrievals.filter(
    (r) => r.docs.length === 0 || r.docs.some((d) => d.text !== ""),
  ).length;
  return {
    traceId,
    parentSpanId: anchor.spanId,
    identity: turnIdentity(records, root),
    items: scoreItems(answer, scorable, threshold),
    threshold,
    complete:
      root !== undefined &&
      !truncated &&
      found >= retrievals.length &&
      scorable.length === docs.length,
    expectedRetrievals: retrievals.length,
    foundRetrievals: found,
    anchor,
  };
}
