/**
 * Contract of the "data side" views (M13): the types they share, the `DATA_VIEW_CATALOG` and the
 * response of each view. Every figure is a `Figure<T>` with a `status`, so a missing signal is
 * `unavailable` with `value: null`, never 0. One definition for the server and the web.
 */
import { z } from "zod";
import { pageQuerySchema } from "./agent-read";
import { SIGNAL_CATALOG, type SignalId } from "./capabilities";
import { signalGuidePath } from "./docs";
import { METRIC_CATALOG, rangeFields, rangeIsOrdered } from "./metrics";
import { OMISSION_CATALOG } from "./omissions";

export type DataStatus = "available" | "partial" | "unavailable";

/** A figure of a data view: the value only when it is known, the cause and the unlock when not. */
export type Figure<T> =
  | {
      status: "available";
      value: T;
      reason: null;
      unlockedBy: null;
      docsPath: null;
    }
  | {
      status: "partial";
      value: T;
      reason: string;
      unlockedBy: string | null;
      docsPath: string | null;
    }
  | {
      status: "unavailable";
      value: null;
      reason: string;
      /** Null when nothing unlocks it (e.g. no live chunks yet): the figure is empty, not missing. */
      unlockedBy: string | null;
      docsPath: string | null;
    };

/** Numerator, denominator and ratio, all computed by the API (no arithmetic in the UI). */
export interface Ratio {
  numerator: number;
  denominator: number;
  ratio: number;
}

/** The range the API applied, echoed back. `defaulted` is true when the server chose it. */
export interface AppliedRange {
  from: string | null;
  to: string | null;
  defaulted: boolean;
  label: string;
}

/** Level of an observer: N1 sees versions only, N2 also sees content hashes. */
export type ObserverLevel = "N1" | "N2";

/** An `available` figure: the value, no reason. */
export function available<T>(value: T): Figure<T> {
  return {
    status: "available",
    value,
    reason: null,
    unlockedBy: null,
    docsPath: null,
  };
}

/** A `partial` figure: the value, and why it may be off. */
export function partial<T>(
  value: T,
  reason: string,
  unlockedBy: string | null = null,
  docsPath: string | null = null,
): Figure<T> {
  return { status: "partial", value, reason, unlockedBy, docsPath };
}

/** An `unavailable` figure: no value, the reason and what unlocks it. */
export function unavailable<T>(
  reason: string,
  unlockedBy: string | null,
  docsPath: string | null = null,
): Figure<T> {
  return { status: "unavailable", value: null, reason, unlockedBy, docsPath };
}

/** Sample-data helper: what the API would return for a ratio. */
export function ratioOf(numerator: number, denominator: number): Ratio {
  return { numerator, denominator, ratio: numerator / denominator };
}

/** Docs section of an observer signal (`docsPath` of the unlock). */
export const OBSERVER_DOCS = {
  S9: signalGuidePath("S9"),
  S10: signalGuidePath("S10"),
} as const;

const unlock = (id: SignalId): string =>
  `${id} ${SIGNAL_CATALOG[id].name}: ${SIGNAL_CATALOG[id].unlockedBy}`;
export const S9_UNLOCK = unlock("S9");
export const S10_UNLOCK = unlock("S10");
export const S4_UNLOCK = unlock("S4");
export const N2_UNLOCK =
  "Source observer at level N2 (content hash) and an index adapter that declares ctxflow.source_hash";

/** Wording of a data view in the catalog; `requires` feeds the "unlocks" of the signals page. */
interface DataViewSpec {
  label: string;
  definition: string;
  requires: readonly SignalId[];
}

export const DATA_VIEW_IDS = [
  "index-health",
  "sources",
  "never-retrieved",
] as const;
export type DataViewId = (typeof DATA_VIEW_IDS)[number];

/** Proposed `DATA_VIEW_CATALOG`, the twin of `METRIC_CATALOG`. */
export const DATA_VIEW_CATALOG: Record<DataViewId, DataViewSpec> = {
  "index-health": {
    label: "Index health",
    definition:
      "Source coverage of the live chunks, ID stability, adds and deletes per day, lag source to index.",
    requires: ["S9"],
  },
  sources: {
    label: "Source freshness",
    definition:
      "Per source: the last version, when it changed, and whether the index has it.",
    requires: ["S10"],
  },
  "never-retrieved": {
    label: "Never retrieved",
    definition:
      "Live chunks and documents that no agent retrieved in the range.",
    requires: ["S4", "S9"],
  },
};

/** What a signal enables, derived from the three catalogs (one source, nothing written by hand). */
export interface SignalUnlock {
  kind: "metric" | "omission" | "view";
  id: string;
  label: string;
}

/** Metrics, omission kinds and views whose catalog `requires` the signal. */
export function unlocksOf(signal: SignalId): SignalUnlock[] {
  const metrics = Object.entries(METRIC_CATALOG)
    .filter(([, m]) => m.requires.includes(signal))
    .map(([id, m]) => ({ kind: "metric" as const, id, label: m.label }));
  const omissions = Object.entries(OMISSION_CATALOG)
    .filter(([, o]) => o.requires.includes(signal))
    .map(([id, o]) => ({ kind: "omission" as const, id, label: o.label }));
  const views = Object.entries(DATA_VIEW_CATALOG)
    .filter(([, v]) => v.requires.includes(signal))
    .map(([id, v]) => ({ kind: "view" as const, id, label: v.label }));
  return [...metrics, ...omissions, ...views];
}

// ---------------------------------------------------------------------------------------------
// never-retrieved: `GET /api/environments/:environmentId/data/never-retrieved` (M13 T3)
// ---------------------------------------------------------------------------------------------

export const NEVER_RETRIEVED_LEVELS = ["documents", "chunks"] as const;
export type NeverRetrievedLevel = (typeof NEVER_RETRIEVED_LEVELS)[number];

/** Query of `GET .../data/never-retrieved`: `from` inclusive, `to` exclusive, keyset pagination. */
export const neverRetrievedQuerySchema = pageQuerySchema
  .extend({
    ...rangeFields,
    level: z.enum(NEVER_RETRIEVED_LEVELS).default("documents"),
  })
  .refine(...rangeIsOrdered);
export type NeverRetrievedQuery = z.infer<typeof neverRetrievedQuerySchema>;

/** The guard against a false 0: do the retrieved ids exist in the index? Null: nothing to measure. */
export interface MatchGuard {
  /** Distinct retrieved `item_ref`s in the range that are chunk ids of the index, over all of them. Null when nothing was retrieved. */
  matchRate: Ratio | null;
  /** S4 coverage of the environment: retrievals with ids, over retrievals. Null when it has no denominator. */
  s4Coverage: Ratio | null;
}

/** A document (`source_id` of the index C1) with live chunks nobody retrieved. */
export interface NeverDocumentRow {
  /** Null is the "unknown source" row: live chunks that declare no `source_id`. */
  sourceId: string | null;
  indexName: string;
  liveChunks: number;
  neverRetrievedChunks: number;
  /** Oldest "in the index since" of its chunks (first event seen). */
  inIndexSince: string;
}

export interface NeverChunkRow {
  chunkId: string;
  indexName: string;
  sourceId: string | null;
  version: string | null;
  inIndexSince: string;
}

export type NeverRetrievedItems =
  | { level: "documents"; items: NeverDocumentRow[]; nextCursor: string | null }
  | { level: "chunks"; items: NeverChunkRow[]; nextCursor: string | null };

export interface NeverRetrievedContent {
  guard: MatchGuard;
  /** Never retrieved live chunks over live chunks in the range. */
  total: Ratio;
  page: NeverRetrievedItems;
}

/** Response of `GET .../data/never-retrieved`. */
export interface NeverRetrieved {
  environmentId: string;
  range: AppliedRange;
  result: Figure<NeverRetrievedContent>;
}
