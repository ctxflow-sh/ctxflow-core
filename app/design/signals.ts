/**
 * Sample data of `/design/signals`, typed with the PROPOSED extension of
 * `GET /api/environments/:environmentId/capabilities` (proposals 12 to 14). The current fields
 * stay; the new ones are `collected`, `state`, `stoppedDaysAgo`, `emitsOnChange`, `unlocks` and
 * `docsPath`. `unlocks` is derived from the catalogs, never written per signal.
 */
import { SIGNALS, SIGNAL_CATALOG, type SignalId } from "#shared/capabilities";
import { guideHref } from "@/lib/docs-links";
import { unlocksOf, type SignalUnlock } from "@/design/data-views";

/** `active`: arriving. `stopped`: S2-S7 seen, then silent while turns keep arriving. */
export type SignalState = "active" | "stopped" | "never_seen" | "not_collected";

export interface SignalRow {
  signal: SignalId;
  name: string;
  /** False in S8 and S11: this version of the core never records them. */
  collected: boolean;
  present: boolean;
  state: SignalState;
  /** ISO 8601, event time. */
  firstSeen: string | null;
  lastSeen: string | null;
  /** Units that carry the signal over units that could: "41 of 48". Never a percentage. */
  coverage: { numerator: number; denominator: number } | null;
  /** Days between the signal's `lastSeen` and the S1 `lastSeen`; only when `stopped`. */
  stoppedDaysAgo: number | null;
  /** S9 and S10 send events only on changes: a quiet observer is not a stopped one. */
  emitsOnChange: boolean;
  /** Null when the signal is active. For S8 and S11 it names the milestone, not an integration. */
  unlockedBy: string | null;
  /** Section of the guide that explains the integration. */
  docsPath: string | null;
  unlocks: SignalUnlock[];
}

export interface SignalsView {
  environmentId: string;
  /** Last S1 event: the clock `stopped` is measured against. */
  turnsLastSeen: string | null;
  signals: SignalRow[];
}

const ENV = "env_prod_8c1f";
const FIRST = "2026-11-15T08:12:00Z";
const LAST = "2026-11-24T09:47:00Z";
const NOT_COLLECTED: Partial<Record<SignalId, string>> = {
  S8: "Not collected by this version. Ingestion spans (ingest.*) arrive with a later release; the index views use S9 instead.",
  S11: "Not collected by this version. The target-system connector is planned for M16.",
};
const DOCS_ANCHOR: Partial<Record<SignalId, string>> = {
  S1: "/docs/quickstart#agent-spans",
  S2: "/docs/quickstart#identity",
  S3: "/docs/quickstart#tool-spans",
  S4: "/docs/quickstart#retrieval-ids",
  S5: "/docs/quickstart#item-metadata",
  S6: "/docs/quickstart#source-hash",
  S7: "/docs/quickstart#usage",
};

interface Seen {
  state: "active" | "stopped" | "never_seen";
  first?: string;
  last?: string;
  coverage?: [number, number];
  stoppedDays?: number;
}

function build(seen: Partial<Record<SignalId, Seen>>): SignalRow[] {
  return SIGNALS.map((signal) => {
    const cat = SIGNAL_CATALOG[signal];
    const collected = !(signal in NOT_COLLECTED);
    const s = seen[signal];
    const state: SignalState = !collected
      ? "not_collected"
      : (s?.state ?? "never_seen");
    return {
      signal,
      name: cat.name,
      collected,
      present: state === "active" || state === "stopped",
      state,
      firstSeen: s?.first ?? null,
      lastSeen: s?.last ?? null,
      coverage: s?.coverage
        ? { numerator: s.coverage[0], denominator: s.coverage[1] }
        : null,
      stoppedDaysAgo: state === "stopped" ? (s?.stoppedDays ?? null) : null,
      emitsOnChange: signal === "S9" || signal === "S10",
      unlockedBy:
        state === "active" ? null : (NOT_COLLECTED[signal] ?? cat.unlockedBy),
      docsPath:
        state === "active" || !collected
          ? null
          : (guideHref(signal) ?? DOCS_ANCHOR[signal] ?? null),
      unlocks: unlocksOf(signal),
    };
  });
}

/** A healthy RAG environment with one regression: S3 tools stopped 9 days ago. */
export const TYPICAL: SignalsView = {
  environmentId: ENV,
  turnsLastSeen: LAST,
  signals: build({
    S1: { state: "active", first: FIRST, last: LAST, coverage: [48, 48] },
    S2: { state: "active", first: FIRST, last: LAST, coverage: [44, 48] },
    S3: {
      state: "stopped",
      first: FIRST,
      last: "2026-11-15T16:20:00Z",
      stoppedDays: 9,
    },
    S4: { state: "active", first: FIRST, last: LAST, coverage: [41, 48] },
    S5: { state: "active", first: FIRST, last: LAST, coverage: [41, 41] },
    S6: { state: "active", first: FIRST, last: LAST, coverage: [38, 41] },
    S7: { state: "active", first: FIRST, last: LAST, coverage: [38, 41] },
    S9: {
      state: "active",
      first: "2026-11-15T08:00:00Z",
      last: "2026-11-24T07:40:00Z",
    },
    S10: {
      state: "active",
      first: "2026-11-15T08:00:00Z",
      last: "2026-11-23T14:02:00Z",
    },
  }),
};

/** An environment that only sends agent spans (S1). */
export const ONLY_S1: SignalsView = {
  environmentId: ENV,
  turnsLastSeen: LAST,
  signals: build({
    S1: { state: "active", first: FIRST, last: LAST, coverage: [48, 48] },
  }),
};

/** Key created, nothing received yet. */
export const NOTHING_YET: SignalsView = {
  environmentId: ENV,
  turnsLastSeen: null,
  signals: build({}),
};
