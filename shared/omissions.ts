import type { SignalId } from "./capabilities";

/**
 * Omission kinds this version computes (one taxonomy). The catalog below is keyed by them, so a kind the
 * API adds fails the type check where the app reads the catalog.
 */
export type OmissionKind =
  "no_retrieval" | "tool_failed" | "retrieval_failed" | "stale_context";

/** What an omission kind is and what the environment must have for it to be computed. */
interface OmissionSpec {
  label: string;
  definition: string;
  /** Signals that must be present; else the kind is `unavailable`. */
  requires: readonly SignalId[];
  /** The environment must have recorded retrieval calls (else every turn would lack one). */
  needsRetrieval?: true;
  /** Needs a known source state on at least one item of the slice (else a count of 0 would be a guess). */
  needsKnownSourceState?: true;
}

/** Catalog of the kinds. */
export const OMISSION_CATALOG: Record<OmissionKind, OmissionSpec> = {
  no_retrieval: {
    label: "Turn without retrieval",
    definition:
      "An agent turn with no retrieval call, and no remote client call without a server twin (that call could have been the retrieval). A turn that used tools but no retrieval is listed with low confidence (it may be an action that needs no documents) and is not counted.",
    requires: ["agent-turns", "tools"],
    needsRetrieval: true,
  },
  tool_failed: {
    label: "Tool call failed",
    definition:
      "A tool call (client or server side, a tool that returns retrieved items included) with status error. The client and the server call of one pair count once.",
    requires: ["tools"],
  },
  retrieval_failed: {
    label: "Retrieval failed",
    definition:
      "A retrieval call (the generic retrieval span of a framework or SDK, or a rerank or select step) with status error, client or server side. The client and the server call of one pair count once. A tool that returns retrieved items (a native or MCP search tool) is a tool call: its failure is `tool_failed`.",
    requires: ["agent-turns"],
  },
  stale_context: {
    label: "Retrieved context from a stale source",
    definition:
      "A retrieved item whose source was deleted, or had another hash than the item, when it was retrieved (stale). One per turn and item. The reason says which: `source_deleted`, `chunk_deleted` or `hash_mismatch`. Items whose source state is unknown or ambiguous are not counted. Needs at least one item with a known state in the slice, else it is unavailable, never 0.",
    requires: ["retrieval-ids", "source-reads"],
    needsKnownSourceState: true,
  },
};
