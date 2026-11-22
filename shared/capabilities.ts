import { z } from "zod";

/** Signals of core-architecture §2.5, in order. Single source: the `signal_kind` DB enum is built from it. */
export const SIGNALS = [
  "S1",
  "S2",
  "S3",
  "S4",
  "S5",
  "S6",
  "S7",
  "S8",
  "S9",
  "S10",
  "S11",
] as const;
export type SignalId = (typeof SIGNALS)[number];

/** Signals the normalizer derives from the canonical rows; S7 is aggregated from spans. */
export const DERIVED_SIGNALS = ["S1", "S2", "S3", "S4", "S5", "S6"] as const;

/** What each signal is and the integration that unlocks it (core-architecture §2.5). */
export const SIGNAL_CATALOG: Record<
  SignalId,
  { name: string; unlockedBy: string }
> = {
  S1: {
    name: "Turn",
    unlockedBy:
      "Agent spans (OTel GenAI invoke_agent, OpenInference AGENT/CHAIN, ctxflow-otel agent.turn)",
  },
  S2: {
    name: "Identity",
    unlockedBy: "session.id / gen_ai.conversation.id and user.id on the spans",
  },
  S3: {
    name: "Tools",
    unlockedBy:
      "Tool spans (execute_tool, OpenInference TOOL, ctxflow-otel tool calls)",
  },
  S4: {
    name: "Retrieval with ids",
    unlockedBy: "Retriever spans with document.id and score",
  },
  S5: {
    name: "Item metadata",
    unlockedBy: "document.metadata on the retriever spans (C1 keys)",
  },
  S6: {
    name: "Item content hash",
    unlockedBy: "ctxflow-edge CustodyProcessor (hashes document.content)",
  },
  S7: {
    name: "Usage",
    unlockedBy: "ctxflow-edge usage evaluator (ctxflow.usage spans)",
  },
  S8: { name: "Ingestion", unlockedBy: "ingest.* spans with C1 metadata" },
  S9: { name: "Index observer", unlockedBy: "index.change events (N1-N4)" },
  S10: { name: "Source observer", unlockedBy: "source.version events" },
  S11: {
    name: "Target system",
    unlockedBy: "An audit connector that writes sink_record",
  },
};

/** Params of `GET /api/environments/:environmentId/capabilities`. */
export const capabilitiesParamsSchema = z.object({
  environmentId: z.string().min(1),
});

/** Units that carry the signal over units that could: "3 of 5". Never a percentage. */
interface SignalCoverage {
  numerator: number;
  denominator: number;
}

interface SignalCapability {
  signal: SignalId;
  name: string;
  present: boolean;
  /** ISO 8601, event time; null while the signal is absent, or present but its rows carry no time. */
  firstSeen: string | null;
  lastSeen: string | null;
  /** Null when the signal has no denominator or is absent (the reader must not show 0 %). */
  coverage: SignalCoverage | null;
  /** The integration that unlocks the signal; null when it is present. */
  unlockedBy: string | null;
}

/** Response of `GET /api/environments/:environmentId/capabilities`: always S1..S11. */
export interface EnvironmentCapabilities {
  environmentId: string;
  signals: SignalCapability[];
}
