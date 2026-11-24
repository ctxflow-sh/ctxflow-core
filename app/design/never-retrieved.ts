/**
 * Sample data of `/design/never-retrieved`, typed with the PROPOSED response of
 * `GET /api/environments/:environmentId/data/never-retrieved?level=documents|chunks`
 * (proposal 8). Ids, versions and counts only: never content.
 */
import {
  OBSERVER_DOCS,
  S4_UNLOCK,
  S9_UNLOCK,
  available,
  partial,
  ratioOf,
  unavailable,
  type AppliedRange,
  type Figure,
  type Ratio,
} from "@/design/data-views";

/** The guard against a false 0: do the retrieved ids exist in the index? */
export interface MatchGuard {
  /** Retrieved `item_ref`s in the range that exist in the index, over all retrieved. */
  matchRate: Ratio;
  /** S4 coverage: retrievals with ids, over retrievals. */
  s4Coverage: Ratio;
}

export interface NeverDocumentRow {
  /** Null is the "unknown source" row: live chunks that declare no `source_id`. */
  sourceId: string | null;
  indexName: string;
  liveChunks: number;
  neverRetrievedChunks: number;
  /** Oldest "in the index since" of its chunks. */
  inIndexSince: string;
}

export interface NeverChunkRow {
  chunkId: string;
  indexName: string;
  sourceId: string | null;
  version: string | null;
  inIndexSince: string;
}

export type NeverRetrievedItems =
  | { level: "documents"; items: NeverDocumentRow[]; nextCursor: string | null }
  | { level: "chunks"; items: NeverChunkRow[]; nextCursor: string | null };

export interface NeverRetrievedContent {
  guard: MatchGuard;
  /** Never retrieved live chunks over live chunks in the range. */
  total: Ratio;
  page: NeverRetrievedItems;
}

export interface NeverRetrieved {
  environmentId: string;
  range: AppliedRange;
  result: Figure<NeverRetrievedContent>;
}

const ENV = "env_prod_8c1f";
const RANGE: AppliedRange = {
  from: "2026-11-17T00:00:00Z",
  to: "2026-11-24T00:00:00Z",
  defaulted: false,
  label: "17 Nov to 24 Nov",
};

const DOCS: NeverRetrievedItems = {
  level: "documents",
  nextCursor: "eyJrIjoia2IvbGVnYWN5LWZhcSJ9",
  items: [
    {
      sourceId: "kb/internal-hr",
      indexName: "kb-main",
      liveChunks: 41,
      neverRetrievedChunks: 41,
      inIndexSince: "2026-11-15T08:12:00Z",
    },
    {
      sourceId: "kb/legacy-faq",
      indexName: "kb-main",
      liveChunks: 3,
      neverRetrievedChunks: 3,
      inIndexSince: "2026-11-15T08:12:00Z",
    },
    {
      sourceId: "kb/pricing-tiers",
      indexName: "kb-main",
      liveChunks: 18,
      neverRetrievedChunks: 11,
      inIndexSince: "2026-11-16T10:03:00Z",
    },
    {
      sourceId: null,
      indexName: "faq-v2",
      liveChunks: 57,
      neverRetrievedChunks: 57,
      inIndexSince: "2026-11-15T08:12:00Z",
    },
  ],
};

const CHUNKS: NeverRetrievedItems = {
  level: "chunks",
  nextCursor: "eyJrIjoiY2hfMDRkMiJ9",
  items: [
    {
      chunkId: "ch_04d2a9",
      indexName: "kb-main",
      sourceId: "kb/internal-hr",
      version: "d41d8cd9",
      inIndexSince: "2026-11-15T08:12:00Z",
    },
    {
      chunkId: "ch_04d2aa",
      indexName: "kb-main",
      sourceId: "kb/internal-hr",
      version: "d41d8cd9",
      inIndexSince: "2026-11-15T08:12:00Z",
    },
    {
      chunkId: "ch_9f31c0",
      indexName: "kb-main",
      sourceId: "kb/pricing-tiers",
      version: "7b3e91f2",
      inIndexSince: "2026-11-16T10:03:00Z",
    },
    {
      chunkId: "ch_a1c500",
      indexName: "faq-v2",
      sourceId: null,
      version: null,
      inIndexSince: "2026-11-15T08:12:00Z",
    },
  ],
};

const TOTAL = ratioOf(112, 1856);

/** Retrieved ids all match the index and S4 covers every retrieval. */
export const AVAILABLE_DOCS: NeverRetrieved = {
  environmentId: ENV,
  range: RANGE,
  result: available({
    guard: { matchRate: ratioOf(310, 310), s4Coverage: ratioOf(48, 48) },
    total: TOTAL,
    page: DOCS,
  }),
};

/** Chunk level of the same response. */
export const AVAILABLE_CHUNKS: NeverRetrieved = {
  ...AVAILABLE_DOCS,
  result: available({
    guard: { matchRate: ratioOf(310, 310), s4Coverage: ratioOf(48, 48) },
    total: TOTAL,
    page: CHUNKS,
  }),
};

/** Match rate below 100 %, S4 below 100 %: the list can overstate what is never retrieved. */
export const PARTIAL: NeverRetrieved = {
  environmentId: ENV,
  range: RANGE,
  result: partial(
    {
      guard: { matchRate: ratioOf(290, 310), s4Coverage: ratioOf(41, 48) },
      total: TOTAL,
      page: DOCS,
    },
    "Some retrieved ids are not chunk ids of the index, and some retrievals carry no ids: chunks that were retrieved may be listed here.",
    S4_UNLOCK,
    OBSERVER_DOCS.S9,
  ),
};

/** Retrievals exist, none matches an index chunk id: the retriever does not return `chunk_id`. */
export const ZERO_MATCH: NeverRetrieved = {
  environmentId: ENV,
  range: RANGE,
  result: unavailable(
    "Retrieved ids do not match the index chunk ids: the retriever does not return the chunk_id. Every chunk would look never retrieved.",
    "Retriever spans whose document.id is the index chunk_id (ctxflow-otel retriever spans)",
    OBSERVER_DOCS.S9,
  ),
};

/** Without S4 or S9. */
export const NO_SIGNAL: NeverRetrieved = {
  environmentId: ENV,
  range: { ...RANGE, from: null, to: null, label: "All time" },
  result: unavailable(
    "Needs the retrieval ids of the agent and the index chunks.",
    `${S4_UNLOCK}; ${S9_UNLOCK}`,
    OBSERVER_DOCS.S9,
  ),
};

/** Every live chunk was retrieved: a real, known zero. */
export const ALL_RETRIEVED: NeverRetrieved = {
  environmentId: ENV,
  range: RANGE,
  result: available({
    guard: { matchRate: ratioOf(310, 310), s4Coverage: ratioOf(48, 48) },
    total: ratioOf(0, 1856),
    page: { level: "documents", items: [], nextCursor: null },
  }),
};
