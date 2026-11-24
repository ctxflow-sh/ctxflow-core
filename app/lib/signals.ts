/** Helpers over the capabilities of an environment (`GET /capabilities`). */
import {
  SIGNALS,
  SIGNAL_CATALOG,
  type EnvironmentCapabilities,
  type SignalId,
} from "#shared/capabilities";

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

/**
 * Signals of `needs` that the environment lacks, with the integration that unlocks each. With
 * `includeStopped`, a signal that was seen and stopped (state `stopped`) counts as lacking too,
 * and carries its `lastSeen`: surfaces that group what is not available show it as a regression.
 */
export function missingSignals(
  caps: EnvironmentCapabilities,
  needs: readonly SignalId[],
  options: { includeStopped?: boolean } = {},
): MissingSignal[] {
  const stopped = (s: SignalId): boolean =>
    options.includeStopped === true &&
    caps.signals.some((c) => c.signal === s && c.state === "stopped");
  return needs
    .filter((s) => !hasSignals(caps, [s]) || stopped(s))
    .map((signal) => ({
      signal,
      name: SIGNAL_CATALOG[signal].name,
      unlockedBy: SIGNAL_CATALOG[signal].unlockedBy,
      lastSeen: caps.signals.find((c) => c.signal === signal)?.lastSeen ?? null,
    }));
}

/** An item that is not available and the signals it needs (a metric, an omission kind, a step). */
export interface HiddenItem {
  /** Short code or kind, e.g. `M4`. */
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
  S1: "reports no agent turns",
  S2: "reports no session or user ids",
  S3: "reports no tool spans",
  S4: "reports no retriever spans with ids",
  S5: "reports no metadata on the retrieved items",
  S6: "reports no content hash of the items",
  S7: "reports no usage spans",
  S8: "reports no ingestion spans",
  S9: "has no index observer",
  S10: "has no source observer",
  S11: "has no target system connector",
};

/** The part of the product each signal feeds, as the prefix of a group title ("Tool metrics"). */
export const SIGNAL_SUBJECT: Record<SignalId, string> = {
  S1: "Turn",
  S2: "Identity",
  S3: "Tool",
  S4: "Retrieval",
  S5: "Item metadata",
  S6: "Content hash",
  S7: "Usage",
  S8: "Ingestion",
  S9: "Index",
  S10: "Source",
  S11: "Target system",
};

/**
 * Groups not-available items by the signal they miss (R4 H10): one group per signal, in signal
 * order, and an item that misses several signals is in each of them. An item with no missing
 * signal is in no group: it keeps its own explanation.
 */
export function groupMissing(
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
      missing: missingSignals(caps, requires, { includeStopped: true }),
    })),
  );
}

/** Codes of the items that appear in some group. */
export function groupedCodes(groups: readonly SignalGroup[]): Set<string> {
  return new Set(groups.flatMap((g) => g.items.map((i) => i.code)));
}
