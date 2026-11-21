/**
 * Evidence ledger (M05 T9, ADR-007). The only module that writes or reads evidence rows, so a
 * mass store can replace Postgres behind `appendSpans` and `verifyChain` later. Appends are
 * serialized per chain (tenant, project, environment) by a row lock on the chain head.
 */
import type { JsonValue } from "./canonical";

export { canonicalJson, chainHash, type JsonValue } from "./canonical";

/** Chain identity: where evidence is appended and read. */
export interface LedgerContext {
  tenantId: string;
  projectId: string;
  environmentId: string;
}

/** One span to append: indexed columns plus the canonical payload that is hashed. */
export interface LedgerSpan {
  traceId: string;
  spanId: string;
  /** Span start time, null when the producer sent none. */
  eventTime: Date | null;
  payload: JsonValue;
}
