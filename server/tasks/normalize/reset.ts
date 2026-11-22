import { resetNormalization } from "../../normalize";

/**
 * Manual task: deletes the derived rows of one environment and zeroes its cursor, so the sweep
 * rebuilds it from the ledger. Payload: `tenantId`, `projectId` and `environmentId` (all
 * required), e.g. `nitro task run normalize:reset --payload '{"tenantId":"..."}'`.
 */
export default defineTask({
  meta: {
    description: "Reset the normalized entities of one environment (recompute)",
  },
  async run({ payload }) {
    const { tenantId, projectId, environmentId } = payload;
    if (
      typeof tenantId !== "string" ||
      typeof projectId !== "string" ||
      typeof environmentId !== "string"
    ) {
      throw new Error(
        "normalize:reset needs tenantId, projectId, environmentId",
      );
    }
    await resetNormalization({ tenantId, projectId, environmentId });
    return { result: { reset: `${tenantId}/${projectId}/${environmentId}` } };
  },
});
