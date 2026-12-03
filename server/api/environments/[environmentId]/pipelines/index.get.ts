import { pipelinesQuerySchema, type PipelineRunPage } from "#shared/pipelines";
import { listRuns } from "../../../../analytics/pipelines";

/**
 * Pipeline runs of an environment, newest first (keyset on start time and ref): the ones the
 * application declared and the steps of a trace with none (`kind = trace`). `from` and `to` bound the
 * start of the run; `status` filters. `instrumented` is false when the environment has no step at all.
 */
export default defineEventHandler((event): Promise<PipelineRunPage> =>
  readEnvironmentSlice(event, pipelinesQuerySchema, listRuns),
);
