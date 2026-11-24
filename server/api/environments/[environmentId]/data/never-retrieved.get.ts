import {
  neverRetrievedQuerySchema,
  type NeverRetrieved,
} from "#shared/data-views";
import { readNeverRetrieved } from "../../../../analytics/data-views-retrieval";

/**
 * Live chunks of the index that no agent retrieved in the range, by document or by chunk
 * (`level`), keyset-paged. Without S4 or S9, with no live chunk, or when the retrieved ids do not
 * match the chunk ids of the index, the figure is `unavailable` with the reason and what unlocks
 * it. Ids, versions and counts only.
 */
export default defineEventHandler((event): Promise<NeverRetrieved> =>
  readEnvironmentSlice(event, neverRetrievedQuerySchema, readNeverRetrieved),
);
