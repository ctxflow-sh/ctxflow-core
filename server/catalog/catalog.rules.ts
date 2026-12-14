import { encodeCountCursor } from "../utils/page";

/** The counters of a catalog row as the wire carries them (`CatalogCounts`). */
export function toCounts(r: {
  retrieved: number;
  turns: number;
  last_retrieved_at: Date;
  versions: string[];
  versions_count: number;
}) {
  return {
    retrieved: r.retrieved,
    turns: r.turns,
    lastRetrievedAt: r.last_retrieved_at.toISOString(),
    versions: r.versions,
    versionsCount: r.versions_count,
  };
}

/** Cuts the extra row fetched to know whether there is a next page, and builds the cursor. */
export function catalogPage<
  T extends { retrieved: number; key_hash: string; as_of: number },
>(
  rows: T[],
  limit: number,
  after: { asOf: number } | null,
): { page: T[]; nextCursor: string | null } {
  const page = rows.slice(0, limit);
  const last = page.at(-1);
  return {
    page,
    nextCursor:
      rows.length > limit && last
        ? encodeCountCursor(
            last.retrieved,
            last.key_hash,
            after?.asOf ?? last.as_of,
          )
        : null,
  };
}
