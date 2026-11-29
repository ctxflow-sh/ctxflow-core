/**
 * Omission kinds this version computes (core-architecture §4, one taxonomy). A leaf module, so
 * `agent-read` and `omissions` can both use it without importing each other.
 */
export const OMISSION_KINDS = [
  "no_retrieval",
  "tool_failed",
  "retrieval_failed",
  "stale_context",
] as const;
export type OmissionKind = (typeof OMISSION_KINDS)[number];

/**
 * How sure the view is that the omission is real. `low`: the evidence allows another reading (a turn that
 * used tools but no retrieval may be an action that needs no documents). Counters and Health count `high` only.
 */
export const OMISSION_CONFIDENCES = ["high", "low"] as const;
export type OmissionConfidence = (typeof OMISSION_CONFIDENCES)[number];
