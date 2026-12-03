import { healthQuerySchema, type HealthSummary } from "#shared/health";
import { environmentHealth } from "../../../analytics/health";

/**
 * Health of an environment, its landing view: the four tiles (stale context, missing retrieval,
 * never retrieved, failed tools), the secondary figures, at most 5 "Needs attention" rows and the
 * figures that are not measured, and the data side (what was received, the pipeline runs, the
 * artifacts, the freshness of the context), over `from` (inclusive) and `to` (exclusive). One snapshot.
 */
export default defineEventHandler((event): Promise<HealthSummary> =>
  readEnvironmentSlice(event, healthQuerySchema, environmentHealth),
);
