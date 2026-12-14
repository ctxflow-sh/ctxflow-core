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
