import { indexHealthQuerySchema, type IndexHealth } from "#shared/data-views";
import { indexHealth } from "../../../../analytics/data-views";

/**
 * Health of the index of an environment (S9, with S10 for the lag): C1 coverage of the live
 * chunks, ID stability, changes per day and lag from the source, over `from` (inclusive) and `to`
 * (exclusive). A figure whose signal is missing is `unavailable`, never 0.
 */
export default defineEventHandler((event): Promise<IndexHealth> =>
  readEnvironmentSlice(event, indexHealthQuerySchema, indexHealth),
);
