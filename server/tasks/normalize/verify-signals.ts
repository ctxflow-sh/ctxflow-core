import { verifySignals } from "../../normalize";

/**
 * Manual task: compares the stored S1-S6 rows of one environment with a full recomputation from
 * its canonical rows. Payload: `tenantId`, `projectId` and `environmentId` (all required).
 */
export default defineTask({
  meta: {
    description: "Check the incremental S1-S6 signals against a full recompute",
  },
  async run({ payload }) {
    const { tenantId, projectId, environmentId } = payload;
    if (
      typeof tenantId !== "string" ||
      typeof projectId !== "string" ||
      typeof environmentId !== "string"
    ) {
      throw new Error(
        "normalize:verify-signals needs tenantId, projectId, environmentId",
      );
    }
    const diffs = await verifySignals({ tenantId, projectId, environmentId });
    return { result: { equal: diffs.length === 0, diffs } };
  },
});
