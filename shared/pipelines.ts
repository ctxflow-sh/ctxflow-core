/**
 * Contract of the pipeline runs: the list, and the detail of one run with its steps. A run is a
 * pipeline id the application declared on its spans. Nothing here carries content: names, ids,
 * counts and states.
 */
import { z } from "zod";
import { metricsQuerySchema } from "./metrics";
import type { Page } from "./agent-read";
import type { OperationView } from "./call-operations";
import type { StepNode } from "./provenance";
import type { SpanLink } from "./trace-read";

/** Largest page of runs. */
const MAX_RUN_PAGE_SIZE = 50;
/** Steps names a summary lists, and children a detail lists. */
export const RUN_STEP_NAMES_SHOWN = 3;
export const MAX_RUN_CHILDREN = 50;
export const MAX_STEP_CALLS = 50;
/** Steps one run detail lists; a longer run is cut (`stepsTruncated`). */
export const MAX_RUN_STEPS = 2000;

/** Params of `GET .../pipelines/:runRef`. */
export const runParamsSchema = z.object({
  environmentId: z.string().min(1),
  runRef: z.string().min(1).max(256),
});

/** Largest text of a filter value (a name, a worker, a step name, an artifact id). */
const MAX_FILTER_TEXT = 400;
/** Most groups a grouped list returns, and most values a facet lists. */
export const MAX_RUN_GROUPS = 100;
export const MAX_FACET_VALUES = 300;

/** What the list groups by. A run can fall in several `worker` groups (and in two `status` groups), in one group of the others. */
export const PIPELINE_GROUP_BYS = ["name", "worker", "status", "day"] as const;
export type PipelineGroupBy = (typeof PIPELINE_GROUP_BYS)[number];

/**
 * True for an IANA time zone name the runtime knows (`Europe/Madrid`, `UTC`). A UTC offset such as
 * `+01:00` is refused: the server reads zones with `Intl` only, and an offset is not a zone name.
 */
function isTimeZone(name: string): boolean {
  if (/^[+-]/.test(name)) return false;
  try {
    new Intl.DateTimeFormat("en", { timeZone: name });
    return true;
  } catch {
    return false;
  }
}

const filterText = z.string().trim().min(1).max(MAX_FILTER_TEXT);

/**
 * Query of `GET .../pipelines`: the time range of the other lists (by the start of the run), a status and a
 * page, and the filters, all combinable. `q` is text on the pipeline name and the run ref; `name` is the
 * exact pipeline name; `worker` is the `service.name` of any step of the run; `step` a step name the run
 * contains; `artifactKind` with `artifactRef` an artifact the run touched as input or output.
 * `tz` is the viewer's IANA zone: the `day` groups are the days of that zone (UTC when absent).
 * `groupBy` alone returns the groups (`PipelineGroupPage`); with `group` (a group `key`) it returns the runs of that group.
 */
export const pipelinesQuerySchema = metricsQuerySchema
  .and(
    z.object({
      status: z.enum(["failed", "ok"]).optional(),
      q: filterText.optional(),
      name: filterText.optional(),
      worker: filterText.optional(),
      step: filterText.optional(),
      artifactKind: filterText.optional(),
      artifactRef: filterText.optional(),
      groupBy: z.enum(PIPELINE_GROUP_BYS).optional(),
      group: z.string().max(MAX_FILTER_TEXT).optional(),
      tz: z.string().max(64).refine(isTimeZone, "Unknown time zone").optional(),
      cursor: z.string().min(1).max(400).optional(),
      limit: z.coerce.number().int().min(1).max(MAX_RUN_PAGE_SIZE).default(20),
    }),
  )
  .refine(
    (q) => (q.artifactKind === undefined) === (q.artifactRef === undefined),
    {
      message: "artifactKind and artifactRef go together",
    },
  )
  .refine((q) => q.group === undefined || q.groupBy !== undefined, {
    message: "group needs groupBy",
  });
export type PipelinesQuery = z.infer<typeof pipelinesQuerySchema>;

/**
 * One group of the grouped list. For `day` the key is the day `YYYY-MM-DD` in the viewer's zone (`tz`, UTC when absent); `""` is no name / no worker.
 * The `status` keys are `failed` or `ok` by the status of the run, and `notThrough` for the runs with inputs
 * that did not get through (so a run can be in two).
 */
export interface PipelineRunGroup {
  key: string;
  label: string;
  runs: number;
  /** Runs of the group with a failed step no later attempt took over. */
  failedRuns: number;
  /** Runs of the group with inputs that did not get through. */
  notThroughRuns: number;
  /** ISO 8601 start of the newest run of the group. */
  lastStartedAt: string;
}

/** Answer of `GET .../pipelines?groupBy=...` with no `group`: the groups, newest first, at most `MAX_RUN_GROUPS`. */
export interface PipelineGroupPage {
  groups: PipelineRunGroup[];
  groupsTruncated: boolean;
  instrumented: boolean;
}

/** Answer of `GET .../pipelines/facets`: the values of the environment the filter pickers offer, from its data. */
export interface PipelineFacets {
  names: string[];
  workers: string[];
  steps: string[];
  artifactKinds: string[];
  /** Some list was cut at `MAX_FACET_VALUES`. */
  truncated: boolean;
}

export interface PipelineRunSummary {
  /** Ref for the URL: the pipeline id the application declared (`ctxflow.pipeline.id`). */
  ref: string;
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
  /** `failed` while a failed step or lineage span (`ingest.*`, `data.write`) has no later attempt that took over. */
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
  /** The version the step read, by the same key the lineage compares (the label, else the hash); `""` when none. */
  versionKey: string;
}

/** A number of artifacts of one kind on one side of a step; `kind` is `""` for plain values. */
export interface ArtifactCount {
  kind: string;
  count: number;
}

export interface StepView extends Omit<StepNode, "id" | "type" | "depth"> {
  /** The received span of the step, for the trace explorer. */
  span: SpanLink;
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

/** An error raised in a run outside any step (the exception event carries the run id). It fails the run; no later attempt takes it over. */
export interface PipelineRunError {
  /** Class name of the exception, when the SDK sent it. */
  type: string | null;
  /** The message, when the content policy kept it (it is not stored by default). */
  message: string | null;
  /** The time of the event, as stored. */
  time: string | null;
  /** The span that holds the event, for the trace explorer. */
  span: SpanLink;
}

export interface PipelineRunDetail extends PipelineRunSummary {
  /** Errors raised in the run outside a step. */
  runErrors: PipelineRunError[];
  /** Runs whose parent is this one, at most `MAX_RUN_CHILDREN`. */
  children: PipelineRunSummary[];
  /** By start time, then span, at most `MAX_RUN_STEPS`. */
  steps: StepView[];
  stepsTruncated: boolean;
}
