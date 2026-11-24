/**
 * Sample data of the R4 H10 mockup: a RAG agent without tools. Everything that needs S3 (tool
 * spans) is not available, and the page folds it into one line per surface. Built from the
 * shared fixtures so the "today" side renders the real components with the same data.
 */
import {
  SIGNALS,
  SIGNAL_CATALOG,
  type EnvironmentCapabilities,
} from "#shared/capabilities";
import { missingSignalsReason, type EnvironmentMetrics } from "#shared/metrics";
import {
  OMISSION_CATALOG,
  type OmissionKindSummary,
  type OmissionSummary,
} from "#shared/omissions";
import type { TurnDetail } from "#shared/agent-read";
import { C6_METRIC } from "@/design/lineage";
import type { HiddenItem } from "@/components/views/MissingSignalGroup.vue";
import {
  capabilitiesFor,
  metricsFor,
  missingSignals,
  omissionSummaryFor,
  turnFor,
} from "@/design/fixtures";

/** Every signal but S3, which a RAG agent without tools never emits. */
export const RAG_CAPS: EnvironmentCapabilities = (() => {
  const full = capabilitiesFor("full");
  return {
    ...full,
    signals: full.signals.map((s) =>
      s.signal === "S3"
        ? {
            ...s,
            present: false,
            firstSeen: null,
            lastSeen: null,
            coverage: null,
            unlockedBy: SIGNAL_CATALOG.S3.unlockedBy,
          }
        : s,
    ),
  };
})();

export const S3_MISSING = missingSignals(RAG_CAPS, ["S3"]);
export const S3 = S3_MISSING[0] ?? {
  signal: SIGNALS[2],
  name: SIGNAL_CATALOG.S3.name,
  unlockedBy: SIGNAL_CATALOG.S3.unlockedBy,
};

const S3_REASON = missingSignalsReason(["S3"]);

/** `GET /metrics` for the RAG agent: M4 and M5 need S3 and are unavailable, never 0. */
export const RAG_METRICS: EnvironmentMetrics = (() => {
  const full = metricsFor("full");
  return {
    ...full,
    metrics: full.metrics.map((m) => {
      if (m.id === "C6") return C6_METRIC.available;
      if (m.id !== "M4" && m.id !== "M5") return m;
      return {
        ...m,
        status: "unavailable",
        numerator: null,
        denominator: null,
        ratio: null,
        reason: S3_REASON,
        unlockedBy: SIGNAL_CATALOG.S3.unlockedBy,
      };
    }),
  };
})();

/** `GET /omissions/summary`: `no_retrieval` (S1, S3) and `tool_failed` (S3) are unavailable. */
export const RAG_OMISSIONS: OmissionSummary = (() => {
  const full = omissionSummaryFor("full");
  const kinds: OmissionKindSummary[] = full.kinds.map((k) => {
    if (k.kind === "stale_context") {
      return {
        ...k,
        status: "available",
        count: 12,
        reason: null,
        unlockedBy: null,
      };
    }
    if (!OMISSION_CATALOG[k.kind].requires.includes("S3")) return k;
    return {
      ...k,
      status: "unavailable",
      count: null,
      reason: S3_REASON,
      unlockedBy: SIGNAL_CATALOG.S3.unlockedBy,
    };
  });
  return { ...full, kinds };
})();

/** Metrics hidden by the missing S3, as the group line lists them. */
export const HIDDEN_METRICS: HiddenItem[] = RAG_METRICS.metrics
  .filter((m) => m.status === "unavailable")
  .map((m) => ({ code: m.id, label: m.label }));

/** Omission kinds hidden by the missing S3. */
export const HIDDEN_KINDS: HiddenItem[] = RAG_OMISSIONS.kinds
  .filter((k) => k.status === "unavailable")
  .map((k) => ({ code: k.kind, label: k.label }));

/** The turn of a RAG agent: the retrieval and the answer, no tool call; one omission kind left. */
export const RAG_TURN: TurnDetail = (() => {
  const t = turnFor("full");
  return {
    ...t,
    toolCalls: t.toolCalls.filter((c) => c.kind === "retriever"),
    omissions: t.omissions.filter((o) => o.kind === "context_ignored"),
  };
})();

/** Steps of the turn hidden by the missing S3 (the "Tool calls" step of the timeline). */
export const HIDDEN_STEPS: HiddenItem[] = [
  { code: "tools", label: "Tool calls of the turn" },
];
