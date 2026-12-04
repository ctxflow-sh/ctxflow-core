import { runParamsSchema, type PipelineRunDetail } from "#shared/pipelines";
import { readRun } from "../../../../analytics/pipelines";

/** One pipeline run with its child runs and its steps (names, status, counts, turns and calls). 404 when it does not exist. */
export default defineEventHandler(async (event): Promise<PipelineRunDetail> => {
  const ctx = await requirePermission(event, { environment: ["read"] });
  const { environmentId, runRef } = await getValidatedRouterParams(
    event,
    runParamsSchema.parse,
  );
  const run = await withEnvironment(
    ctx,
    environmentId,
    (tx, chain) => readRun(tx, chain, runRef),
    { snapshot: true },
  );
  if (run === null) {
    throw createError({ statusCode: 404, statusMessage: "Run not found" });
  }
  return run;
});
