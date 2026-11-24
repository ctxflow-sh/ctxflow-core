/**
 * Sample data of `/design/sources`, typed with the PROPOSED response of
 * `GET /api/environments/:environmentId/data/sources` (proposal 7). One row per
 * (`source_name`, `source_id`) with its last `source_event`.
 */
import {
  N2_UNLOCK,
  OBSERVER_DOCS,
  S10_UNLOCK,
  S9_UNLOCK,
  available,
  unavailable,
  type AppliedRange,
  type Figure,
  type ObserverLevel,
} from "@/design/data-views";

export interface SourceRow {
  sourceName: string;
  sourceId: string;
  /** sha256 at N2; ETag or `<mtime_ns>:<size>` at N1. */
  version: string;
  /** Null at N1. */
  hash: string | null;
  level: ObserverLevel;
  op: "insert" | "update" | "delete";
  /** Last event that is not a `resync`; null when only baselines exist. */
  lastChangedAt: string | null;
  /** When the observer first saw the source: the label of a baseline row. */
  firstObservedAt: string;
  /** From the index (S9). */
  liveChunks: Figure<number>;
  /** The index holds the current `source_hash`; at N1 it is unknown. */
  indexUpToDate: Figure<boolean>;
  /** Last source event is a delete and live chunks > 0. */
  deletedStillIndexed: Figure<boolean>;
}

export interface SourcesTotals {
  observed: Figure<number>;
  changedInRange: Figure<number>;
  deletedStillIndexed: Figure<number>;
  indexBehind: Figure<number>;
}

export interface SourceFreshness {
  environmentId: string;
  range: AppliedRange;
  /** Order applied: deleted-with-chunks first, index-behind second, then `lastChangedAt` desc. */
  sort: "deleted_indexed_first";
  totals: SourcesTotals;
  items: SourceRow[];
  nextCursor: string | null;
}

const ENV = "env_prod_8c1f";
const RANGE: AppliedRange = {
  from: "2026-11-17T00:00:00Z",
  to: "2026-11-24T00:00:00Z",
  defaulted: false,
  label: "17 Nov to 24 Nov",
};
const H = (c: string): string => c.repeat(64).slice(0, 64);

const NEEDS_N2_UP_TO_DATE =
  "Needs the source observer at N2: at N1 the version is an ETag or mtime and cannot be compared with the content the index has.";

function row(
  r: Omit<SourceRow, "liveChunks" | "indexUpToDate" | "deletedStillIndexed"> & {
    chunks: number;
    upToDate: boolean | "unknown";
  },
): SourceRow {
  const { chunks, upToDate, ...rest } = r;
  const deleted = r.op === "delete" && chunks > 0;
  return {
    ...rest,
    liveChunks: available(chunks),
    indexUpToDate:
      upToDate === "unknown"
        ? unavailable(NEEDS_N2_UP_TO_DATE, N2_UNLOCK, OBSERVER_DOCS.S10)
        : available(upToDate),
    deletedStillIndexed: available(deleted),
  };
}

const ITEMS: SourceRow[] = [
  row({
    sourceName: "kb-git",
    sourceId: "kb/legacy-faq",
    version: H("a1"),
    hash: H("a1"),
    level: "N2",
    op: "delete",
    lastChangedAt: "2026-11-23T14:02:00Z",
    firstObservedAt: "2026-11-15T08:00:00Z",
    chunks: 3,
    upToDate: false,
  }),
  row({
    sourceName: "kb-git",
    sourceId: "kb/internal-hr",
    version: H("b2"),
    hash: H("b2"),
    level: "N2",
    op: "delete",
    lastChangedAt: "2026-11-19T10:15:00Z",
    firstObservedAt: "2026-11-15T08:00:00Z",
    chunks: 41,
    upToDate: false,
  }),
  row({
    sourceName: "kb-git",
    sourceId: "kb/shipping-times",
    version: H("c3"),
    hash: H("c3"),
    level: "N2",
    op: "update",
    lastChangedAt: "2026-11-24T07:40:00Z",
    firstObservedAt: "2026-11-15T08:00:00Z",
    chunks: 14,
    upToDate: false,
  }),
  row({
    sourceName: "kb-git",
    sourceId: "kb/refunds-policy",
    version: H("d4"),
    hash: H("d4"),
    level: "N2",
    op: "update",
    lastChangedAt: "2026-11-20T11:30:00Z",
    firstObservedAt: "2026-11-15T08:00:00Z",
    chunks: 22,
    upToDate: true,
  }),
  row({
    sourceName: "drive-docs",
    sourceId: "drive/pricing-sheet",
    version: H("e5"),
    hash: H("e5"),
    level: "N2",
    op: "insert",
    lastChangedAt: null,
    firstObservedAt: "2026-11-15T08:12:00Z",
    chunks: 8,
    upToDate: true,
  }),
  row({
    sourceName: "wiki",
    sourceId: "wiki/onboarding",
    version: "1731923400123456789:48211",
    hash: null,
    level: "N1",
    op: "update",
    lastChangedAt: "2026-11-22T09:10:00Z",
    firstObservedAt: "2026-11-16T12:00:00Z",
    chunks: 9,
    upToDate: "unknown",
  }),
  row({
    sourceName: "wiki",
    sourceId: "wiki/old-runbook",
    version: '"33a64df5"',
    hash: null,
    level: "N1",
    op: "delete",
    lastChangedAt: "2026-11-18T16:45:00Z",
    firstObservedAt: "2026-11-16T12:00:00Z",
    chunks: 0,
    upToDate: "unknown",
  }),
];

/** Everything present: S9 and S10, N2 and N1 sources mixed. */
export const FULL: SourceFreshness = {
  environmentId: ENV,
  range: RANGE,
  sort: "deleted_indexed_first",
  totals: {
    observed: available(128),
    changedInRange: available(17),
    deletedStillIndexed: available(2),
    indexBehind: available(5),
  },
  items: ITEMS,
  nextCursor: "eyJrIjoid2lraS9vbGQtcnVuYm9vayJ9",
};

const NEEDS_S9 = "Needs the index observer: the index side is not observed.";

/** S10 present, no S9: the source columns are real, the index columns are `n/a`. */
export const NO_S9: SourceFreshness = {
  ...FULL,
  totals: {
    ...FULL.totals,
    deletedStillIndexed: unavailable(NEEDS_S9, S9_UNLOCK, OBSERVER_DOCS.S9),
    indexBehind: unavailable(NEEDS_S9, S9_UNLOCK, OBSERVER_DOCS.S9),
  },
  items: ITEMS.map((r) => ({
    ...r,
    liveChunks: unavailable<number>(NEEDS_S9, S9_UNLOCK, OBSERVER_DOCS.S9),
    indexUpToDate: unavailable<boolean>(NEEDS_S9, S9_UNLOCK, OBSERVER_DOCS.S9),
    deletedStillIndexed: unavailable<boolean>(
      NEEDS_S9,
      S9_UNLOCK,
      OBSERVER_DOCS.S9,
    ),
  })),
  nextCursor: null,
};

const NEEDS_S10 = "Needs the source observer: no source event was received.";

/** No S10: the whole view is `n/a`. */
export const NO_S10: SourceFreshness = {
  environmentId: ENV,
  range: { ...RANGE, label: "All time", from: null, to: null },
  sort: "deleted_indexed_first",
  totals: {
    observed: unavailable(NEEDS_S10, S10_UNLOCK, OBSERVER_DOCS.S10),
    changedInRange: unavailable(NEEDS_S10, S10_UNLOCK, OBSERVER_DOCS.S10),
    deletedStillIndexed: unavailable(NEEDS_S10, S10_UNLOCK, OBSERVER_DOCS.S10),
    indexBehind: unavailable(NEEDS_S10, S10_UNLOCK, OBSERVER_DOCS.S10),
  },
  items: [],
  nextCursor: null,
};

/** S10 present but it observed no source yet: empty, not unavailable. */
export const EMPTY: SourceFreshness = {
  environmentId: ENV,
  range: { ...RANGE, label: "All time", from: null, to: null },
  sort: "deleted_indexed_first",
  totals: {
    observed: available(0),
    changedInRange: available(0),
    deletedStillIndexed: available(0),
    indexBehind: available(0),
  },
  items: [],
  nextCursor: null,
};
