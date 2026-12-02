import { toolTargetsQuerySchema, type ToolTargetsPage } from "#shared/actions";
import { listToolTargets } from "../../../../../analytics/actions";

/**
 * The destinations (endpoints, tables, MCP resources) of one tool in a window, most calls first,
 * a page at a time from `offset`. `from` and `to` are required (at most 30 days). The per-tool
 * view embeds the first ones; this reads the rest.
 */
export default defineEventHandler((event): Promise<ToolTargetsPage> =>
  readEnvironmentSlice(event, toolTargetsQuerySchema, listToolTargets),
);
