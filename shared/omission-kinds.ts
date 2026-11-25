/**
 * Omission kinds this version computes (core-architecture §4, one taxonomy). A leaf module, so
 * `agent-read` and `omissions` can both use it without importing each other.
 */
export const OMISSION_KINDS = [
  "context_ignored",
  "no_retrieval",
  "tool_failed",
  "stale_context",
] as const;
export type OmissionKind = (typeof OMISSION_KINDS)[number];
