import { environmentParamsSchema } from "#shared/agent-read";
import type { PipelineFacets } from "#shared/pipelines";
import { pipelineFacets } from "../../../../analytics/pipelines";

/** The pipeline names, workers, step names and artifact kinds of the environment, for the filter pickers. */
export default defineEventHandler(async (event): Promise<PipelineFacets> => {
  const ctx = await requirePermission(event, { environment: ["read"] });
  const { environmentId } = await getValidatedRouterParams(
    event,
    environmentParamsSchema.parse,
  );
  return withEnvironment(ctx, environmentId, pipelineFacets, {
    snapshot: true,
  });
});
