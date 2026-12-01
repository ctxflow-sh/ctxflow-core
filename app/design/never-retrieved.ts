/**
 * Sample data of `/design/never-retrieved`, typed with the response of
 * `GET /api/environments/:environmentId/data/never-retrieved?level=documents|chunks`
 * (shared/data-views.ts). Ids, versions and counts only: never content.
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
  type NeverRetrieved,
  type NeverRetrievedItems,
} from "#shared/data-views";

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
      sourceTitle: null,
      indexCount: 1,
      liveChunks: 41,
      neverRetrievedChunks: 41,
      fullyNeverRetrieved: true,
      inIndexSince: "2026-11-15T08:12:00Z",
    },
    {
      sourceId: "kb/legacy-faq",
      sourceTitle: null,
      indexCount: 1,
      liveChunks: 3,
      neverRetrievedChunks: 3,
      fullyNeverRetrieved: true,
      inIndexSince: "2026-11-15T08:12:00Z",
    },
    {
      sourceId: "kb/pricing-tiers",
      sourceTitle: null,
      indexCount: 1,
      liveChunks: 18,
      neverRetrievedChunks: 11,
      fullyNeverRetrieved: false,
      inIndexSince: "2026-11-16T10:03:00Z",
    },
    {
      sourceId: null,
      sourceTitle: null,
      indexCount: 2,
      liveChunks: 57,
      neverRetrievedChunks: 57,
      fullyNeverRetrieved: true,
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
      sourceTitle: null,
      version: "d41d8cd9",
      inIndexSince: "2026-11-15T08:12:00Z",
    },
    {
      chunkId: "ch_04d2aa",
      indexName: "kb-main",
      sourceId: "kb/internal-hr",
      sourceTitle: null,
      version: "d41d8cd9",
      inIndexSince: "2026-11-15T08:12:00Z",
    },
    {
      chunkId: "ch_9f31c0",
      indexName: "kb-main",
      sourceId: "kb/pricing-tiers",
      sourceTitle: null,
      version: "7b3e91f2",
      inIndexSince: "2026-11-16T10:03:00Z",
    },
    {
      chunkId: "ch_a1c500",
      indexName: "faq-v2",
      sourceId: null,
      sourceTitle: null,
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
    guard: {
      matchRate: ratioOf(310, 310),
      s4Coverage: ratioOf(48, 48),
      complete: true,
    },
    total: TOTAL,
    page: DOCS,
  }),
};

/** Chunk level of the same response. */
export const AVAILABLE_CHUNKS: NeverRetrieved = {
  ...AVAILABLE_DOCS,
  result: available({
    guard: {
      matchRate: ratioOf(310, 310),
      s4Coverage: ratioOf(48, 48),
      complete: true,
    },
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
      guard: {
        matchRate: ratioOf(290, 310),
        s4Coverage: ratioOf(41, 48),
        complete: false,
      },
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
    guard: {
      matchRate: ratioOf(310, 310),
      s4Coverage: ratioOf(48, 48),
      complete: true,
    },
    total: ratioOf(0, 1856),
    page: { level: "documents", items: [], nextCursor: null },
  }),
};
