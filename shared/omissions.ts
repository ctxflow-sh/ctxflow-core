import { z } from "zod";
import type { SignalId } from "./capabilities";
import { pageQuerySchema, type Page } from "./agent-read";
import { metricsQuerySchema } from "./metrics";
import {
  OMISSION_KINDS,
  type OmissionConfidence,
  type OmissionKind,
} from "./omission-kinds";

export { OMISSION_KINDS, type OmissionKind };

/** What an omission kind is and what the environment must have for it to be computed. */
interface OmissionSpec {
  label: string;
  definition: string;
  /** Signals (S1-S11) that must be present; else the kind is `unavailable`. */
  requires: readonly SignalId[];
  /** The environment must have recorded retrieval calls (else every turn would lack one). */
  needsRetrieval?: true;
  /** Needs a known C6 state on at least one item of the slice (else a count of 0 would be a guess). */
  needsKnownC6?: true;
}

/** Catalog of the kinds. */
export const OMISSION_CATALOG: Record<OmissionKind, OmissionSpec> = {
  no_retrieval: {
    label: "Turn without retrieval",
    definition:
      "An agent turn with no retrieval call, and no remote client call without a server twin (that call could have been the retrieval). A turn that used tools but no retrieval is listed with low confidence (it may be an action that needs no documents) and is not counted.",
    requires: ["S1", "S3"],
    needsRetrieval: true,
  },
  tool_failed: {
    label: "Tool call failed",
    definition:
      "A tool call (client or server side, a tool that returns retrieved items included) with status error. The client and the server call of one pair count once.",
    requires: ["S3"],
  },
  retrieval_failed: {
    label: "Retrieval failed",
    definition:
      "A retrieval call (the generic retrieval span of a framework or SDK, or a rerank) with status error, client or server side. The client and the server call of one pair count once. A tool that returns retrieved items (a native or MCP search tool) is a tool call: its failure is `tool_failed`.",
    requires: ["S1"],
  },
  stale_context: {
    label: "Retrieved context from a stale source",
    definition:
      "A retrieved item whose source was deleted, or had another hash than the item, when it was retrieved (stale). One per turn and item. The reason says which: `source_deleted`, `chunk_deleted` or `hash_mismatch`. Items whose source state is unknown or ambiguous are not counted. Needs at least one item with a known state in the slice, else it is unavailable, never 0.",
    requires: ["S4", "S10"],
    needsKnownC6: true,
  },
};

/** Query of the omission endpoints: `from` inclusive, `to` exclusive, on the event time of the turn. */
export const omissionsQuerySchema = metricsQuerySchema.and(
  pageQuerySchema.extend({ kind: z.enum(OMISSION_KINDS).optional() }),
);
export type OmissionsQuery = z.infer<typeof omissionsQuerySchema>;

/** What proves an omission: the spans of the calls, the items and the ledger events behind them. */
interface OmissionEvidence {
  /** Span ids of the tool calls the omission is about. */
  toolCallIds: string[];
  /** Refs of the retrieved items the omission is about (`stale_context`). */
  contextItemRefs: string[];
  /** Ledger `seq` of the spans of the turn and of those calls, sorted, without repeats. */
  evidenceIds: number[];
}

export interface Omission {
  /** Stable id of the turn for links (`<trace id>-<turn span id>`). */
  turnRef: string;
  /** Stable id of the conversation for links; null with no conversation. */
  conversationRef: string | null;
  /** The agent id of the turn (`AgentRef.id`); null when it names none. */
  agentId: string | null;
  /** ISO 8601, event time of the turn. */
  occurredAt: string;
  kind: OmissionKind;
  /** What the omission is about: the item ref, the call pair, or empty for the whole turn. */
  subject: string;
  /** Short machine code, e.g. `tool_error`. */
  reasonCode: string;
  /** The same reason for people. */
  reason: string;
  /** `low`: listed here but not counted anywhere (see `OmissionConfidence`). */
  confidence: OmissionConfidence;
  evidence: OmissionEvidence;
}

/** A kind the environment cannot compute: why, never a count of 0. */
export interface UnavailableOmissionKind {
  kind: OmissionKind;
  reason: string;
  /** The integration that unlocks the kind; null when none helps. */
  unlockedBy: string | null;
}

/** Response of `GET /api/environments/:environmentId/omissions`: newest first. */
export interface OmissionPage extends Page<Omission> {
  /** Kinds left out because their signals are missing in the environment. */
  unavailable: UnavailableOmissionKind[];
}

export interface OmissionKindSummary {
  kind: OmissionKind;
  label: string;
  definition: string;
  status: "available" | "unavailable";
  /** Omissions of this kind in the slice; null when unavailable. */
  count: number | null;
  /** Why the kind is unavailable; null otherwise. */
  reason: string | null;
  /** The integration that unlocks the kind; null when available or when none helps. */
  unlockedBy: string | null;
}

/** Response of `GET /api/environments/:environmentId/omissions/summary`: always every kind. */
export interface OmissionSummary {
  environmentId: string;
  range: { from: string | null; to: string | null };
  /** The `agent` filter as given (the agent's id); null when none. */
  agentId: string | null;
  kinds: OmissionKindSummary[];
}
