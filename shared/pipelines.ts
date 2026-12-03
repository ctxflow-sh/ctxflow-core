/**
 * Contract of the pipeline runs (7-3): the list, and the detail of one run with its steps. A run is a
 * `pipeline` the application declared (`declared`) or the steps of a trace that declared none (`trace`).
 * Nothing here carries content: names, ids, counts and states.
 */
import { z } from "zod";
import { metricsQuerySchema } from "./metrics";
import type { Page } from "./agent-read";
import type { OperationView } from "./call-operations";
import type { StepNode } from "./provenance";

/** Largest page of runs. */
const MAX_RUN_PAGE_SIZE = 50;
/** Steps names a summary lists, and children and calls a detail lists. */
export const RUN_STEP_NAMES_SHOWN = 3;
export const MAX_RUN_CHILDREN = 50;
export const MAX_STEP_CALLS = 50;
/** Steps one run detail lists; a longer run is cut (`stepsTruncated`). */
export const MAX_RUN_STEPS = 2000;

/** Params of `GET .../pipelines/:runRef`. */
export const runParamsSchema = z.object({
  environmentId: z.string().min(1),
  runRef: z.string().min(1).max(200),
});

/** Query of `GET .../pipelines`: the time range of the other lists (by the start of the run), a status and a page. */
export const pipelinesQuerySchema = metricsQuerySchema.and(
  z.object({
    status: z.enum(["failed", "ok"]).optional(),
    cursor: z.string().min(1).max(400).optional(),
    limit: z.coerce.number().int().min(1).max(MAX_RUN_PAGE_SIZE).default(20),
  }),
);
export type PipelinesQuery = z.infer<typeof pipelinesQuerySchema>;

export interface PipelineRunSummary {
  /** Ref for the URL: a stable id of the pipeline, or the trace id for a run of a trace. */
  ref: string;
  kind: "declared" | "trace";
  /** Name the application declared; null when none (the view composes one from `stepNames`). */
  name: string | null;
  /** The run that started this one, when it is in the environment. */
  parentRef: string | null;
  parentName: string | null;
  /** ISO 8601. */
  startedAt: string;
  endedAt: string | null;
  /** Some step has no end. */
  open: boolean;
  /** `failed` while a failed step has no later attempt that took over. */
  status: "ok" | "failed";
  stepCount: number;
  failedSteps: number;
  traceCount: number;
  /** Distinct step names by start, at most `RUN_STEP_NAMES_SHOWN`, and how many there are. */
  stepNames: string[];
  stepNameCount: number;
  /** Inputs of its failed steps that did not get through (7-4): distinct, no retry took them. */
  notThrough: number;
}

export type PipelineRunPage = Page<PipelineRunSummary> & {
  /** The environment has at least one step: false says the pipelines are not instrumented (P8). */
  instrumented: boolean;
};

/** Most inputs a step lists as not through; the rest is in `notThroughCount`. */
export const MAX_STEP_NOT_THROUGH = 50;

/** An input of a failed step that no later attempt took: what it is, never its content. */
export interface NotThroughInput {
  kind: string;
  ref: string;
  versionLabel: string | null;
}

/** A number of artifacts of one kind on one side of a step; `kind` is `""` for plain values. */
export interface ArtifactCount {
  kind: string;
  count: number;
}

export interface StepView extends Omit<StepNode, "id" | "type" | "depth"> {
  /** `span_id` of the step this one runs in (same trace); null at the top. */
  parentSpanRef: string | null;
  inputs: ArtifactCount[];
  outputs: ArtifactCount[];
  /** Inputs the step took and dropped by an explicit derivation. */
  discarded: number;
  /** Turns of the agents that ran inside the step. */
  turns: { ref: string; seq: number | null; agentName: string | null }[];
  /** HTTP, database and MCP calls of the step that belong to no turn, oldest first, at most `MAX_STEP_CALLS`. */
  calls: OperationView[];
  callsTruncated: boolean;
  /** Inputs that did not get through, at most `MAX_STEP_NOT_THROUGH` (7-4). */
  notThrough: NotThroughInput[];
  notThroughCount: number;
}

export interface PipelineRunDetail extends PipelineRunSummary {
  /** Runs whose parent is this one, at most `MAX_RUN_CHILDREN`. */
  children: PipelineRunSummary[];
  /** By start time, then span, at most `MAX_RUN_STEPS`. */
  steps: StepView[];
  stepsTruncated: boolean;
}
