/**
 * Mockup (M13 T1): helpers of the design pages. The contract itself (`Figure`, the helpers, the
 * catalog) lives in `shared/data-views.ts`; it is re-exported here so the mockups keep their
 * imports. `unlocksOf` is proposal 13 and is not part of the shared contract yet.
 */
import type { SignalId } from "#shared/capabilities";
import { DATA_VIEW_CATALOG } from "#shared/data-views";
import { METRIC_CATALOG } from "#shared/metrics";
import { OMISSION_CATALOG } from "#shared/omissions";

export * from "#shared/data-views";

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
