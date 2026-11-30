/**
 * Sample data of the M12 lineage mockups (C4 validity, C6 source state, the C6 metric card and
 * the `stale_context` omission), in the types of the real contract (`shared/`): the mockup page
 * renders the real components with it.
 * Story: the agent answered a refund question from refunds-policy v1 while v2 was published.
 */
import {
  DECLARED_SOURCE_HASH,
  DECLARED_SOURCE_ID,
  DECLARED_SOURCE_VERSION,
  type ContextItemView,
} from "#shared/agent-read";
import {
  C6_REASON_STATE,
  LINEAGE_REASON_TEXT,
  LINEAGE_UNLOCKED_BY,
  type C4ReasonCode,
  type C6Coverage,
  type C6ReasonCode,
  type ItemLineage,
} from "#shared/lineage";
import { METRIC_CATALOG, type MetricResult } from "#shared/metrics";
import type { Omission } from "#shared/omissions";

/** Where the retrieval ran: 09:46:41.2 UTC on 22 Nov, as in the other turn mockups. */
const T = "2026-11-22T09:46:41.200Z";

const H_V1 = "8a1f03c9e2b7d4f1a6c05e93b8d2f7a1";
const H_V2 = "c41d7be0955a3f68d1e2a49c07b3f8e5";
const H_SHIP = "5e90b1d27c44a8f3e6b1092d4a7c8e10";
const H_RET_OLD = "b7d20e4f91a3c5686d0f12e7a94b3c58";
const H_RET_NEW = "19ce6a05d3f8b247e1c9a0d56b8f2e73";
const H_GIFT = "d03a8f2c6b19e5740a3c7d81f5e2b964";

interface VerdictInput {
  c4?: C4ReasonCode;
  validity?: ItemLineage["validity"];
  reason: C6ReasonCode;
  published?: Partial<ItemLineage["published"]>;
  confidence?: ItemLineage["confidence"];
  hashOrigin?: ItemLineage["hashOrigin"];
  unlockedBy?: string | null;
  indexNames?: string[];
  evidenceIds?: number[];
}

/** Lineage of one item from its C6 reason: the state follows the reason, as in the contract. */
function lineage(v: VerdictInput): ItemLineage {
  const c4 = v.c4 ?? "in_interval";
  return {
    t: T,
    tOrigin: "tool_call",
    validity: v.validity ?? "valid",
    validityReasonCode: c4,
    validityReason: LINEAGE_REASON_TEXT[c4],
    validityUnlockedBy: null,
    sourceState: C6_REASON_STATE[v.reason],
    sourceReasonCode: v.reason,
    sourceReason: LINEAGE_REASON_TEXT[v.reason],
    sourceUnlockedBy: v.unlockedBy ?? null,
    published: {
      sourceName: null,
      hash: null,
      version: null,
      versionFacts: null,
      level: null,
      ...v.published,
    },
    hashOrigin: v.hashOrigin ?? null,
    versionsLookedUp: true,
    latest: null,
    confidence: v.confidence ?? "unresolved",
    indexNames: v.indexNames ?? ["kb-prod"],
    indexEventIds: [],
    sourceEventIds: [],
    evidenceIds: v.evidenceIds ?? [],
  };
}

interface Declared {
  sourceId: string;
  version: string | null;
  hash: string | null;
}

function chunk(
  rank: number,
  ref: string,
  score: number,
  declared: Declared | null,
  l: ItemLineage,
): ContextItemView {
  return {
    rank,
    kind: "chunk",
    ref,
    score,
    chunkOrdinal: null,
    version: null,
    sourceTitle: null,
    declaredC1:
      declared === null
        ? null
        : {
            [DECLARED_SOURCE_ID]: declared.sourceId,
            ...(declared.version === null
              ? {}
              : { [DECLARED_SOURCE_VERSION]: declared.version }),
            ...(declared.hash === null
              ? {}
              : { [DECLARED_SOURCE_HASH]: declared.hash }),
          },
    hasContentHash: declared?.hash != null,
    lineage: l,
  };
}

/** Verdict of both refunds-policy chunks: v1 served while v2 was published. */
const REFUND_V1_STALE: VerdictInput = {
  reason: "hash_mismatch",
  published: { sourceName: "kb-docs", hash: H_V2, version: "v2", level: "N2" },
  confidence: "verified",
  hashOrigin: "span",
  evidenceIds: [20391, 20402],
};

const REFUNDS: Declared = {
  sourceId: "kb/refunds-policy",
  version: "v1",
  hash: H_V1,
};

/** One retrieval of the featured turn with every kind of verdict. */
export const LINEAGE_CHUNKS: ContextItemView[] = [
  chunk(1, "kb/refunds-policy#c3", 0.91, REFUNDS, lineage(REFUND_V1_STALE)),
  chunk(
    2,
    "kb/refunds-policy#c4",
    0.84,
    REFUNDS,
    lineage({ ...REFUND_V1_STALE, evidenceIds: [20391, 20403] }),
  ),
  chunk(
    3,
    "kb/shipping-times#c1",
    0.77,
    { sourceId: "kb/shipping-times", version: "v9", hash: H_SHIP },
    lineage({
      reason: "hash_match",
      published: {
        sourceName: "kb-docs",
        hash: H_SHIP,
        version: "v9",
        level: "N2",
      },
      confidence: "verified",
      hashOrigin: "span",
      evidenceIds: [20388, 20404],
    }),
  ),
  chunk(
    4,
    "kb/returns-window#c2",
    0.71,
    { sourceId: "kb/returns-window", version: "v6", hash: H_RET_OLD },
    lineage({
      reason: "within_poll_window",
      published: {
        sourceName: "kb-docs",
        hash: H_RET_NEW,
        version: "v7",
        level: "N2",
      },
      confidence: "observed",
      hashOrigin: "span",
      evidenceIds: [20396, 20409],
    }),
  ),
  chunk(
    5,
    "kb/gift-cards#c1",
    0.52,
    { sourceId: "kb/gift-cards", version: "v3", hash: H_GIFT },
    lineage({
      c4: "deleted_before_t",
      validity: "not_valid",
      reason: "source_deleted",
      published: { sourceName: "kb-docs", level: "N2" },
      confidence: "verified",
      hashOrigin: "span",
      evidenceIds: [20380, 20411],
    }),
  ),
  chunk(
    6,
    "chunk-7f3a09",
    0.44,
    null,
    lineage({
      c4: "never_observed",
      validity: "unknown",
      reason: "no_source_id",
      indexNames: [],
      unlockedBy: LINEAGE_UNLOCKED_BY.no_source_id,
      evidenceIds: [20412],
    }),
  ),
  chunk(
    7,
    "kb/invoices-faq#c1",
    0.41,
    { sourceId: "kb/invoices-faq", version: "v2", hash: null },
    lineage({
      c4: "no_index_signal",
      validity: "unknown",
      reason: "source_level_n1",
      published: { sourceName: "kb-docs", level: "N1" },
      indexNames: [],
      unlockedBy: LINEAGE_UNLOCKED_BY.source_level_n1,
      evidenceIds: [20398, 20413],
    }),
  ),
];

/** One example of every reason, for the legend section. */
export const REASON_EXAMPLES: C6ReasonCode[] = [
  "hash_match",
  "hash_mismatch",
  "source_deleted",
  "within_poll_window",
  "resync_gap",
  "multiple_sources",
  "no_source_id",
  "no_item_hash",
  "source_not_observed",
  "source_level_n1",
  "no_source_signal",
];

// ---------------------------------------------------------------------------------------------
// C6 metric card

const C6_BASE = {
  id: "C6",
  label: METRIC_CATALOG.C6.label,
  unit: METRIC_CATALOG.C6.unit,
  definition: METRIC_CATALOG.C6.definition,
} as const;

function unknown(
  reasonCode: C6ReasonCode,
  count: number,
): C6Coverage["unknown"][number] {
  return {
    reasonCode,
    reason: LINEAGE_REASON_TEXT[reasonCode],
    count,
    unlockedBy: LINEAGE_UNLOCKED_BY[reasonCode] ?? null,
  };
}

export const C6_METRIC: Record<
  "available" | "partial" | "noItemHash" | "noObserver",
  MetricResult
> = {
  available: {
    ...C6_BASE,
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
      unknown: [],
      knownByLevel: { N1: 0, N2: 61 },
      sources: { known: 5, retrieved: 5 },
    },
  },
  partial: {
    ...C6_BASE,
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
      unknown: [
        unknown("no_source_id", 4),
        unknown("source_not_observed", 3),
        unknown("source_level_n1", 2),
      ],
      knownByLevel: { N1: 0, N2: 38 },
      sources: { known: 3, retrieved: 5 },
    },
  },
  noItemHash: {
    ...C6_BASE,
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
      unknown: [unknown("no_item_hash", 56)],
      knownByLevel: { N1: 0, N2: 0 },
      sources: { known: 0, retrieved: 4 },
    },
  },
  noObserver: {
    ...C6_BASE,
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

function stale(
  subject: string,
  contextItemId: number,
  reasonCode: "hash_mismatch" | "source_deleted",
  reason: string,
  evidenceIds: number[],
): Omission {
  return {
    turnId: 85,
    turnRef: "design-turn-85",
    conversationId: 12,
    conversationRef: "design-conversation-12",
    agentId: 1,
    occurredAt: T,
    kind: "stale_context",
    subject,
    reasonCode,
    reason,
    confidence: "high",
    evidence: {
      toolCallIds: [301],
      contextItemIds: [contextItemId],
      evidenceIds,
    },
  };
}

const REFUND_REASON =
  "Served refunds-policy v1, but v2 was published at 09:12:03, 34 minutes before the retrieval.";

/** Omissions of the featured turn: one `stale_context` per stale chunk, and a failed tool. */
export const TURN_OMISSIONS: Omission[] = [
  stale(
    "kb/refunds-policy#c3",
    1,
    "hash_mismatch",
    REFUND_REASON,
    [20391, 20402],
  ),
  stale(
    "kb/refunds-policy#c4",
    2,
    "hash_mismatch",
    REFUND_REASON,
    [20391, 20403],
  ),
  stale(
    "kb/gift-cards#c1",
    5,
    "source_deleted",
    "The source gift-cards was deleted at 08:20:11, before the retrieval.",
    [20380, 20411],
  ),
  {
    turnId: 85,
    turnRef: "design-turn-85",
    conversationId: 12,
    conversationRef: "design-conversation-12",
    agentId: 1,
    occurredAt: T,
    kind: "tool_failed",
    subject: "issue_refund",
    reasonCode: "status_error",
    reason: "The tool call issue_refund ended with status error.",
    confidence: "high",
    evidence: {
      toolCallIds: [302],
      contextItemIds: [],
      evidenceIds: [20414],
    },
  },
];

/** Conversation list rows with the stale_context count next to the other kinds. */
export const CONVERSATION_OMISSIONS = [
  { key: "e6162f04-5a3c-4b1e", turns: 9, other: 4, stale: 6 },
  { key: "bca31e69-77d0-4c8a", turns: 7, other: 2, stale: 6 },
  { key: "9d2f40a1-0e6b-41f7", turns: 5, other: 3, stale: 0 },
  { key: "41ac77e8-b2d9-4a05", turns: 3, other: 1, stale: null },
] as const;
