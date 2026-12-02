import { appCallsQuerySchema, type AppCallsPage } from "#shared/data-views";
import { listAppCalls } from "../../../../analytics/app-calls";

/**
 * App calls: the HTTP, database and MCP calls of traces with no turn, grouped by service,
 * protocol, host and route template with counts, median and p95. `from` and `to` are required
 * (at most 30 days apart). Never content: no query, SQL, arguments or results.
 */
export default defineEventHandler((event): Promise<AppCallsPage> =>
  readEnvironmentSlice(event, appCallsQuerySchema, listAppCalls),
);
