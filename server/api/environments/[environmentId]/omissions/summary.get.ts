import { metricsQuerySchema } from "#shared/metrics";
import type { OmissionSummary } from "#shared/omissions";
import { omissionSummary } from "../../../../analytics/omissions";

/**
 * Count of omissions per kind in an environment, filtered by `from` (inclusive), `to` (exclusive)
 * and `agent`. A kind whose signals are missing is `unavailable` with the reason, never 0.
 */
export default defineEventHandler((event): Promise<OmissionSummary> =>
  readEnvironmentSlice(event, metricsQuerySchema, omissionSummary),
);
