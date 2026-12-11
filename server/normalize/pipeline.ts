/**
 * Index events from the pipeline (ADR-013): the chunks an instrumented ingestion writes and
 * deletes, instead of an observer polling the customer's index. One span is not enough: the write
 * is `ingest.upsert` (ids and text hashes), the C1 and C2 keys of a written chunk are on the
 * `ingest.chunk` span of its document. They are joined per trace, by chunk id. Pure.
 */
import { boundKey } from "../trace/keys";
import type { IndexEventDraft, PipelineSpanDraft } from "../trace/types";

interface ChunkKeys {
  sourceId?: string;
  sourceVersion?: string;
  sourceHash?: string;
  idMode?: string;
  chunkerVersion?: string;
  embedModel?: string;
  textHash?: string;
  seq: number;
}

/** Chunk keys by chunk id, from the `ingest.chunk` spans of a trace. */
function chunkKeysById(
  spans: readonly PipelineSpanDraft[],
): Map<string, ChunkKeys> {
  const keys = new Map<string, ChunkKeys>();
  for (const s of spans) {
    if (s.kind !== "chunk") continue;
    s.ids.forEach((id, i) => {
      if (id === "") return;
      const textHash = s.textHashes[i];
      keys.set(id, {
        ...c1Of(s),
        ...(textHash ? { textHash } : {}),
        seq: s.seq,
      });
    });
  }
  return keys;
}

/** The write span may declare only the source id (Unstructured uploads): the chunk span completes it. */
function mergedC1(
  own: Omit<ChunkKeys, "seq" | "textHash">,
  known: ChunkKeys | undefined,
): Partial<ChunkKeys> {
  if (own.sourceId === undefined) return known ?? {};
  return known?.sourceId === own.sourceId ? { ...known, ...own } : own;
}

/** The event of one chunk of a write or delete span, with the keys the join found for it. */
function chunkEvent(
  s: PipelineSpanDraft,
  id: string,
  i: number,
  known: ChunkKeys | undefined,
): IndexEventDraft {
  const textHash = s.textHashes[i] || known?.textHash;
  const c1 = mergedC1(c1Of(s), known);
  const joined =
    known !== undefined && s.kind === "upsert" && known.seq !== s.seq;
  const seqs = joined ? [s.seq, known.seq].sort((a, b) => a - b) : [s.seq];
  return {
    indexName: boundKey(s.indexName),
    chunkId: boundKey(id),
    eventId: boundKey(`pipeline:${s.traceId}:${s.spanId}:${s.kind}:${id}`),
    op: s.kind === "delete" ? "delete" : "insert",
    level: textHash === undefined ? "N1" : "N2",
    observedAt: s.at,
    resync: false,
    origin: "pipeline",
    ...(textHash === undefined ? {} : { textHash }),
    ...(s.kind === "delete" ? {} : c1Keys(c1)),
    prov: { ...s.prov, evidenceSeqs: seqs },
  };
}

/**
 * Index events of the `ingest.upsert` and `ingest.delete` spans of one trace. Only the spans that
 * are new in the batch (`seq > after`) write events, plus the writes whose C1 comes from a chunk
 * span that is new (a chunk span that arrives after its write): the store enriches the row by its
 * event id. A write span that declares C1 itself keeps it, completed by the chunk span of the same
 * source. A delete of a whole document has no chunk ids: it is a source event, and the store
 * expands it to the chunks live at that time. The op of a write is `insert`; the
 * store turns it into `update` when the chunk already has an event.
 */
export function pipelineIndexEvents(
  spans: readonly PipelineSpanDraft[],
  after: number,
): IndexEventDraft[] {
  const keys = chunkKeysById(spans);
  const out: IndexEventDraft[] = [];
  for (const s of spans) {
    if (s.kind === "chunk") continue;
    s.ids.forEach((id, i) => {
      if (id === "") return;
      const known = keys.get(id);
      const isNew = s.seq > after || (known !== undefined && known.seq > after);
      if (isNew) out.push(chunkEvent(s, id, i, known));
    });
  }
  return out;
}

function c1Of(s: PipelineSpanDraft): Omit<ChunkKeys, "seq" | "textHash"> {
  const out: Omit<ChunkKeys, "seq" | "textHash"> = {};
  if (s.sourceId !== undefined) out.sourceId = s.sourceId;
  if (s.sourceVersion !== undefined) out.sourceVersion = s.sourceVersion;
  if (s.sourceHash !== undefined) out.sourceHash = s.sourceHash;
  if (s.idMode !== undefined) out.idMode = s.idMode;
  if (s.chunkerVersion !== undefined) out.chunkerVersion = s.chunkerVersion;
  if (s.embedModel !== undefined) out.embedModel = s.embedModel;
  return out;
}

/** The C1 and C2 keys of a chunk, without the join bookkeeping. */
function c1Keys(k: Partial<ChunkKeys>): Omit<ChunkKeys, "seq" | "textHash"> {
  const {
    sourceId,
    sourceVersion,
    sourceHash,
    idMode,
    chunkerVersion,
    embedModel,
  } = k;
  return {
    // The bounded key, as `source_event.source_id` stores it: the two tables join on it.
    ...(sourceId === undefined ? {} : { sourceId: boundKey(sourceId) }),
    ...(sourceVersion === undefined ? {} : { sourceVersion }),
    ...(sourceHash === undefined ? {} : { sourceHash }),
    ...(idMode === undefined ? {} : { idMode }),
    ...(chunkerVersion === undefined ? {} : { chunkerVersion }),
    ...(embedModel === undefined ? {} : { embedModel }),
  };
}
