import type { SpanLink } from "#shared/trace-read";
import { stableRef } from "../utils/ref";

/** `span.trace_ref`: the hashed ref of a raw OTel trace id. */
export function traceRefOf(environmentId: string, traceId: string): string {
  return stableRef(environmentId, traceId);
}

/** `span.conversation_ref`: the hashed ref of a conversation key, the id in conversation URLs. */
export function conversationRefOf(environmentId: string, key: string): string {
  return stableRef(environmentId, key);
}

/** The pair of hashed refs that opens a received span in the trace explorer. */
export function spanLinkOf(
  environmentId: string,
  traceId: string,
  spanId: string,
): SpanLink {
  return {
    traceRef: traceRefOf(environmentId, traceId),
    spanRef: stableRef(environmentId, traceId, spanId),
  };
}
