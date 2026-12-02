import { recordsQuerySchema, type RecordsRead } from "#shared/data-views";
import { recordsRead } from "../../../../analytics/data-views";

/**
 * The records the tools of an environment read in the range, by declared data source
 * (`ctxflow.data.source`) with the distinct records of each and the ones written. The range is
 * at most the 30 days before its end (S7): an open one is bounded. Paginated with a cursor. Ids and
 * counts only, never the content of a row.
 */
export default defineEventHandler((event): Promise<RecordsRead> =>
  readEnvironmentSlice(event, recordsQuerySchema, recordsRead),
);
