/**
 * Sample data of the UX pass, phase 2 (M2 turn rows, M3 conversation header and turn tabs). One
 * conversation of luis with the Support agent; its four turns are the four mockup states: stale
 * context, healthy, failed tool and no retrieval. The data uses the real read contracts
 * (`TurnDetail`, `ContextItemView`, `ItemLineage`, `Omission`); the few fields the design needs
 * that the API does not return yet are typed below as PROPOSED.
 */
import {
  DECLARED_SOURCE_HASH,
  DECLARED_SOURCE_ID,
  DECLARED_SOURCE_VERSION,
  type AgentRef,
  type ContextItemView,
  type ItemUsage,
  type ToolCallView,
  type TurnDetail,
  type TurnSummary,
} from "#shared/agent-read";
import {
  C6_REASON_STATE,
  LINEAGE_REASON_TEXT,
  LINEAGE_UNLOCKED_BY,
  type C6ReasonCode,
  type ItemLineage,
} from "#shared/lineage";
import {
  OMISSION_KINDS,
  type Omission,
  type OmissionKind,
} from "#shared/omissions";
import type { OmissionCounts } from "@/design/ux-p1";

/* ------------------------------------------------------------------ */
/* Proposed contract additions (to move to shared/ on implementation) */
/* ------------------------------------------------------------------ */

/**
 * PROPOSED for `ToolCallView`: span times, for the duration of the row, and the span status
 * message (OpenTelemetry `status.message`), for the detail of a failed call. Null when the span
 * has none.
 */
export interface ToolCallTimed extends ToolCallView {
  startedAt: string | null;
  endedAt: string | null;
  statusMessage: string | null;
}

/** `TurnDetail` with the proposed tool call fields. */
export interface TurnView extends Omit<TurnDetail, "toolCalls"> {
  toolCalls: ToolCallTimed[];
}

/**
 * PROPOSED for `TurnSummary` (the `GET …/conversations/:id/turns` list behind the tabs): the
 * omissions of the turn by kind, for the state dot of each tab and the conversation header icons.
 * The same shape as `ConversationRow.omissionsByKind` of phase 1.
 */
export interface TurnTab extends TurnSummary {
  omissionsByKind: OmissionCounts;
}

/* ------------------------------------------------------------------ */
/* Builders                                                           */
/* ------------------------------------------------------------------ */

const SUPPORT: AgentRef = {
  id: 1,
  serviceName: "support-agent",
  name: "Support agent",
};
export const UX_CONVERSATION = {
  id: 5,
  key: "bca31e69-ced7-4c26-a6ca-24b39820d973",
  agent: SUPPORT,
  principalRef: "luis",
};

interface ChunkSpec {
  rank: number;
  ref: string;
  score: number;
  source: string;
  version: string;
  hash: string;
  reason: C6ReasonCode;
  /** Version and hash of the source now; null: never observed. */
  now: { version: string; hash: string } | null;
  evidence: number[];
}

/** A retrieved chunk with its lineage, as `ContextItemView` returns it. */
function chunk(t: string, c: ChunkSpec): ContextItemView {
  const state = C6_REASON_STATE[c.reason];
  const observed = c.now !== null;
  const lineage: ItemLineage = {
    t,
    tOrigin: "tool_call",
    validity: "valid",
    validityReasonCode: "in_interval",
    validityReason: LINEAGE_REASON_TEXT.in_interval,
    validityUnlockedBy: null,
    sourceState: state,
    sourceReasonCode: c.reason,
    sourceReason: LINEAGE_REASON_TEXT[c.reason],
    sourceUnlockedBy:
      state === "unknown" ? (LINEAGE_UNLOCKED_BY[c.reason] ?? null) : null,
    published: observed
      ? {
          sourceName: "sharepoint-rrhh",
          hash: state === "stale" ? (c.now?.hash ?? null) : c.hash,
          version: state === "stale" ? (c.now?.version ?? null) : c.version,
          level: "N2",
        }
      : { sourceName: null, hash: null, version: null, level: null },
    hashOrigin: "span",
    latest:
      c.now === null
        ? null
        : {
            version: c.now.version,
            hash: c.now.hash,
            observedAt: "2026-11-18T18:21:07Z",
            deleted: false,
            level: "N2",
          },
    confidence: observed ? "verified" : "unresolved",
    indexNames: ["docs-es"],
    indexEventIds: observed ? [c.evidence[0] ?? 0] : [],
    sourceEventIds: observed ? [c.evidence[1] ?? 0] : [],
    evidenceIds: c.evidence,
  };
  return {
    rank: c.rank,
    kind: "chunk",
    ref: c.ref,
    score: c.score,
    declaredC1: {
      [DECLARED_SOURCE_ID]: c.source,
      [DECLARED_SOURCE_VERSION]: c.version,
      [DECLARED_SOURCE_HASH]: c.hash,
    },
    hasContentHash: true,
    lineage,
  };
}

function call(
  id: number,
  toolName: string,
  kind: string,
  side: "client" | "server",
  status: string | null,
  startedAt: string,
  endedAt: string,
  extra: Partial<ToolCallTimed> = {},
): ToolCallTimed {
  return {
    id,
    toolName,
    side,
    kind,
    status,
    pairId: null,
    contextItems: [],
    contextItemsTruncated: false,
    startedAt,
    endedAt,
    statusMessage: null,
    ...extra,
  };
}

function omission(
  turnId: number,
  occurredAt: string,
  kind: OmissionKind,
  subject: string,
  reasonCode: string,
  reason: string,
  ids: { tool: number[]; item?: number[]; events: number[] },
): Omission {
  return {
    turnId,
    conversationId: UX_CONVERSATION.id,
    agentId: SUPPORT.id,
    occurredAt,
    kind,
    subject,
    reasonCode,
    reason,
    evidence: {
      toolCallIds: ids.tool,
      contextItemIds: ids.item ?? [],
      usageAssessmentIds: [],
      evidenceIds: ids.events,
    },
  };
}

function usage(items: ItemUsage[]): TurnDetail["usage"] {
  return {
    method: "lexical-overlap-v1",
    threshold: 0.2,
    assessments: items.length > 0 ? 1 : 0,
    complete: true,
    items,
  };
}

function base(
  id: number,
  seq: number,
  startedAt: string,
  endedAt: string,
  traceId: string,
): Omit<TurnView, "toolCalls" | "omissions" | "usage"> {
  return {
    id,
    conversationId: UX_CONVERSATION.id,
    conversationKey: UX_CONVERSATION.key,
    agent: SUPPORT,
    principalRef: UX_CONVERSATION.principalRef,
    seq,
    traceId,
    startedAt,
    endedAt,
    tokensIn: null,
    tokensOut: null,
    model: null,
    status: "unset",
    closed: true,
    unavailableOmissions: [],
  };
}

/* ------------------------------------------------------------------ */
/* The four turns                                                     */
/* ------------------------------------------------------------------ */

const T1 = "2026-11-18T18:22:04Z";
const FORMACION = {
  source: "rrhh/formacion",
  version: "v1",
  hash: "5c65c825a1",
  reason: "hash_mismatch" as const,
  now: { version: "v2", hash: "442a8b01f3" },
};

const STALE_CHUNKS: ContextItemView[] = [
  chunk(T1, {
    ...FORMACION,
    rank: 1,
    ref: "4af942b0-2a2b-5404-a027-cd984a77fda4",
    score: 0.89,
    evidence: [328, 341, 342, 685, 1222],
  }),
  chunk(T1, {
    ...FORMACION,
    rank: 2,
    ref: "14b48589-502f-5cd0-90cf-1554ff9f346b",
    score: 0.89,
    evidence: [328, 341, 342, 665, 1222],
  }),
  chunk(T1, {
    ...FORMACION,
    rank: 3,
    ref: "2fbdacb2-53a7-5394-a5b1-6034830e5c6d",
    score: 0.87,
    evidence: [328, 341, 342, 677, 1222],
  }),
];

/** Turn 1: three chunks of a document that changed before the retrieval; none used. */
const STALE: TurnView = {
  ...base(
    101,
    1,
    T1,
    "2026-11-18T18:22:17.700Z",
    "92bb4a5e231973d5d26b957ed1776c48",
  ),
  tokensIn: 84110,
  tokensOut: 194,
  toolCalls: [
    call(
      18,
      "search_docs",
      "retrieval",
      "server",
      "unset",
      "2026-11-18T18:22:04.300Z",
      "2026-11-18T18:22:04.720Z",
      {
        contextItems: STALE_CHUNKS,
      },
    ),
  ],
  usage: usage([
    { ref: "4af942b0-2a2b-5404-a027-cd984a77fda4", used: false, overlap: 0.2 },
    {
      ref: "14b48589-502f-5cd0-90cf-1554ff9f346b",
      used: false,
      overlap: 0.04,
    },
    { ref: "2fbdacb2-53a7-5394-a5b1-6034830e5c6d", used: false, overlap: 0 },
  ]),
  omissions: [],
};
STALE.omissions = STALE_CHUNKS.flatMap((c, i) => [
  omission(
    101,
    T1,
    "stale_context",
    c.ref,
    "hash_mismatch",
    LINEAGE_REASON_TEXT.hash_mismatch,
    { tool: [18], item: [22 + i], events: c.lineage.evidenceIds },
  ),
  omission(
    101,
    T1,
    "context_ignored",
    c.ref,
    "no_overlap",
    "No overlap detected between the item and the answer.",
    { tool: [18], item: [22 + i], events: [328, 329, 341] },
  ),
]);

const T2 = "2026-11-18T18:24:10Z";
const VACACIONES = {
  source: "politicas/vacaciones",
  version: "v3",
  hash: "9e0d77a4c2",
  reason: "hash_match" as const,
  now: { version: "v3", hash: "9e0d77a4c2" },
};

/** Turn 2: healthy. Two chunks used, one not used (grey), one source never observed (hidden). */
const HEALTHY: TurnView = {
  ...base(
    102,
    2,
    T2,
    "2026-11-18T18:24:16.400Z",
    "1c7e0f9a4b2d48e6a0c3f1d2e5b7a9c0",
  ),
  tokensIn: 6210,
  tokensOut: 318,
  model: "claude-sonnet-4-5",
  status: "ok",
  toolCalls: [
    call(
      21,
      "search_docs",
      "retrieval",
      "server",
      "unset",
      "2026-11-18T18:24:10.200Z",
      "2026-11-18T18:24:10.580Z",
      {
        contextItems: [
          chunk(T2, {
            ...VACACIONES,
            rank: 1,
            ref: "7d1e3c55-0b9a-5f21-8e44-2c6a1b9d0f13",
            score: 0.92,
            evidence: [402, 411, 438],
          }),
          chunk(T2, {
            ...VACACIONES,
            rank: 2,
            ref: "a03f9e12-6c4d-5b88-91d7-3e2f0a8c7b65",
            score: 0.84,
            evidence: [402, 411, 439],
          }),
          chunk(T2, {
            source: "politicas/teletrabajo",
            version: "v1",
            hash: "c4b1e09d72",
            reason: "source_not_observed",
            now: null,
            rank: 3,
            ref: "e58b20c4-91f3-5d07-a6b2-7f4c1e3d9a28",
            score: 0.61,
            evidence: [440],
          }),
        ],
      },
    ),
    call(
      22,
      "get_leave_balance",
      "tool",
      "server",
      "ok",
      "2026-11-18T18:24:11.000Z",
      "2026-11-18T18:24:11.240Z",
    ),
  ],
  usage: usage([
    { ref: "7d1e3c55-0b9a-5f21-8e44-2c6a1b9d0f13", used: true, overlap: 0.61 },
    { ref: "a03f9e12-6c4d-5b88-91d7-3e2f0a8c7b65", used: true, overlap: 0.34 },
    {
      ref: "e58b20c4-91f3-5d07-a6b2-7f4c1e3d9a28",
      used: false,
      overlap: 0.03,
    },
  ]),
  omissions: [
    omission(
      102,
      T2,
      "context_ignored",
      "e58b20c4-91f3-5d07-a6b2-7f4c1e3d9a28",
      "no_overlap",
      "No overlap detected between the item and the answer.",
      { tool: [21], item: [31], events: [402, 440] },
    ),
  ],
};

const T3 = "2026-11-18T18:25:02Z";

/** Turn 3: retrieval fine, the remote `create_ticket` call failed on the server side. */
const FAILED: TurnView = {
  ...base(
    103,
    3,
    T3,
    "2026-11-18T18:25:09.900Z",
    "5f3a9d1c7e2b4a60b8d4c2e1f0a9b7d3",
  ),
  tokensIn: 7480,
  tokensOut: 126,
  model: "claude-sonnet-4-5",
  status: "error",
  toolCalls: [
    call(
      31,
      "search_docs",
      "retrieval",
      "server",
      "unset",
      "2026-11-18T18:25:02.200Z",
      "2026-11-18T18:25:02.610Z",
      {
        contextItems: [
          chunk(T3, {
            ...VACACIONES,
            rank: 1,
            ref: "7d1e3c55-0b9a-5f21-8e44-2c6a1b9d0f13",
            score: 0.9,
            evidence: [402, 411, 512],
          }),
          chunk(T3, {
            ...VACACIONES,
            rank: 2,
            ref: "b7c2d4e6-3a1f-5e90-8c7b-0d9e2f4a6b18",
            score: 0.81,
            evidence: [402, 411, 513],
          }),
        ],
      },
    ),
    call(
      32,
      "create_ticket",
      "tool",
      "client",
      "unset",
      "2026-11-18T18:25:03.000Z",
      "2026-11-18T18:25:05.140Z",
      { pairId: "pair-7c1" },
    ),
    call(
      33,
      "create_ticket",
      "tool",
      "server",
      "error",
      "2026-11-18T18:25:03.080Z",
      "2026-11-18T18:25:05.100Z",
      {
        pairId: "pair-7c1",
        statusMessage: "Helpdesk API answered 502 Bad Gateway",
      },
    ),
  ],
  usage: usage([
    { ref: "7d1e3c55-0b9a-5f21-8e44-2c6a1b9d0f13", used: true, overlap: 0.48 },
    { ref: "b7c2d4e6-3a1f-5e90-8c7b-0d9e2f4a6b18", used: true, overlap: 0.27 },
  ]),
  omissions: [
    omission(
      103,
      T3,
      "tool_failed",
      "create_ticket",
      "tool_error",
      "The tool call create_ticket ended with status error.",
      { tool: [32, 33], events: [530, 531] },
    ),
  ],
};

const T4 = "2026-11-18T18:26:20Z";

/** Turn 4: the agent answered without retrieving any context. */
const NO_RETRIEVAL: TurnView = {
  ...base(
    104,
    4,
    T4,
    "2026-11-18T18:26:24.300Z",
    "8e2c4a6b0d1f43e5a7c9b1d3f5e7a9c2",
  ),
  tokensIn: 2950,
  tokensOut: 412,
  model: "claude-sonnet-4-5",
  status: "unset",
  toolCalls: [
    call(
      41,
      "lookup_employee",
      "tool",
      "server",
      "ok",
      "2026-11-18T18:26:20.400Z",
      "2026-11-18T18:26:20.590Z",
    ),
  ],
  usage: usage([]),
  omissions: [
    omission(
      104,
      T4,
      "no_retrieval",
      "",
      "no_retrieval_call",
      "The turn has no retrieval call.",
      { tool: [], events: [601] },
    ),
  ],
};

/** The turns of the sample conversation, in order. */
export const UX_TURNS: TurnView[] = [STALE, HEALTHY, FAILED, NO_RETRIEVAL];

/** Omissions of a turn by kind, as the proposed `TurnTab.omissionsByKind` returns them. */
export function omissionsByKind(turn: TurnView): OmissionCounts {
  const counts = Object.fromEntries(
    OMISSION_KINDS.map((k) => [
      k,
      turn.omissions.filter((o) => o.kind === k).length,
    ]),
  );
  return {
    stale_context: counts.stale_context ?? 0,
    no_retrieval: counts.no_retrieval ?? 0,
    tool_failed: counts.tool_failed ?? 0,
    context_ignored: counts.context_ignored ?? 0,
  };
}

/** The tab list of the sample conversation (proposed `TurnTab`). */
export const UX_TABS: TurnTab[] = UX_TURNS.map((t) => ({
  id: t.id,
  conversationId: t.conversationId,
  seq: t.seq,
  traceId: t.traceId,
  startedAt: t.startedAt,
  endedAt: t.endedAt,
  tokensIn: t.tokensIn,
  tokensOut: t.tokensOut,
  model: t.model,
  status: t.status,
  omissionsByKind: omissionsByKind(t),
}));
