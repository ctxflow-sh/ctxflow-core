/**
 * Mock data of the design pages: a RAG support agent. Typed with the real wire types of
 * `shared/` (and the proposed view models of `components/views/types.ts`), so the views can be
 * wired to the API later without reshaping.
 */
import {
  DECLARED_SOURCE_ID,
  DECLARED_SOURCE_VERSION,
  type ConversationSummary,
  type TurnDetail,
  type TurnUsage,
} from "#shared/agent-read";
import type { EnvironmentCapabilities, SignalId } from "#shared/capabilities";
import type { CatalogChunk, CatalogPage, DocumentsPage } from "#shared/catalog";
import {
  METRIC_CATALOG,
  METRIC_IDS,
  NO_RETRIEVAL_REASON,
  missingSignalsReason,
  missingSignalsUnlockedBy,
  type EnvironmentMetrics,
  type MetricId,
} from "#shared/metrics";
import {
  OMISSION_CATALOG,
  OMISSION_KINDS,
  type OmissionKindSummary,
  type OmissionSummary,
} from "#shared/omissions";
import { LINEAGE_REASON_TEXT, LINEAGE_UNLOCKED_BY } from "#shared/lineage";
import { buildCapabilities } from "#shared/signal-capabilities";
import { hasSignals, missingSignals } from "@/lib/signals";
import type {
  ActionCall,
  ActionTotals,
  ActionUsersPage,
} from "#shared/actions";

export const DESIGN_STATES = [
  "full",
  "unavailable",
  "empty",
  "waiting",
] as const;
export type DesignState = (typeof DESIGN_STATES)[number];

export const ENVIRONMENT_ID = "env_prod_8c1f";
export const PROJECT = { id: "3f9c2a10", name: "Support bot", env: "prod" };

const SUPPORT = { id: 1, serviceName: "support-agent", name: "Support agent" };
const BILLING = {
  id: 2,
  serviceName: "billing-triage",
  name: "Billing triage",
};
export const AGENTS = [SUPPORT, BILLING];
export const USERS = [
  "usr_4821",
  "usr_1077",
  "usr_9d03",
  "usr_5b6e",
  "usr_2c4a",
];

/** Signals present in each scenario. `unavailable` is an environment that only sends agent spans. */
const PRESENT: Record<DesignState, readonly SignalId[]> = {
  full: ["S1", "S2", "S3", "S4", "S5", "S6", "S7"],
  unavailable: ["S1"],
  empty: [],
  waiting: [],
};

/** Units that carry the signal, where it is not every unit. */
const COVERED: Partial<Record<SignalId, number>> = { S2: 46, S6: 31 };

/** Why a metric or an omission kind is unavailable: the missing signals, else no retrieval recorded. */
function unavailableReason(missing: readonly SignalId[]): string {
  return missing.length > 0
    ? missingSignalsReason(missing)
    : NO_RETRIEVAL_REASON;
}

/** The integration that unlocks what is missing; null when only retrieval calls are missing. */
function unlockedBy(missing: readonly SignalId[]): string | null {
  return missing.length > 0 ? missingSignalsUnlockedBy(missing) : null;
}

/** `GET /capabilities` of a scenario, built with the function the server uses. */
export function capabilitiesFor(state: DesignState): EnvironmentCapabilities {
  return buildCapabilities(
    ENVIRONMENT_ID,
    PRESENT[state].map((signal) => {
      const denominator = signal === "S7" ? 41 : 48;
      return {
        signal,
        firstSeen: new Date("2026-11-15T08:12:00Z"),
        lastSeen: new Date("2026-11-22T09:47:00Z"),
        num: COVERED[signal] ?? denominator,
        den: denominator,
      };
    }),
  );
}

export { hasSignals, missingSignals };

const FULL_FIGURES: Record<MetricId, [number, number]> = {
  M3: [37, 41],
  M4: [58, 61],
  M5: [44, 48],
  M8: [96, 163],
  M8_SCORED: [163, 190],
  M8_COMPLETE: [38, 41],
  C6: [12, 61],
};

/** `GET /metrics` of a scenario; unavailable metrics carry the server's own reason, never 0. */
export function metricsFor(state: DesignState): EnvironmentMetrics {
  const caps = capabilitiesFor(state);
  const available = state === "full";
  return {
    environmentId: ENVIRONMENT_ID,
    range: { from: "2026-11-15T00:00:00Z", to: "2026-11-22T00:00:00Z" },
    agentId: null,
    unlinkedAssessments: available ? { numerator: 4, denominator: 167 } : null,
    metrics: METRIC_IDS.map((id) => {
      const spec = METRIC_CATALOG[id];
      const missing = spec.requires.filter((s) => !hasSignals(caps, [s]));
      const noRetrieval = spec.needsRetrieval === true && !available;
      const ok = missing.length === 0 && !noRetrieval;
      const [numerator, denominator] = FULL_FIGURES[id];
      return {
        id,
        label: spec.label,
        unit: spec.unit,
        definition: spec.definition,
        status: ok ? "available" : "unavailable",
        numerator: ok ? numerator : null,
        denominator: ok ? denominator : null,
        ratio: ok ? numerator / denominator : null,
        reason: ok ? null : unavailableReason(missing),
        unlockedBy: ok ? null : unlockedBy(missing),
        coverage: null,
      };
    }),
  };
}

const FULL_COUNTS: Record<(typeof OMISSION_KINDS)[number], number> = {
  context_ignored: 67,
  no_retrieval: 4,
  tool_failed: 5,
  stale_context: 12,
};

/** `GET /omissions/summary` of a scenario: always every kind. */
export function omissionSummaryFor(state: DesignState): OmissionSummary {
  const caps = capabilitiesFor(state);
  const kinds: OmissionKindSummary[] = OMISSION_KINDS.map((kind) => {
    const spec = OMISSION_CATALOG[kind];
    const missing = spec.requires.filter((s) => !hasSignals(caps, [s]));
    const noRetrieval = spec.needsRetrieval === true && state !== "full";
    const ok = missing.length === 0 && !noRetrieval;
    return {
      kind,
      label: spec.label,
      definition: spec.definition,
      status: ok ? "available" : "unavailable",
      count: ok ? FULL_COUNTS[kind] : null,
      reason: ok ? null : unavailableReason(missing),
      unlockedBy: ok ? null : unlockedBy(missing),
    };
  });
  return {
    environmentId: ENVIRONMENT_ID,
    range: { from: "2026-11-15T00:00:00Z", to: "2026-11-22T00:00:00Z" },
    agentId: null,
    kinds,
  };
}

/** Conversations page of a scenario; user and tool columns are null when S2 / S3 are absent. */
export function conversationsFor(state: DesignState): ConversationSummary[] {
  const caps = capabilitiesFor(state);
  const s2 = hasSignals(caps, ["S2"]);
  const kinds = omissionSummaryFor(state).kinds;
  /** Count of a kind in a conversation, null when the scenario cannot compute the kind. */
  const availableCount = (
    kind: (typeof OMISSION_KINDS)[number],
    c: ConversationSummary,
  ): number | null =>
    kinds.find((k) => k.kind === kind)?.status === "available"
      ? (c.omissionsByKind[kind] ?? 0)
      : null;
  return CONVERSATIONS.map((c) => ({
    ...c,
    principalRef: s2 ? c.principalRef : null,
    omissionsByKind: {
      context_ignored: availableCount("context_ignored", c),
      no_retrieval: availableCount("no_retrieval", c),
      tool_failed: availableCount("tool_failed", c),
      stale_context: availableCount("stale_context", c),
    },
    omissionKindsUnavailable: omissionSummaryFor(state).kinds.flatMap((k) =>
      k.reason === null
        ? []
        : [{ kind: k.kind, reason: k.reason, unlockedBy: k.unlockedBy }],
    ),
  }));
}

function conv(
  id: number,
  agent: ConversationSummary["agent"],
  user: string | null,
  last: string,
  turns: number,
  failed: number,
  omissions: number,
): ConversationSummary {
  return {
    id,
    key: `conv_${(id * 7919).toString(16).padStart(6, "0")}`,
    agent,
    principalRef: user,
    firstSeen: last.replace(
      /T(\d\d):(\d\d)/,
      (_m, h: string) =>
        `T${String(Math.max(0, Number(h) - 1)).padStart(2, "0")}:05`,
    ),
    lastSeen: last,
    turnCount: turns,
    // Sample split: the tool failures as given, the rest half stale and half with no overlap.
    omissionsByKind: {
      context_ignored: Math.floor(omissions / 2),
      no_retrieval: 0,
      tool_failed: failed,
      stale_context: Math.ceil(omissions / 2),
    },
    omissionKindsUnavailable: [],
  };
}

const CONVERSATIONS: ConversationSummary[] = [
  conv(12, SUPPORT, "usr_4821", "2026-11-22T09:47:00Z", 6, 1, 4),
  conv(11, SUPPORT, "usr_1077", "2026-11-22T09:31:00Z", 3, 0, 2),
  conv(10, BILLING, "usr_9d03", "2026-11-22T09:12:00Z", 4, 2, 3),
  conv(9, SUPPORT, "usr_4821", "2026-11-22T08:58:00Z", 2, 0, 0),
  conv(8, SUPPORT, "usr_5b6e", "2026-11-22T08:40:00Z", 8, 0, 6),
  conv(7, SUPPORT, null, "2026-11-22T08:21:00Z", 1, 0, 1),
  conv(6, BILLING, "usr_2c4a", "2026-11-21T17:05:00Z", 5, 1, 2),
  conv(5, SUPPORT, "usr_1077", "2026-11-21T16:44:00Z", 2, 0, 1),
  conv(4, SUPPORT, "usr_9d03", "2026-11-21T15:20:00Z", 3, 0, 2),
  conv(3, SUPPORT, "usr_5b6e", "2026-11-21T14:02:00Z", 7, 1, 5),
];

/** Conversation shown by the timeline page. */
export const FEATURED_CONVERSATION = CONVERSATIONS[0] as ConversationSummary;

/** Turn detail of the timeline: a retrieval, a remote tool pair, a failed refund tool and omissions. */
export const TURN: TurnDetail = {
  id: 87,
  conversationId: FEATURED_CONVERSATION.id,
  conversationKey: FEATURED_CONVERSATION.key,
  usage: null,
  unavailableOmissions: [],
  conversation: null,
  omissionsByKind: {
    context_ignored: 0,
    no_retrieval: 0,
    tool_failed: 1,
    stale_context: 0,
  },
  seq: 4,
  traceId: "4bf92f3577b34da6a3ce929d0e0e4736",
  startedAt: "2026-11-22T09:46:41.200Z",
  endedAt: "2026-11-22T09:46:46.900Z",
  tokensIn: 3120,
  tokensOut: 284,
  model: "claude-sonnet-4-5",
  status: "ok",
  agent: SUPPORT,
  principalRef: "usr_4821",
  closed: true,
  toolCalls: [
    {
      id: 301,
      toolName: "search_knowledge_base",
      side: "server",
      kind: "retriever",
      status: "ok",
      pairId: null,
      startedAt: null,
      endedAt: null,
      contextItemsTruncated: false,
      contextItems: [
        item(1, "kb/refunds-policy#c3", 0.91, "kb/refunds-policy", "v14"),
        item(2, "kb/refunds-policy#c4", 0.84, "kb/refunds-policy", "v14"),
        item(3, "kb/shipping-times#c1", 0.77, "kb/shipping-times", "v9"),
        item(4, "kb/returns-window#c2", 0.71, "kb/returns-window", "v6"),
        item(5, "kb/gift-cards#c1", 0.52, "kb/gift-cards", "v3"),
        item(6, "chunk-7f3a09", 0.44, null, null),
      ],
    },
    {
      id: 302,
      toolName: "get_order_status",
      side: "client",
      kind: "mcp",
      status: "ok",
      pairId: "pair-91c",
      startedAt: null,
      endedAt: null,
      contextItems: [],
      contextItemsTruncated: false,
    },
    {
      id: 303,
      toolName: "get_order_status",
      side: "server",
      kind: "tool",
      status: "ok",
      pairId: "pair-91c",
      startedAt: null,
      endedAt: null,
      contextItems: [],
      contextItemsTruncated: false,
    },
    {
      id: 304,
      toolName: "calculate_refund",
      side: "server",
      kind: "tool",
      status: "ok",
      pairId: null,
      startedAt: null,
      endedAt: null,
      contextItems: [],
      contextItemsTruncated: false,
    },
    {
      id: 305,
      toolName: "issue_refund",
      side: "server",
      kind: "tool",
      status: "error",
      pairId: null,
      startedAt: null,
      endedAt: null,
      contextItems: [],
      contextItemsTruncated: false,
    },
  ],
  omissions: [
    {
      turnId: 87,
      conversationId: FEATURED_CONVERSATION.id,
      agentId: 1,
      occurredAt: "2026-11-22T09:46:41.200Z",
      kind: "tool_failed",
      subject: "issue_refund",
      reasonCode: "tool_error",
      reason: "The tool call issue_refund ended with status error.",
      confidence: "high",
      evidence: {
        toolCallIds: [305],
        contextItemIds: [],
        usageAssessmentIds: [],
        evidenceIds: [20411, 20418],
      },
    },
    {
      turnId: 87,
      conversationId: FEATURED_CONVERSATION.id,
      agentId: 1,
      occurredAt: "2026-11-22T09:46:41.200Z",
      kind: "context_ignored",
      subject: "kb/shipping-times#c1",
      reasonCode: "no_overlap",
      reason:
        "Scored 0.04 by lexical-overlap-v1 (threshold 0.2): no overlap detected with the answer.",
      confidence: "high",
      evidence: {
        toolCallIds: [301],
        contextItemIds: [3],
        usageAssessmentIds: [55],
        evidenceIds: [20405, 20422],
      },
    },
    {
      turnId: 87,
      conversationId: FEATURED_CONVERSATION.id,
      agentId: 1,
      occurredAt: "2026-11-22T09:46:41.200Z",
      kind: "context_ignored",
      subject: "kb/gift-cards#c1",
      reasonCode: "no_overlap",
      reason:
        "Scored 0.00 by lexical-overlap-v1 (threshold 0.2): no overlap detected with the answer.",
      confidence: "high",
      evidence: {
        toolCallIds: [301],
        contextItemIds: [5],
        usageAssessmentIds: [57],
        evidenceIds: [20405, 20424],
      },
    },
    {
      turnId: 87,
      conversationId: FEATURED_CONVERSATION.id,
      agentId: 1,
      occurredAt: "2026-11-22T09:46:41.200Z",
      kind: "no_retrieval",
      subject: "",
      reasonCode: "no_retrieval_tools_only",
      reason: "The turn used tools but no retrieval",
      confidence: "low",
      evidence: {
        toolCallIds: [305],
        contextItemIds: [],
        usageAssessmentIds: [],
        evidenceIds: [20411],
      },
    },
  ],
};

function item(
  rank: number,
  ref: string,
  score: number,
  sourceId: string | null,
  version: string | null,
): TurnDetail["toolCalls"][number]["contextItems"][number] {
  return {
    rank,
    kind: "chunk",
    ref,
    score,
    declaredC1:
      sourceId === null
        ? null
        : {
            [DECLARED_SOURCE_ID]: sourceId,
            [DECLARED_SOURCE_VERSION]: version ?? "",
          },
    hasContentHash: sourceId !== null && rank !== 4,
    lineage: {
      t: "2026-11-22T09:46:42.000Z",
      tOrigin: "tool_call",
      validity: "unknown",
      validityReasonCode: "no_index_signal",
      validityReason: LINEAGE_REASON_TEXT.no_index_signal,
      validityUnlockedBy: LINEAGE_UNLOCKED_BY.no_index_signal ?? null,
      sourceState: "unknown",
      sourceReasonCode: "no_source_signal",
      sourceReason: LINEAGE_REASON_TEXT.no_source_signal,
      sourceUnlockedBy: LINEAGE_UNLOCKED_BY.no_source_signal ?? null,
      published: { sourceName: null, hash: null, version: null, level: null },
      hashOrigin: null,
      latest: null,
      confidence: "unresolved",
      indexNames: [],
      indexEventIds: [],
      sourceEventIds: [],
      evidenceIds: [],
    },
  };
}

/** Usage assessment of the featured turn: lexical-overlap-v1, complete; item 6 is not scored. */
export const TURN_USAGE: TurnUsage = {
  method: "lexical-overlap-v1",
  threshold: 0.2,
  assessments: 5,
  complete: true,
  items: [
    { ref: "kb/refunds-policy#c3", used: true, overlap: 0.61 },
    { ref: "kb/refunds-policy#c4", used: true, overlap: 0.34 },
    { ref: "kb/shipping-times#c1", used: false, overlap: 0.04 },
    { ref: "kb/returns-window#c2", used: true, overlap: 0.22 },
    { ref: "kb/gift-cards#c1", used: false, overlap: 0 },
  ],
};

/** Other turns of the featured conversation, for the turn switcher. */
export const TURN_TABS = [
  { id: 84, seq: 1, status: "ok" },
  { id: 85, seq: 2, status: "ok" },
  { id: 86, seq: 3, status: "ok" },
  { id: 87, seq: 4, status: "ok" },
  { id: 88, seq: 5, status: "ok" },
  { id: 89, seq: 6, status: "ok" },
] as const;

function action(
  id: number,
  user: string,
  tool: string,
  status: "ok" | "error",
  remote: boolean,
  at: string,
  conv: number,
  turn: number,
): ActionCall {
  return {
    id,
    userRef: user,
    toolName: tool,
    status,
    remote,
    sides: remote ? ["client", "server"] : ["client"],
    agentId: SUPPORT.id,
    conversationId: conv,
    conversationKey: `conv_${(conv * 7919).toString(16).padStart(6, "0")}`,
    turnId: turn,
    occurredAt: at,
  };
}

export const ACTIONS: ActionCall[] = [
  action(
    305,
    "usr_4821",
    "issue_refund",
    "error",
    false,
    "2026-11-22T09:46:44Z",
    12,
    87,
  ),
  action(
    304,
    "usr_4821",
    "calculate_refund",
    "ok",
    false,
    "2026-11-22T09:46:43Z",
    12,
    87,
  ),
  action(
    303,
    "usr_4821",
    "get_order_status",
    "ok",
    true,
    "2026-11-22T09:46:42Z",
    12,
    87,
  ),
  action(
    290,
    "usr_1077",
    "get_order_status",
    "ok",
    true,
    "2026-11-22T09:30:10Z",
    11,
    80,
  ),
  action(
    288,
    "usr_9d03",
    "update_billing_address",
    "ok",
    false,
    "2026-11-22T09:11:02Z",
    10,
    76,
  ),
  action(
    287,
    "usr_9d03",
    "issue_refund",
    "error",
    false,
    "2026-11-22T09:10:40Z",
    10,
    75,
  ),
  action(
    283,
    "usr_9d03",
    "issue_refund",
    "error",
    false,
    "2026-11-22T09:09:12Z",
    10,
    74,
  ),
  action(
    270,
    "usr_5b6e",
    "create_ticket",
    "ok",
    false,
    "2026-11-22T08:39:31Z",
    8,
    68,
  ),
  action(
    266,
    "usr_5b6e",
    "get_order_status",
    "ok",
    true,
    "2026-11-22T08:36:50Z",
    8,
    66,
  ),
  action(
    251,
    "usr_2c4a",
    "cancel_subscription",
    "ok",
    false,
    "2026-11-21T17:04:12Z",
    6,
    58,
  ),
];

function totals(
  calls: number,
  failures: number,
  remoteCalls: number,
  lastCallAt: string,
): ActionTotals {
  return {
    calls,
    failures,
    remoteCalls,
    localCalls: calls - remoteCalls,
    lastCallAt,
  };
}

/** `GET /actions/users` of the full scenario: 61 calls, 5 users and 2 unattributed calls. */
export const ACTION_USERS: ActionUsersPage = {
  items: [
    { userRef: "usr_4821", ...totals(24, 3, 9, "2026-11-22T09:46:44Z") },
    { userRef: "usr_1077", ...totals(15, 0, 6, "2026-11-22T09:12:08Z") },
    { userRef: "usr_9d03", ...totals(10, 0, 4, "2026-11-21T17:30:51Z") },
    { userRef: "usr_5b6e", ...totals(7, 0, 3, "2026-11-21T11:02:19Z") },
    { userRef: "usr_2c4a", ...totals(3, 0, 1, "2026-11-20T15:44:03Z") },
  ],
  nextCursor: null,
  unattributed: totals(2, 0, 1, "2026-11-19T10:05:30Z"),
  unavailable: null,
  summary: {
    totals: totals(61, 3, 24, "2026-11-22T09:46:44Z"),
    users: 5,
    byTool: [
      { toolName: "get_order_status", calls: 22, failures: 0 },
      { toolName: "issue_refund", calls: 11, failures: 3 },
      { toolName: "calculate_refund", calls: 10, failures: 0 },
      { toolName: "create_ticket", calls: 9, failures: 0 },
      { toolName: "update_billing_address", calls: 5, failures: 0 },
      { toolName: "cancel_subscription", calls: 4, failures: 0 },
    ],
  },
};

export const DOCUMENTS: DocumentsPage = {
  nextCursor: "eyJyIjoxMn0",
  coverage: { retrieved: 190, withoutSource: 23 },
  items: [
    doc("kb/refunds-policy", 4, 62, 48, 31, "v14", 3, 58),
    doc("kb/shipping-times", 3, 41, 36, 12, "v9", 2, 33),
    doc("kb/returns-window", 2, 28, 24, 17, "v6", 1, 21),
    doc("kb/gift-cards", 2, 19, 15, 3, "v3", 1, 17),
    doc("kb/account-deletion", 1, 11, 9, 7, "v2", 1, 9),
    {
      sourceId: null,
      chunks: 6,
      retrieved: 23,
      turns: 17,
      used: 0,
      assessed: 0,
      lastRetrievedAt: "2026-11-22T09:46:44Z",
      versions: [],
      versionsCount: 0,
    },
  ],
};

function doc(
  sourceId: string,
  chunks: number,
  retrieved: number,
  assessed: number,
  used: number,
  version: string,
  versionsCount: number,
  turns: number,
): DocumentsPage["items"][number] {
  return {
    sourceId,
    chunks,
    retrieved,
    turns,
    used,
    assessed,
    lastRetrievedAt: "2026-11-22T09:46:44Z",
    versions: [version],
    versionsCount,
  };
}

/** Chunks of the first document, as `GET .../catalog/chunks?source=kb/refunds-policy` returns them. */
export const CHUNKS: CatalogPage<CatalogChunk> = {
  nextCursor: null,
  items: [
    chunk("kb/refunds-policy#c3", 24, 20, 18),
    chunk("kb/refunds-policy#c4", 17, 14, 8),
    chunk("kb/refunds-policy#c1", 13, 9, 4),
    chunk("kb/refunds-policy#c2", 8, 5, 1),
  ],
};

function chunk(
  itemRef: string,
  retrieved: number,
  assessed: number,
  used: number,
): CatalogChunk {
  return {
    itemRef,
    kind: "chunk",
    retrieved,
    turns: retrieved - 2,
    used,
    assessed,
    lastRetrievedAt: "2026-11-22T09:46:44Z",
    versions: ["v14", "v13"],
    versionsCount: 2,
  };
}

/** Turn detail of a scenario: without S3 there are no tool calls, without S2 no user, without S7 no usage. */
export function turnFor(state: DesignState): TurnDetail {
  const caps = capabilitiesFor(state);
  const full = state === "full";
  return {
    ...TURN,
    principalRef: hasSignals(caps, ["S2"]) ? TURN.principalRef : null,
    toolCalls: hasSignals(caps, ["S3"]) ? TURN.toolCalls : [],
    omissions: full ? TURN.omissions : [],
    usage: hasSignals(caps, ["S7"]) ? TURN_USAGE : null,
  };
}
