/** Helpers over the capabilities of an environment (`GET /capabilities`). */
import { SIGNALS, SIGNAL_CATALOG, type SignalId } from "#shared/capabilities";
import type { AnalyticsEnvironmentCapabilitiesBody as EnvironmentCapabilities } from "@/generated/api/types.gen";

/** A signal the environment lacks and the integration that unlocks it. */
export interface MissingSignal {
  signal: SignalId;
  name: string;
  unlockedBy: string;
  /** Last time the environment saw the signal (ISO 8601); null when it never did. */
  lastSeen?: string | null;
}

/** True when every signal in `needs` is present. */
export function hasSignals(
  caps: EnvironmentCapabilities,
  needs: readonly SignalId[],
): boolean {
  return needs.every((s) =>
    caps.signals.some((c) => c.signal === s && c.present),
  );
}

/** Signals of `needs` that the environment lacks, with the integration that unlocks each. */
export function missingSignals(
  caps: EnvironmentCapabilities,
  needs: readonly SignalId[],
): MissingSignal[] {
  return needs
    .filter((s) => !hasSignals(caps, [s]))
    .map((signal) => ({
      signal,
      name: SIGNAL_CATALOG[signal].name,
      unlockedBy: SIGNAL_CATALOG[signal].unlockedBy,
      lastSeen: caps.signals.find((c) => c.signal === signal)?.lastSeen ?? null,
    }));
}

/** An item that is not available and the signals it needs (a metric, an omission kind, a step). */
export interface HiddenItem {
  /** Metric id or omission kind, e.g. `tool-calls-linked`. */
  code: string;
  /** What is not available, e.g. "Tool calls attributed to a user and a conversation". */
  label: string;
}

/** The items of a surface that share one missing signal: shown as one line. */
export interface SignalGroup {
  signal: MissingSignal;
  items: HiddenItem[];
}

/** How the environment lacks each signal, in the words of the group line ("this environment ..."). */
export const SIGNAL_CAUSE: Record<SignalId, string> = {
  "agent-turns": "reports no agent turns",
  identity: "reports no session or user ids",
  tools: "reports no tool spans",
  "retrieval-ids": "reports no retriever spans with ids",
  "item-metadata": "reports no metadata on the retrieved items",
  "item-hash": "reports no content hash of the items",
  usage: "is not measured by this version",
  ingestion: "reports no ingestion spans",
  "index-writes": "has no index writes from the ingestion",
  "source-reads": "has no source reads from the ingestion",
  "target-system": "has no target system connector",
};

/** The part of the product each signal feeds, as the prefix of a group title ("Tool metrics"). */
export const SIGNAL_SUBJECT: Record<SignalId, string> = {
  "agent-turns": "Turn",
  identity: "Identity",
  tools: "Tool",
  "retrieval-ids": "Retrieval",
  "item-metadata": "Item metadata",
  "item-hash": "Content hash",
  usage: "Usage",
  ingestion: "Ingestion",
  "index-writes": "Index",
  "source-reads": "Source",
  "target-system": "Target system",
};

/**
 * Groups not-available items by the signal they miss: one group per signal, in signal
 * order, and an item that misses several signals is in each of them. An item with no missing
 * signal is in no group: it keeps its own explanation.
 */
function groupMissing(
  parts: readonly (HiddenItem & { missing: readonly MissingSignal[] })[],
): SignalGroup[] {
  const groups = new Map<SignalId, SignalGroup>();
  for (const { code, label, missing } of parts) {
    for (const signal of missing) {
      const group = groups.get(signal.signal) ?? { signal, items: [] };
      group.items.push({ code, label });
      groups.set(signal.signal, group);
    }
  }
  return [...groups.values()].sort(
    (a, b) =>
      SIGNALS.indexOf(a.signal.signal) - SIGNALS.indexOf(b.signal.signal),
  );
}

/** `groupMissing` for items that declare the signals they `requires`, judged against `caps`. */
export function groupBySignal(
  caps: EnvironmentCapabilities,
  items: readonly (HiddenItem & { requires: readonly SignalId[] })[],
): SignalGroup[] {
  return groupMissing(
    items.map(({ code, label, requires }) => ({
      code,
      label,
      missing: missingSignals(caps, requires),
    })),
  );
}

/** Codes of the items that appear in some group. */
export function groupedCodes(groups: readonly SignalGroup[]): Set<string> {
  return new Set(groups.flatMap((g) => g.items.map((i) => i.code)));
}

/** A signal that was seen and stopped while turns keep arriving: its figures cover until `lastSeen`. */
export interface StoppedSignal {
  signal: SignalId;
  name: string;
  /** Whole days between its last event and the last turn (from the API). */
  daysAgo: number;
  lastSeen: string;
}

/** Signals of `needs` in state `stopped`: they stay present, so their figures stay on screen. */
export function stoppedSignals(
  caps: EnvironmentCapabilities,
  needs: readonly SignalId[],
): StoppedSignal[] {
  return caps.signals.flatMap((c) =>
    needs.includes(c.signal) &&
    c.state === "stopped" &&
    c.stoppedDaysAgo !== null &&
    c.lastSeen !== null
      ? [
          {
            signal: c.signal,
            name: c.name,
            daysAgo: c.stoppedDaysAgo,
            lastSeen: c.lastSeen,
          },
        ]
      : [],
  );
}
