import { dataViewQuerySchema, type Delivered } from "#shared/data-views";
import { readDelivered } from "../../../../analytics/delivered";

/**
 * Chunks given to the model in the range: total, per turn, the distribution of turns by chunks
 * delivered and the documents delivered most. Without S4 the figure is `unavailable` with the
 * reason and what unlocks it. Ids and counts only, never content.
 */
export default defineEventHandler((event): Promise<Delivered> =>
  readEnvironmentSlice(event, dataViewQuerySchema, readDelivered),
);
