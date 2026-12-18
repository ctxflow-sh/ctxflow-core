/**
 * Shapes of the pipeline runs: the list, and the detail of one run with its steps. A run is a
 * pipeline id the application declared on its spans. Nothing here carries content: names, ids,
 * counts and states.
 */
import { z } from "zod";

import { isoDateTime, pageOutput } from "./conventions";

import { isoOrEmpty } from "./steps";

/** What the list groups by. A run can fall in several `worker` groups (and in two `status` groups), in one group of the others. */
export const PIPELINE_GROUP_BYS = ["name", "worker", "status", "day"] as const;
export type PipelineGroupBy = (typeof PIPELINE_GROUP_BYS)[number];

const pipelineRunSummarySchema = z.object({
  /** Ref for the URL: the pipeline id the application declared (`ctxflow.pipeline.id`). */
  ref: z.string(),
  /** Name the application declared; null when none (the view composes one from `stepNames`). */
  name: z.string().nullable(),
  /** The run that started this one, when it is in the environment. */
  parentRef: z.string().nullable(),
  parentName: z.string().nullable(),
  /** ISO 8601; `""` when the run has no start time. */
  startedAt: isoOrEmpty,
  endedAt: isoDateTime.nullable(),
  /** Some step has no end. */
  open: z.boolean(),
  /** `failed` while a failed step or lineage span (`ingest.*`, `data.write`) has no later attempt that took over. */
  status: z.enum(["ok", "failed"]),
  stepCount: z.number(),
  failedSteps: z.number(),
  /** Failed steps (and lineage spans) a later attempt took over: counted apart from `failedSteps`. */
  retriedSteps: z.number(),
  traceCount: z.number(),
  /** Distinct step names by start, at most `RUN_STEP_NAMES_SHOWN`, and how many there are. */
  stepNames: z.array(z.string()),
  stepNameCount: z.number(),
  /** Inputs of its failed steps that did not get through: distinct, no retry took them. */
  notThrough: z.number(),
});
export type PipelineRunSummary = z.infer<typeof pipelineRunSummarySchema>;

export const pipelineRunPageSchema = pageOutput(
  pipelineRunSummarySchema,
).extend({
  /** The environment has at least one step: false says the pipelines are not instrumented. */
  instrumented: z.boolean(),
});
export type PipelineRunPage = z.infer<typeof pipelineRunPageSchema>;
