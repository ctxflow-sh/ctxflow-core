import { sourcesQuerySchema, type SourceFreshness } from "#shared/data-views";
import { sourceFreshness } from "../../../../analytics/data-views";

/**
 * Freshness of the sources of an environment (S10, with S9 for the index side): per source the
 * last version, when it changed and whether the index has it; deleted sources that are still in
 * the index first. Paginated with a cursor.
 */
export default defineEventHandler((event): Promise<SourceFreshness> =>
  readEnvironmentSlice(event, sourcesQuerySchema, sourceFreshness),
);
