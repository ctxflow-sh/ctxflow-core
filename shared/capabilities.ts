/** Signals, in order. Single source of the signal ids. */
export const SIGNALS = [
  "agent-turns",
  "identity",
  "tools",
  "retrieval-ids",
  "item-metadata",
  "item-hash",
  "usage",
  "ingestion",
  "index-writes",
  "source-reads",
  "target-system",
] as const;
export type SignalId = (typeof SIGNALS)[number];

/** What each signal is and the integration that unlocks it. */
export const SIGNAL_CATALOG: Record<
  SignalId,
  {
    name: string;
    /** The integration that unlocks it; for a signal this version does not collect, the release that brings it. */
    unlockedBy: string;
    /** False when this version of the core never records the signal. */
    collected: boolean;
  }
> = {
  "agent-turns": {
    collected: true,
    name: "Turn",
    unlockedBy:
      "Agent spans (OTel GenAI invoke_agent, OpenInference AGENT/CHAIN, ctxflow-otel agent.turn)",
  },
  identity: {
    collected: true,
    name: "Identity",
    unlockedBy: "session.id / gen_ai.conversation.id and user.id on the spans",
  },
  tools: {
    collected: true,
    name: "Tools",
    unlockedBy:
      "Tool spans (execute_tool, OpenInference TOOL, ctxflow-otel tool calls)",
  },
  "retrieval-ids": {
    collected: true,
    name: "Retrieval with IDs",
    unlockedBy: "Retriever spans with document.id and score",
  },
  "item-metadata": {
    collected: true,
    name: "Item metadata",
    unlockedBy: "document.metadata on the retriever spans (the source_id keys)",
  },
  "item-hash": {
    collected: true,
    name: "Item content hash",
    unlockedBy:
      "Item text hashes (ctxflow.retrieval.item_hashes) from the ctxflow SDK, or the text of the retrieved documents (retrieval.documents.{i}.document.content) on the retriever spans",
  },
  usage: {
    collected: false,
    name: "Usage",
    unlockedBy:
      "Not collected by this version: the context-usage judgement was removed, and ctxflow.usage spans are accepted and ignored",
  },
  ingestion: {
    collected: false,
    name: "Ingestion",
    unlockedBy:
      "Not collected by this version as a signal of its own: the ingest.* spans of the ctxflow SDK count as index writes and source reads",
  },
  "index-writes": {
    collected: true,
    name: "Index writes",
    unlockedBy:
      "ingest.upsert spans of the ctxflow SDK in your ingestion (chunk ids, source ids, text hashes). An ingest.* span is a step with a known name; a generic step (ctxflow.step.name) does not count: it records derivation, not the state of an index",
  },
  "source-reads": {
    collected: true,
    name: "Source reads",
    unlockedBy:
      "ingest.parse spans of the ctxflow SDK in your ingestion (source id, version, hash); a data.write span (a record write) counts too. An ingest.* span is a step with a known name; a generic step (ctxflow.step.name) does not count: it records derivation, not the state of a source",
  },
  "target-system": {
    collected: false,
    name: "Target system",
    unlockedBy:
      "Not collected by this version: there is no target-system connector",
  },
};

/**
 * Limits of the ingest past which an attribute is left out: attributes per list (span,
 * event, link, resource, scope; the OTel SDK default), characters of a key, characters of a string
 * of a value the ledger keeps, items of a list in such a value.
 */
export const ATTRIBUTE_LIMITS = {
  perList: 128,
  keyChars: 256,
  valueChars: 8192,
  listItems: 10_000,
} as const;

/** Days the ignored attributes are counted over. */
export const IGNORED_ATTRIBUTES_DAYS = 7;

/** The summary of ignored attributes (`ignoredAttributes` of the capabilities) when nothing was ignored. */
export function noIgnoredAttributes() {
  return {
    total: 0,
    byReason: { unknown_key: 0, over_limit: 0, unusable_evaluation: 0 },
    topKeys: [],
    lastSeen: null,
  };
}
