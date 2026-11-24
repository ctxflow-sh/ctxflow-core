/**
 * Sample data of `/design/signals`: the response of `GET /api/environments/:environmentId/capabilities`,
 * built with the same function the server uses (`buildCapabilities`), so the mockup has the shape of
 * the real response: `collected`, `state`, `stoppedDaysAgo`, `emitsOnChange`, `unlocks` and `docsPath`
 * next to the fields that were already there.
 */
import type { EnvironmentCapabilities, SignalId } from "#shared/capabilities";
import {
  buildCapabilities,
  type SignalSeen,
} from "#shared/signal-capabilities";

const ENV = "env_prod_8c1f";
const FIRST = "2026-11-15T08:12:00Z";
const LAST = "2026-11-24T09:47:00Z";

function seen(
  signal: SignalId,
  first: string,
  last: string,
  coverage?: [number, number],
): SignalSeen {
  return {
    signal,
    firstSeen: new Date(first),
    lastSeen: new Date(last),
    num: coverage?.[0] ?? null,
    den: coverage?.[1] ?? null,
  };
}

/** A healthy RAG environment with one regression: S3 tools stopped 8 days before the last turn. */
export const TYPICAL: EnvironmentCapabilities = buildCapabilities(ENV, [
  seen("S1", FIRST, LAST, [48, 48]),
  seen("S2", FIRST, LAST, [44, 48]),
  seen("S3", FIRST, "2026-11-15T16:20:00Z"),
  seen("S4", FIRST, LAST, [41, 48]),
  seen("S5", FIRST, LAST, [41, 41]),
  seen("S6", FIRST, LAST, [38, 41]),
  seen("S7", FIRST, LAST, [38, 41]),
  seen("S9", "2026-11-15T08:00:00Z", "2026-11-24T07:40:00Z"),
  seen("S10", "2026-11-15T08:00:00Z", "2026-11-23T14:02:00Z"),
]);

/** An environment that only sends agent spans (S1). */
export const ONLY_S1: EnvironmentCapabilities = buildCapabilities(ENV, [
  seen("S1", FIRST, LAST, [48, 48]),
]);

/** Key created, nothing received yet. */
export const NOTHING_YET: EnvironmentCapabilities = buildCapabilities(ENV, []);
