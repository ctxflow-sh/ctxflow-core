/**
 * Capabilities of an environment (core-architecture §2.5): S1-S11 with what the core has seen,
 * the state of each signal (`active`, `stopped`, `never_seen`, `not_collected`) and what it
 * unlocks, derived from the metric, omission and data view catalogs (one source, nothing written
 * by hand per signal). Pure function of the rows of `environment_signal`; the web mockups build
 * their sample data with it too, so they have the shape of the real response.
 */
import {
  SIGNALS,
  SIGNAL_CATALOG,
  STOPPABLE_SIGNALS,
  STOPPED_AFTER_DAYS,
  noIgnoredAttributes,
  type CustodyKeySeen,
  type CustodyMode,
  type EnvironmentCapabilities,
  type IgnoredAttributes,
  type NotEvaluatedReason,
  type SignalCapability,
  type SignalId,
  type SignalState,
} from "./capabilities";
import { unlocksOf } from "./data-views";
import { CUSTODY_GUIDE_PATH, signalGuidePath } from "./docs";

/** A row of `environment_signal`. */
export interface SignalSeen {
  signal: SignalId;
  firstSeen: Date | null;
  lastSeen: Date | null;
  num: number | null;
  den: number | null;
}

/** Turns reported as not evaluated for one reason, from `usage_unevaluated`. */
export interface UnevaluatedSeen {
  reason: NotEvaluatedReason;
  turns: number;
  lastSeen: Date;
}

const DAY_MS = 24 * 60 * 60 * 1000;

/** Signals that send events only when something changes: a quiet period is not a stop. */
const ON_CHANGE: readonly SignalId[] = ["S9", "S10"];

/**
 * Whole days a signal has been silent while turns keep arriving, when that is over
 * `STOPPED_AFTER_DAYS` (S2-S7 only: S9 and S10 have no heartbeat, so a quiet observer and a dead
 * one look the same); null otherwise.
 */
function stoppedDays(
  signal: SignalId,
  row: SignalSeen,
  turnsLastSeen: Date | null,
): number | null {
  if (
    !STOPPABLE_SIGNALS.includes(signal) ||
    row.lastSeen === null ||
    turnsLastSeen === null
  ) {
    return null;
  }
  const silent = turnsLastSeen.getTime() - row.lastSeen.getTime();
  return silent > STOPPED_AFTER_DAYS * DAY_MS
    ? Math.floor(silent / DAY_MS)
    : null;
}

/** The state of a signal: what the version collects, whether it was seen and whether it stopped. */
function stateOf(
  collected: boolean,
  seen: boolean,
  stoppedAfterDays: number | null,
): SignalState {
  if (!collected) return "not_collected";
  if (!seen) return "never_seen";
  return stoppedAfterDays === null ? "active" : "stopped";
}

/** The response of `GET /api/environments/:environmentId/capabilities`. */
export function buildCapabilities(
  environmentId: string,
  rows: readonly SignalSeen[],
  unevaluated: readonly UnevaluatedSeen[] = [],
  custodyMode: CustodyMode | null = null,
  custodyKeys: readonly CustodyKeySeen[] = [],
  ignoredAttributes: IgnoredAttributes = noIgnoredAttributes(),
): EnvironmentCapabilities {
  const seen = new Map(rows.map((r) => [r.signal, r]));
  const turnsLastSeen = seen.get("S1")?.lastSeen ?? null;
  const skipped = unevaluated.find((u) => u.turns > 0);
  return {
    environmentId,
    custodyMode,
    custodyKeys: [...custodyKeys],
    ignoredAttributes,
    signals: SIGNALS.map((signal): SignalCapability => {
      const { name, unlockedBy, collected } = SIGNAL_CATALOG[signal];
      const row = seen.get(signal);
      const days =
        row === undefined ? null : stoppedDays(signal, row, turnsLastSeen);
      const state = stateOf(collected, row !== undefined, days);
      const active = state === "active";
      return {
        signal,
        name,
        present: row !== undefined,
        firstSeen: row?.firstSeen?.toISOString() ?? null,
        lastSeen: row?.lastSeen?.toISOString() ?? null,
        coverage:
          row === undefined || row.num === null || row.den === null
            ? null
            : { numerator: row.num, denominator: row.den },
        unlockedBy: row === undefined ? unlockedBy : null,
        collected,
        state,
        stoppedDaysAgo: days,
        emitsOnChange: ON_CHANGE.includes(signal),
        docsPath: active || !collected ? null : signalGuidePath(signal),
        unlocks: unlocksOf(signal),
        unevaluated:
          signal === "S7" && skipped !== undefined
            ? {
                reason: skipped.reason,
                turns: skipped.turns,
                lastSeen: skipped.lastSeen.toISOString(),
                docsPath: CUSTODY_GUIDE_PATH,
              }
            : null,
      };
    }),
  };
}
