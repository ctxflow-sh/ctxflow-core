/** Helpers over the capabilities of an environment (`GET /capabilities`). */

import {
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
