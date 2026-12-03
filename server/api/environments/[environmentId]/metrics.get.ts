import { metricsQuerySchema, type EnvironmentMetrics } from "#shared/metrics";
import { environmentMetrics } from "../../../analytics/metrics";

/**
 * M3, M4, M5 and C6 of an environment as numerator and denominator, filtered by `from` (inclusive),
 * `to` (exclusive) and `agent`. A metric whose signals are missing is `unavailable` with the reason.
 */
export default defineEventHandler((event): Promise<EnvironmentMetrics> =>
  readEnvironmentSlice(event, metricsQuerySchema, (tx, chain, query) =>
    environmentMetrics(tx, chain, query),
  ),
);
