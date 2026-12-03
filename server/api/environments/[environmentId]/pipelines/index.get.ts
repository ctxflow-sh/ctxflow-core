import {
  pipelinesQuerySchema,
  type PipelineGroupPage,
  type PipelineRunPage,
} from "#shared/pipelines";
import { readRuns } from "../../../../analytics/pipelines";

/**
 * Pipeline runs of an environment, newest first (keyset on start time and ref): the ones the
 * application declared and the steps of a trace with none (`kind = trace`). `from` and `to` bound the
 * start of the run; `status`, `q`, `name`, `worker`, `step` and the artifact filter narrow it. With
 * `groupBy` it returns the groups, and with a `group` as well the runs of that group. `instrumented`
 * is false when the environment has no step at all.
 */
export default defineEventHandler(
  (event): Promise<PipelineRunPage | PipelineGroupPage> =>
    readEnvironmentSlice(event, pipelinesQuerySchema, readRuns),
);
