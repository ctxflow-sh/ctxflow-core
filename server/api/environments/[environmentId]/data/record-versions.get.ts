import {
  recordVersionsQuerySchema,
  type RecordVersionsPage,
} from "#shared/data-views";
import { recordVersions } from "../../../../analytics/data-views";

/**
 * The records of a window one by one: latest read, latest written version, writer and time.
 * `from` and `to` are required (at most 30 days apart); `source` keeps one data source. Ids and
 * versions only, never the content of a row.
 */
export default defineEventHandler((event): Promise<RecordVersionsPage> =>
  readEnvironmentSlice(event, recordVersionsQuerySchema, recordVersions),
);
