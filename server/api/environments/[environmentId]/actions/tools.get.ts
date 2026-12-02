import { toolStatsQuerySchema, type ToolStatsPage } from "#shared/actions";
import { listToolStats } from "../../../../analytics/actions";

/**
 * Per tool in a window (`from` and `to` required, at most 30 days): calls with reads, writes and
 * `unknown`, failures, median and p95 duration, and the endpoints and tables its operations
 * reached. `agent` keeps one agent.
 */
export default defineEventHandler((event): Promise<ToolStatsPage> =>
  readEnvironmentSlice(event, toolStatsQuerySchema, listToolStats),
);
