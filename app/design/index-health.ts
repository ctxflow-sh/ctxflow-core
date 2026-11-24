/**
 * Sample data of `/design/index-health`, typed with the PROPOSED response of
 * `GET /api/environments/:environmentId/data/index-health`. Rules: core-architecture M13
 * proposals 3 to 6. Scenario functions stand for what the API would return.
 */
import {
  N2_UNLOCK,
  OBSERVER_DOCS,
  S9_UNLOCK,
  available,
  partial,
  ratioOf,
  unavailable,
  type AppliedRange,
  type Figure,
  type ObserverLevel,
  type Ratio,
} from "@/design/data-views";

/** C1 coverage of one index: live chunks with `source_id` and `source_version`, over live chunks. */
export interface IndexCoverage {
  indexName: string;
  level: ObserverLevel;
  liveChunks: number;
  coverage: Figure<Ratio>;
}

/** M2 for one `id_mode`: chunks of re-ingested groups that kept their `chunk_id`. */
export interface IdStabilityRow {
  idMode: "default" | "deterministic";
  stability: Figure<Ratio>;
}

export interface DailyChange {
  /** UTC day, `YYYY-MM-DD`. */
  day: string;
  inserts: number;
  updates: number;
  deletes: number;
  /** `resync` baselines: not changes, counted apart. */
  baselines: number;
}

export interface DailyChanges {
  /** The range of the series: the last 30 days when the query has none (`defaulted`). */
  range: AppliedRange;
  /** Largest `inserts + updates + deletes` of a day, to scale the bars. */
  peak: number;
  days: DailyChange[];
}

export interface LagStats {
  medianS: number;
  p95S: number;
  maxS: number;
  /** Changes whose lag was measured. */
  measured: number;
  /** Changes with no matching index event yet, and the age of the oldest. */
  pending: { count: number; oldestAgeS: number | null };
  /** Sum of the two polling windows: how far each lag can be off. Shown apart. */
  uncertaintyS: number;
}

export interface IndexHealth {
  environmentId: string;
  /** Instant the "now" figures are computed at (`to`, or the query time). */
  asOf: string;
  range: AppliedRange;
  coverage: { indexes: IndexCoverage[]; total: Figure<Ratio> };
  idStability: Figure<IdStabilityRow[]>;
  daily: Figure<DailyChanges>;
  lag: Figure<LagStats>;
}

const ALL_TIME: AppliedRange = {
  from: null,
  to: null,
  defaulted: false,
  label: "All time",
};
const LAST_30: AppliedRange = {
  from: "2026-10-25T00:00:00Z",
  to: "2026-11-25T00:00:00Z",
  defaulted: true,
  label: "Last 30 days (default for this series)",
};
const ENV = "env_prod_8c1f";
const AS_OF = "2026-11-24T09:30:00Z";

/** A plausible 30-day series: quiet weekends, one bulk re-ingest, a deletion sweep. */
function series(): DailyChanges {
  const days: DailyChange[] = [];
  for (let i = 0; i < 30; i += 1) {
    const d = new Date(Date.UTC(2026, 9, 25 + i));
    const weekend = d.getUTCDay() === 0 || d.getUTCDay() === 6;
    const base = weekend ? 3 : 14 + ((i * 7) % 11);
    const bulk = i === 12 ? 120 : 0;
    days.push({
      day: d.toISOString().slice(0, 10),
      inserts: base + bulk,
      updates: Math.round(base / 3) + (bulk > 0 ? 40 : 0),
      deletes: i === 21 ? 38 : ((i * 3) % 5) * Number(!weekend),
      baselines: i === 0 ? 1842 : 0,
    });
  }
  const peak = Math.max(...days.map((d) => d.inserts + d.updates + d.deletes));
  return { range: LAST_30, peak, days };
}

const NO_REINGEST =
  "No re-ingestion of an unchanged version in this period: there is nothing to compare.";

/** Everything present: two N2 indexes, S9 and S10 both at N2. */
export const FULL: IndexHealth = {
  environmentId: ENV,
  asOf: AS_OF,
  range: ALL_TIME,
  coverage: {
    indexes: [
      {
        indexName: "kb-main",
        level: "N2",
        liveChunks: 1642,
        coverage: available(ratioOf(1590, 1642)),
      },
      {
        indexName: "faq-v2",
        level: "N2",
        liveChunks: 214,
        coverage: available(ratioOf(214, 214)),
      },
    ],
    total: available(ratioOf(1804, 1856)),
  },
  idStability: available<IdStabilityRow[]>([
    { idMode: "default", stability: available(ratioOf(118, 190)) },
    { idMode: "deterministic", stability: available(ratioOf(96, 96)) },
  ]),
  daily: available(series()),
  lag: available({
    medianS: 42,
    p95S: 370,
    maxS: 2460,
    measured: 37,
    pending: { count: 3, oldestAgeS: 8040 },
    uncertaintyS: 120,
  }),
};

/** An index observed at N1 (versions only): partial stability, lag "needs N2". */
export const N1: IndexHealth = {
  ...FULL,
  coverage: {
    indexes: [
      {
        indexName: "kb-main",
        level: "N1",
        liveChunks: 1642,
        coverage: available(ratioOf(1590, 1642)),
      },
    ],
    total: available(ratioOf(1590, 1642)),
  },
  idStability: available<IdStabilityRow[]>([
    {
      idMode: "default",
      stability: partial(
        ratioOf(118, 190),
        "N1: a text change with the same version cannot be told apart. The figure can be too high.",
        N2_UNLOCK,
        OBSERVER_DOCS.S9,
      ),
    },
    {
      idMode: "deterministic",
      stability: unavailable(NO_REINGEST, null),
    },
  ]),
  lag: unavailable(
    "Lag needs content hashes on both sides: it is not measured at N1, and it is not approximated.",
    N2_UNLOCK,
    OBSERVER_DOCS.S10,
  ),
};

/** No S9 in the environment: every block is `unavailable` with the signal that unlocks it. */
export const NO_S9: IndexHealth = {
  environmentId: ENV,
  asOf: AS_OF,
  range: ALL_TIME,
  coverage: {
    indexes: [],
    total: unavailable(
      "Needs the index observer: without index events there are no live chunks to count.",
      S9_UNLOCK,
      OBSERVER_DOCS.S9,
    ),
  },
  idStability: unavailable(
    "Needs the index observer.",
    S9_UNLOCK,
    OBSERVER_DOCS.S9,
  ),
  daily: unavailable("Needs the index observer.", S9_UNLOCK, OBSERVER_DOCS.S9),
  lag: unavailable(
    "Needs the index observer and the source observer.",
    `${S9_UNLOCK}; S10 Source observer: source.version events`,
    OBSERVER_DOCS.S9,
  ),
};

/** S9 is present but the range holds no event: empty, not unavailable. */
export const EMPTY: IndexHealth = {
  environmentId: ENV,
  asOf: AS_OF,
  range: {
    from: "2026-11-01T00:00:00Z",
    to: "2026-11-02T00:00:00Z",
    defaulted: false,
    label: "1 Nov to 2 Nov",
  },
  coverage: {
    indexes: [],
    total: unavailable("No live chunks at the end of this range.", null),
  },
  idStability: available<IdStabilityRow[]>([
    {
      idMode: "default",
      stability: unavailable(NO_REINGEST, null),
    },
    {
      idMode: "deterministic",
      stability: unavailable(NO_REINGEST, null),
    },
  ]),
  daily: unavailable("No index events in this range.", null),
  lag: unavailable("No source change in this range.", null),
};

export type ViewState = "unavailable" | "empty" | "ready";

/** Which of the three whole-page states a response is in. */
export function viewStateOf(data: IndexHealth): ViewState {
  if (data.coverage.indexes.length > 0) return "ready";
  return data.coverage.total.status === "unavailable" &&
    data.coverage.total.unlockedBy !== null
    ? "unavailable"
    : "empty";
}
