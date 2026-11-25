/**
 * Index events from the pipeline (ADR-013): the chunks an instrumented ingestion writes and
 * deletes, instead of an observer polling the customer's index. One span is not enough: the write
 * is `ingest.upsert` (ids and text hashes), the C1 and C2 keys of a written chunk are on the
 * `ingest.chunk` span of its document. They are joined per trace, by chunk id. Pure.
 */
import { boundKey } from "./keys";
import type { IndexEventDraft, PipelineSpanDraft, Provenance } from "./types";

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

/**
 * Index events of the `ingest.upsert` and `ingest.delete` spans of one trace. Only the spans that
 * are new in the batch (`seq > after`) write events, plus the writes whose C1 comes from a chunk
 * span that is new (a chunk span that arrives after its write): the store enriches the row by its
 * event id. A write span that declares C1 itself keeps it. The op of a write is `insert`; the
 * store turns it into `update` when the chunk already has an event.
 */
export function pipelineIndexEvents(
  spans: readonly PipelineSpanDraft[],
  after: number,
): IndexEventDraft[] {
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
  const out: IndexEventDraft[] = [];
  for (const s of spans) {
    if (s.kind === "chunk") continue;
    if (s.kind === "delete" && s.ids.every((id) => id === "")) {
      // A delete of a document: `chunkId` is empty and the store expands it to the chunks of the
      // source that are live at that time.
      if (s.seq > after && s.sourceId !== undefined) {
        out.push({
          indexName: boundKey(s.indexName),
          chunkId: "",
          eventId: boundKey(`pipeline:${s.traceId}:${s.spanId}:delete:`),
          op: "delete",
          level: "N1",
          observedAt: s.at,
          resync: false,
          origin: "pipeline",
          sourceId: s.sourceId,
          ...(s.sourceVersion === undefined
            ? {}
            : { sourceVersion: s.sourceVersion }),
          prov: s.prov,
        });
      }
      continue;
    }
    s.ids.forEach((id, i) => {
      if (id === "") return;
      const known = keys.get(id);
      if (s.seq <= after && (known === undefined || known.seq <= after)) return;
      const textHash = s.textHashes[i] || known?.textHash;
      const own = c1Of(s);
      const c1 = own.sourceId === undefined ? (known ?? {}) : own;
      const seqs =
        known !== undefined && s.kind === "upsert" && known.seq !== s.seq
          ? [s.seq, known.seq].sort((a, b) => a - b)
          : [s.seq];
      const prov: Provenance = { ...s.prov, evidenceSeqs: seqs };
      out.push({
        indexName: boundKey(s.indexName),
        chunkId: boundKey(id),
        eventId: boundKey(`pipeline:${s.traceId}:${s.spanId}:${s.kind}:${id}`),
        op: s.kind === "delete" ? "delete" : "insert",
        level: textHash === undefined ? "N1" : "N2",
        observedAt: s.at,
        resync: false,
        origin: "pipeline",
        ...(textHash === undefined ? {} : { textHash }),
        ...(s.kind === "delete" ? {} : omitSeq(c1)),
        prov,
      });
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

function omitSeq(k: Partial<ChunkKeys>): Omit<ChunkKeys, "seq" | "textHash"> {
  const { seq: _seq, textHash: _textHash, ...rest } = k;
  return rest;
}
