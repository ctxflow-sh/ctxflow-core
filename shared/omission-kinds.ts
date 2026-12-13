import { z } from "zod";
import { isoDateTime } from "./contract/conventions";

/**
 * Omission kinds this version computes (one taxonomy). A leaf module, so
 * `agent-read` and `omissions` can both use it without importing each other.
 */
export const OMISSION_KINDS = [
  "no_retrieval",
  "tool_failed",
  "retrieval_failed",
  "stale_context",
] as const;
export const omissionKindSchema = z.enum(OMISSION_KINDS);
export type OmissionKind = z.infer<typeof omissionKindSchema>;

/**
 * How sure the view is that the omission is real. `low`: the evidence allows another reading (a turn that
 * used tools but no retrieval may be an action that needs no documents). Counters and Health count `high` only.
 */
const omissionConfidenceSchema = z.enum(["high", "low"]);

/**
 * Omissions of one kind per conversation or turn. Null for a kind the environment cannot compute
 * (its signals are missing): never 0, the reader says "n/a".
 */
export const omissionCountsSchema = z.record(
  omissionKindSchema,
  z.number().nullable(),
);
export type OmissionCounts = z.infer<typeof omissionCountsSchema>;

/** A kind the environment cannot compute: why, never a count of 0. */
export const unavailableOmissionKindSchema = z.object({
  kind: omissionKindSchema,
  reason: z.string(),
  /** The integration that unlocks the kind; null when none helps. */
  unlockedBy: z.string().nullable(),
});
export type UnavailableOmissionKind = z.infer<
  typeof unavailableOmissionKindSchema
>;

/** What proves an omission: the spans of the calls, the items and the ledger events behind them. */
const omissionEvidenceSchema = z.object({
  /** Span ids of the tool calls the omission is about. */
  toolCallIds: z.array(z.string()),
  /** Refs of the retrieved items the omission is about (`stale_context`). */
  contextItemRefs: z.array(z.string()),
  /** Ledger `seq` of the spans of the turn and of those calls, sorted, without repeats. */
  evidenceIds: z.array(z.number()),
});

export const omissionSchema = z.object({
  /** Stable id of the turn for links (`<trace id>-<turn span id>`). */
  turnRef: z.string(),
  /** Stable id of the conversation for links; null with no conversation. */
  conversationRef: z.string().nullable(),
  /** The agent id of the turn (`AgentRef.id`); null when it names none. */
  agentId: z.string().nullable(),
  /** ISO 8601, event time of the turn. */
  occurredAt: isoDateTime,
  kind: omissionKindSchema,
  /** What the omission is about: the item ref, the call pair, or empty for the whole turn. */
  subject: z.string(),
  /** Short machine code, e.g. `tool_error`. */
  reasonCode: z.string(),
  /** The same reason for people. */
  reason: z.string(),
  /** `low`: listed here but not counted anywhere (see `OmissionConfidence`). */
  confidence: omissionConfidenceSchema,
  evidence: omissionEvidenceSchema,
});
export type Omission = z.infer<typeof omissionSchema>;
