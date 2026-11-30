/**
 * Sample data of the R4 H9 mockup: a stale mark that shows the CURRENT version of the source.
 * `ItemLineage.published` is the source state at the retrieval time t and `ItemLineage.latest`
 * the state now; the real `ChunkList` renders both.
 */
import type { ContextItemView } from "#shared/agent-read";
import type { LatestSource } from "#shared/lineage";
import { LINEAGE_CHUNKS } from "@/design/lineage";

const HASH_V3 = "7be2a95d10c8f4a36e9d02b1c57f8a40";

/** What the source observer sees now, by chunk ref (the `latest` the API would return). */
const LATEST: Record<string, LatestSource | null> = {
  // Served v1, v2 was published at t, and v3 since: three states in the line.
  "kb/refunds-policy#c3": {
    version: "v3",
    versionFacts: null,
    hash: HASH_V3,
    observedAt: "2026-11-24T08:31:50.000Z",
    deleted: false,
    level: "N2",
  },
  // Served v1, v2 published before t and still the newest.
  "kb/refunds-policy#c4": {
    version: "v2",
    versionFacts: null,
    hash: "c41d7be0955a3f68d1e2a49c07b3f8e5",
    observedAt: "2026-11-22T09:12:03.000Z",
    deleted: false,
    level: "N2",
  },
  // Current at t, changed afterwards: informative, not stale.
  "kb/shipping-times#c1": {
    version: "v10",
    versionFacts: null,
    hash: "2f6a1c88d0e45b97a3c1e60f9d2b7a54",
    observedAt: "2026-11-23T14:02:19.000Z",
    deleted: false,
    level: "N2",
  },
  "kb/returns-window#c2": {
    version: "v7",
    versionFacts: null,
    hash: "19ce6a05d3f8b247e1c9a0d56b8f2e73",
    observedAt: "2026-11-22T09:46:44.000Z",
    deleted: false,
    level: "N2",
  },
  "kb/gift-cards#c1": {
    version: null,
    versionFacts: null,
    hash: null,
    observedAt: "2026-11-22T08:20:11.000Z",
    deleted: true,
    level: "N2",
  },
  "chunk-7f3a09": null,
  "kb/invoices-faq#c1": {
    version: "v3",
    versionFacts: null,
    hash: null,
    observedAt: "2026-11-22T07:55:30.000Z",
    deleted: false,
    level: "N1",
  },
};

/** The retrieval of the featured turn of the lineage mockup, with `latest` on every item. */
export const CHUNKS_WITH_LATEST: ContextItemView[] = LINEAGE_CHUNKS.map(
  (c) => ({
    ...c,
    lineage: { ...c.lineage, latest: LATEST[c.ref] ?? null },
  }),
);

/** The contract addition as text, shown in the page notes. */
export const CONTRACT_SNIPPET = `// shared/lineage.ts: new field on ItemLineage
export interface ItemLineage {
  // ...existing fields (published = source state AT t)...
  /** Source state NOW, from the newest source event; null = never observed. */
  latest: {
    version: string | null;   // null at N1 without versions, or deleted
    hash: string | null;      // null at N1, or deleted
    observedAt: string;       // ISO 8601, event time of that observation
    deleted: boolean;
    level: ObserverLevel;
  } | null;
}
// SQL: context_item_lineage adds a lateral join to the newest source_event
// of the same source (no 't' filter). Nothing else in C4 / C6 changes.`;
