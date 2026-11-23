/**
 * Mock data and view models of the M12 lineage mockups (C4 validity, C6 source state, the C6
 * metric card and the `stale_context` omission). These types are local to the mockups: the real
 * ones land in `shared/lineage.ts` (M12 T1-T4) and the views switch to them in T7.
 * Story: the agent answered a refund question from refunds-policy v1 while v2 was published.
 */

export const C6_STATES = ["current", "stale", "unknown", "ambiguous"] as const;
export type C6State = (typeof C6_STATES)[number];

export type C6Reason =
  | "hash_match"
  | "hash_mismatch"
  | "source_deleted"
  | "within_poll_window"
  | "resync_gap"
  | "multiple_sources"
  | "no_source_id"
  | "no_item_hash"
  | "source_not_observed"
  | "source_level_n1"
  | "no_source_signal";

export type C4Validity = "valid" | "not_valid" | "unknown" | "ambiguous";
export type C4Reason =
  | "in_interval"
  | "deleted_before_t"
  | "not_indexed_yet"
  | "never_observed"
  | "no_index_signal"
  | "multiple_indexes";

export type ObserverLevel = "N1" | "N2";

/** Source version that was published at the retrieval time, as the observer saw it. */
export interface PublishedAtT {
  version: string | null;
  hash: string | null;
  deleted: boolean;
  observedAt: string;
  since: string | null;
  pollIntervalS: number | null;
  level: ObserverLevel;
}

export interface ItemLineage {
  /** Retrieval time `t` (the tool call start). */
  t: string;
  c4: { validity: C4Validity; reason: C4Reason; index: string | null };
  c6: {
    state: C6State;
    reason: C6Reason;
    servedVersion: string | null;
    servedHash: string | null;
    published: PublishedAtT | null;
    confidence: "verified" | "observed" | null;
    method: string | null;
    /** Integration that would turn an unknown into a verdict; null when nothing unlocks it. */
    unlockedBy: string | null;
    evidenceIds: number[];
  };
}

export interface LineageChunk {
  rank: number;
  ref: string;
  score: number;
  sourceId: string | null;
  lineage: ItemLineage;
}

/** Time of day with milliseconds when present, UTC. */
export function clock(iso: string): string {
  const d = new Date(iso);
  const p = (n: number, w = 2) => String(n).padStart(w, "0");
  const ms = d.getUTCMilliseconds();
  const base = `${p(d.getUTCHours())}:${p(d.getUTCMinutes())}:${p(d.getUTCSeconds())}`;
  if (ms === 0) return base;
  return base + (ms / 1000).toString().slice(1);
}

/** Short form of a content hash for display. */
export function shortHash(h: string | null): string {
  return h ? h.slice(0, 8) : "none";
}

export const C6_LABEL: Record<C6State, string> = {
  current: "current",
  stale: "stale",
  ambiguous: "ambiguous",
  unknown: "unknown",
};

export const C4_LABEL: Record<C4Validity, string> = {
  valid: "in index",
  not_valid: "not in index",
  unknown: "index unknown",
  ambiguous: "indexes disagree",
};

/** Plain sentence of a verdict. Unknown and ambiguous always start with "can't tell". */
export function describeLineage(l: ItemLineage): string {
  const { c6, t } = l;
  const pub = c6.published;
  switch (c6.reason) {
    case "hash_match":
      return `Served text matches ${pub?.version ?? "the version"} published at ${clock(t)}.`;
    case "hash_mismatch":
      return `Served ${c6.servedVersion ?? "an old version"}, but ${pub?.version ?? "a newer version"} was the published version at ${clock(t)} (since ${pub ? clock(pub.observedAt) : "?"}).`;
    case "source_deleted":
      return `The source was deleted before ${clock(t)}. The agent used content that no longer existed.`;
    case "within_poll_window":
      return `Can't tell: the source changed between ${pub?.since ? clock(pub.since) : "?"} and ${pub ? clock(pub.observedAt) : "?"}, and this ran at ${clock(t)}. It may have been either version.`;
    case "resync_gap":
      return "Can't tell: the observer resynced, so changes inside the gap are not visible.";
    case "multiple_sources":
      return "Can't tell: two sources claim this id and publish different hashes.";
    case "no_source_id":
      return "Can't tell: the retriever did not declare which source this chunk comes from.";
    case "no_item_hash":
      return "Can't tell: neither the span nor the index declares the hash of the served text.";
    case "source_not_observed":
      return `Can't tell: the source was first observed at ${pub ? clock(pub.observedAt) : "?"}, after this retrieval.`;
    case "source_level_n1":
      return "Can't tell: the observer only sees metadata (N1) for this source, with no content hash.";
    case "no_source_signal":
      return "Can't tell: no source observer is connected to this environment.";
  }
}

/** Where the retrieval ran: 09:46:41.2 UTC on 22 Nov, as in the other turn mockups. */
const T = "2026-11-22T09:46:41.200Z";

function chunk(
  rank: number,
  ref: string,
  score: number,
  sourceId: string | null,
  lineage: Omit<ItemLineage, "t">,
): LineageChunk {
  return { rank, ref, score, sourceId, lineage: { t: T, ...lineage } };
}

const H_V1 = "8a1f03c9e2b7d4f1a6c05e93b8d2f7a1";
const H_V2 = "c41d7be0955a3f68d1e2a49c07b3f8e5";
const H_SHIP = "5e90b1d27c44a8f3e6b1092d4a7c8e10";
const H_RET_OLD = "b7d20e4f91a3c5686d0f12e7a94b3c58";
const H_RET_NEW = "19ce6a05d3f8b247e1c9a0d56b8f2e73";
const H_GIFT = "d03a8f2c6b19e5740a3c7d81f5e2b964";

/** Verdict of both refunds-policy chunks: v1 served while v2 was published. */
const REFUND_V1_STALE: Omit<ItemLineage, "t"> = {
  c4: { validity: "valid", reason: "in_interval", index: "kb-prod" },
  c6: {
    state: "stale",
    reason: "hash_mismatch",
    servedVersion: "v1",
    servedHash: H_V1,
    published: {
      version: "v2",
      hash: H_V2,
      deleted: false,
      observedAt: "2026-11-22T09:12:03.000Z",
      since: "2026-11-22T09:11:58.000Z",
      pollIntervalS: 5,
      level: "N2",
    },
    confidence: "verified",
    method: "span-hash",
    unlockedBy: null,
    evidenceIds: [20391, 20402],
  },
};

/** One retrieval of the featured turn with every kind of verdict. */
export const LINEAGE_CHUNKS: LineageChunk[] = [
  chunk(1, "kb/refunds-policy#c3", 0.91, "kb/refunds-policy", REFUND_V1_STALE),
  chunk(2, "kb/refunds-policy#c4", 0.84, "kb/refunds-policy", {
    ...REFUND_V1_STALE,
    c6: { ...REFUND_V1_STALE.c6, evidenceIds: [20391, 20403] },
  }),
  chunk(3, "kb/shipping-times#c1", 0.77, "kb/shipping-times", {
    c4: { validity: "valid", reason: "in_interval", index: "kb-prod" },
    c6: {
      state: "current",
      reason: "hash_match",
      servedVersion: "v9",
      servedHash: H_SHIP,
      published: {
        version: "v9",
        hash: H_SHIP,
        deleted: false,
        observedAt: "2026-11-21T16:02:44.000Z",
        since: "2026-11-21T16:02:39.000Z",
        pollIntervalS: 5,
        level: "N2",
      },
      confidence: "verified",
      method: "span-hash",
      unlockedBy: null,
      evidenceIds: [20388, 20404],
    },
  }),
  chunk(4, "kb/returns-window#c2", 0.71, "kb/returns-window", {
    c4: { validity: "valid", reason: "in_interval", index: "kb-prod" },
    c6: {
      state: "ambiguous",
      reason: "within_poll_window",
      servedVersion: "v6",
      servedHash: H_RET_OLD,
      published: {
        version: "v7",
        hash: H_RET_NEW,
        deleted: false,
        observedAt: "2026-11-22T09:46:43.000Z",
        since: "2026-11-22T09:46:38.000Z",
        pollIntervalS: 5,
        level: "N2",
      },
      confidence: "observed",
      method: "span-hash",
      unlockedBy: null,
      evidenceIds: [20396, 20409],
    },
  }),
  chunk(5, "kb/gift-cards#c1", 0.52, "kb/gift-cards", {
    c4: { validity: "not_valid", reason: "deleted_before_t", index: "kb-prod" },
    c6: {
      state: "stale",
      reason: "source_deleted",
      servedVersion: "v3",
      servedHash: H_GIFT,
      published: {
        version: null,
        hash: null,
        deleted: true,
        observedAt: "2026-11-22T08:20:11.000Z",
        since: "2026-11-22T08:20:06.000Z",
        pollIntervalS: 5,
        level: "N2",
      },
      confidence: "verified",
      method: "span-hash",
      unlockedBy: null,
      evidenceIds: [20380, 20411],
    },
  }),
  chunk(6, "chunk-7f3a09", 0.44, null, {
    c4: { validity: "unknown", reason: "never_observed", index: null },
    c6: {
      state: "unknown",
      reason: "no_source_id",
      servedVersion: null,
      servedHash: null,
      published: null,
      confidence: null,
      method: null,
      unlockedBy: "the retriever to declare ctxflow.source_id",
      evidenceIds: [20412],
    },
  }),
  chunk(7, "kb/invoices-faq#c1", 0.41, "kb/invoices-faq", {
    c4: { validity: "unknown", reason: "no_index_signal", index: null },
    c6: {
      state: "unknown",
      reason: "source_level_n1",
      servedVersion: "v2",
      servedHash: null,
      published: {
        version: null,
        hash: null,
        deleted: false,
        observedAt: "2026-11-22T09:30:00.000Z",
        since: null,
        pollIntervalS: null,
        level: "N1",
      },
      confidence: null,
      method: null,
      unlockedBy: "the source observer at level N2",
      evidenceIds: [20398, 20413],
    },
  }),
];

/** One example of every reason, for the legend section. */
export const REASON_EXAMPLES: { state: C6State; reason: C6Reason }[] = [
  { state: "current", reason: "hash_match" },
  { state: "stale", reason: "hash_mismatch" },
  { state: "stale", reason: "source_deleted" },
  { state: "ambiguous", reason: "within_poll_window" },
  { state: "ambiguous", reason: "resync_gap" },
  { state: "ambiguous", reason: "multiple_sources" },
  { state: "unknown", reason: "no_source_id" },
  { state: "unknown", reason: "no_item_hash" },
  { state: "unknown", reason: "source_not_observed" },
  { state: "unknown", reason: "source_level_n1" },
  { state: "unknown", reason: "no_source_signal" },
];

// ---------------------------------------------------------------------------------------------
// C6 metric card

export type C6Status = "available" | "partial" | "unavailable";

export interface C6Coverage {
  /** Items in the cut. */
  total: number;
  /** Items with a current or stale verdict. */
  known: number;
  ambiguous: number;
  unknownByReason: Partial<Record<C6Reason, number>>;
  /** Known items by observer level. */
  knownByLevel: Record<ObserverLevel, number>;
  sourcesKnown: number;
  sourcesRetrieved: number;
}

export interface C6Metric {
  status: C6Status;
  /** Stale items. */
  numerator: number | null;
  /** Current + stale. */
  denominator: number | null;
  ratio: number | null;
  /** Why it is partial or unavailable. */
  reason: string | null;
  unlockedBy: string | null;
  coverage: C6Coverage | null;
}

export const C6_METRIC: Record<
  "available" | "partial" | "noItemHash" | "noObserver",
  C6Metric
> = {
  available: {
    status: "available",
    numerator: 12,
    denominator: 61,
    ratio: 12 / 61,
    reason: null,
    unlockedBy: null,
    coverage: {
      total: 61,
      known: 61,
      ambiguous: 0,
      unknownByReason: {},
      knownByLevel: { N1: 0, N2: 61 },
      sourcesKnown: 5,
      sourcesRetrieved: 5,
    },
  },
  partial: {
    status: "partial",
    numerator: 9,
    denominator: 38,
    ratio: 9 / 38,
    reason:
      "14 of 52 items have no verdict. The rate counts only the 38 that do.",
    unlockedBy: "the source observer at level N2 on the other 2 sources",
    coverage: {
      total: 52,
      known: 38,
      ambiguous: 5,
      unknownByReason: {
        no_source_id: 4,
        source_not_observed: 3,
        source_level_n1: 2,
      },
      knownByLevel: { N1: 0, N2: 38 },
      sourcesKnown: 3,
      sourcesRetrieved: 5,
    },
  },
  noItemHash: {
    status: "unavailable",
    numerator: null,
    denominator: null,
    ratio: null,
    reason: "No item has a verdict: 56 of 56 items are unknown.",
    unlockedBy: "the retriever declares ctxflow.source_hash on its spans",
    coverage: {
      total: 56,
      known: 0,
      ambiguous: 0,
      unknownByReason: { no_item_hash: 56 },
      knownByLevel: { N1: 0, N2: 0 },
      sourcesKnown: 0,
      sourcesRetrieved: 4,
    },
  },
  noObserver: {
    status: "unavailable",
    numerator: null,
    denominator: null,
    ratio: null,
    reason: "The environment has no source observer (S10).",
    unlockedBy: "the source observer at level N2",
    coverage: null,
  },
};

// ---------------------------------------------------------------------------------------------
// stale_context omission

export interface StaleOmission {
  subject: string;
  reasonCode: C6Reason;
  reason: string;
  toolCallId: number;
  contextItemId: number;
  evidenceIds: number[];
}

/** Omissions `stale_context` of the featured turn: one per stale chunk. */
export const STALE_OMISSIONS: StaleOmission[] = [
  {
    subject: "kb/refunds-policy#c3",
    reasonCode: "hash_mismatch",
    reason:
      "Served refunds-policy v1, but v2 was published at 09:12:03, 34 minutes before the retrieval.",
    toolCallId: 301,
    contextItemId: 1,
    evidenceIds: [20391, 20402],
  },
  {
    subject: "kb/refunds-policy#c4",
    reasonCode: "hash_mismatch",
    reason:
      "Served refunds-policy v1, but v2 was published at 09:12:03, 34 minutes before the retrieval.",
    toolCallId: 301,
    contextItemId: 2,
    evidenceIds: [20391, 20403],
  },
  {
    subject: "kb/gift-cards#c1",
    reasonCode: "source_deleted",
    reason:
      "The source gift-cards was deleted at 08:20:11, before the retrieval.",
    toolCallId: 301,
    contextItemId: 5,
    evidenceIds: [20380, 20411],
  },
];

/** Conversation list rows with the stale_context count next to the other kinds. */
export const CONVERSATION_OMISSIONS = [
  { key: "e6162f04-5a3c-4b1e", turns: 9, other: 4, stale: 6 },
  { key: "bca31e69-77d0-4c8a", turns: 7, other: 2, stale: 6 },
  { key: "9d2f40a1-0e6b-41f7", turns: 5, other: 3, stale: 0 },
  { key: "41ac77e8-b2d9-4a05", turns: 3, other: 1, stale: null },
] as const;
