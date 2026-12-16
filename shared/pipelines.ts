/**
 * Contract of the pipeline runs: the list, and the detail of one run with its steps. A run is a
 * pipeline id the application declared on its spans. Nothing here carries content: names, ids,
 * counts and states.
 */
import { z } from "zod";
import { metricsQuerySchema } from "./metrics";
import { isoDateTime, pageOutput } from "./contract/conventions";
import { operationViewSchema } from "./call-operations";
import { isoOrEmpty, stepFactsSchema } from "./steps";
import { spanLinkSchema } from "./trace-read";

/** Largest page of runs. */
const MAX_RUN_PAGE_SIZE = 50;
/** Steps names a summary lists, and children a detail lists. */
export const RUN_STEP_NAMES_SHOWN = 3;
export const MAX_RUN_CHILDREN = 50;
export const MAX_STEP_CALLS = 50;
/** Steps one run detail lists; a longer run is cut (`stepsTruncated`). */
export const MAX_RUN_STEPS = 2000;
/** Items one item path lists; a longer closure is cut (`truncated`). */
export const MAX_PATH_ITEMS = 500;
/** Largest page of run items. */
const MAX_RUN_ITEMS_PAGE = 100;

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
      limit: z.number().int().min(1).max(MAX_RUN_PAGE_SIZE).default(20),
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
const pipelineRunGroupSchema = z.object({
  key: z.string(),
  label: z.string(),
  runs: z.number(),
  /** Runs of the group with a failed step no later attempt took over. */
  failedRuns: z.number(),
  /** Runs of the group with inputs that did not get through. */
  notThroughRuns: z.number(),
  /** ISO 8601 start of the newest run of the group. */
  lastStartedAt: isoOrEmpty,
});
export type PipelineRunGroup = z.infer<typeof pipelineRunGroupSchema>;

/** Answer of `GET .../pipelines?groupBy=...` with no `group`: the groups, newest first, at most `MAX_RUN_GROUPS`. */
export const pipelineGroupPageSchema = z.object({
  groups: z.array(pipelineRunGroupSchema),
  groupsTruncated: z.boolean(),
  instrumented: z.boolean(),
});
export type PipelineGroupPage = z.infer<typeof pipelineGroupPageSchema>;

/** Answer of `GET .../pipelines/facets`: the values of the environment the filter pickers offer, from its data. */
export const pipelineFacetsSchema = z.object({
  names: z.array(z.string()),
  workers: z.array(z.string()),
  steps: z.array(z.string()),
  artifactKinds: z.array(z.string()),
  /** Some list was cut at `MAX_FACET_VALUES`. */
  truncated: z.boolean(),
});
export type PipelineFacets = z.infer<typeof pipelineFacetsSchema>;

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

/** Most inputs a step lists as not through; the rest is in `notThroughCount`. */
export const MAX_STEP_NOT_THROUGH = 50;

/** An input of a failed step that no later attempt took: what it is, never its content. */
const notThroughInputSchema = z.object({
  kind: z.string(),
  ref: z.string(),
  versionLabel: z.string().nullable(),
  /** The version the step read, by the same key the lineage compares (the label, else the hash); `""` when none. */
  versionKey: z.string(),
});
export type NotThroughInput = z.infer<typeof notThroughInputSchema>;

/** A number of artifacts of one kind on one side of a step; `kind` is `""` for plain values. */
const artifactCountSchema = z.object({
  kind: z.string(),
  count: z.number(),
});
export type ArtifactCount = z.infer<typeof artifactCountSchema>;

const stepViewSchema = stepFactsSchema.extend({
  /** The received span of the step, for the trace explorer. */
  span: spanLinkSchema,
  /** `span_id` of the step this one runs in (same trace); null at the top. */
  parentSpanRef: z.string().nullable(),
  inputs: z.array(artifactCountSchema),
  outputs: z.array(artifactCountSchema),
  /** Inputs the step took and dropped by an explicit derivation. */
  discarded: z.number(),
  /** Turns of the agents that ran inside the step. */
  turns: z.array(
    z.object({
      ref: z.string(),
      seq: z.number().nullable(),
      agentName: z.string().nullable(),
    }),
  ),
  /** HTTP, database and MCP calls of the step that belong to no turn, oldest first, at most `MAX_STEP_CALLS`. */
  calls: z.array(operationViewSchema),
  callsTruncated: z.boolean(),
  /** Inputs that did not get through, at most `MAX_STEP_NOT_THROUGH`. */
  notThrough: z.array(notThroughInputSchema),
  notThroughCount: z.number(),
});
export type StepView = z.infer<typeof stepViewSchema>;

/** An error raised in a run outside any step (the exception event carries the run id). It fails the run; no later attempt takes it over. */
const pipelineRunErrorSchema = z.object({
  /** Class name of the exception, when the SDK sent it. */
  type: z.string().nullable(),
  /** The message, when the content policy kept it (it is not stored by default). */
  message: z.string().nullable(),
  /** The time of the event, as stored. */
  time: z.string().nullable(),
  /** The span that holds the event, for the trace explorer. */
  span: spanLinkSchema,
});
export type PipelineRunError = z.infer<typeof pipelineRunErrorSchema>;

export const pipelineRunDetailSchema = pipelineRunSummarySchema.extend({
  /** Errors raised in the run outside a step. */
  runErrors: z.array(pipelineRunErrorSchema),
  /** Runs whose parent is this one, at most `MAX_RUN_CHILDREN`. */
  children: z.array(pipelineRunSummarySchema),
  /** By start time, then span, at most `MAX_RUN_STEPS`. */
  steps: z.array(stepViewSchema),
  stepsTruncated: z.boolean(),
});
export type PipelineRunDetail = z.infer<typeof pipelineRunDetailSchema>;

/** The nodes of the step graph are the step names of the run; the id is the name. */
const runGraphNodeSchema = z.object({
  /** Stable key of the step name. */
  id: z.string(),
  name: z.string(),
  /** Node of the step this one runs in (the most common one over its executions); null at the top. */
  parent: z.string().nullable(),
  executions: z.number(),
  /** Executions that failed and no later attempt took over. */
  failed: z.number(),
  /** Executions that failed and a later attempt took over. */
  retried: z.number(),
  status: z.enum(["ok", "failed"]),
  /** Start of the first execution. */
  startedAt: isoOrEmpty,
  /** End of the last execution; null when none has an end. */
  endedAt: isoDateTime.nullable(),
  serviceName: z.string().nullable(),
});
export type RunGraphNode = z.infer<typeof runGraphNodeSchema>;

/**
 * `data`: an execution of `from` outputs an item that an execution of `to` takes as input; `items` counts the
 * distinct items that flow, by kind. `order`: the sibling nodes run one after the other and no data edge
 * links them; `items` is empty. A step does not get a data edge to itself.
 */
const runGraphEdgeSchema = z.object({
  /** Opaque: pass it back as `edge` to the items read. */
  id: z.string(),
  from: z.string(),
  to: z.string(),
  kind: z.enum(["data", "order"]),
  items: z.array(artifactCountSchema),
  /** A data edge with a node that holds other nodes (a container step, such as `ingest-page` around its steps) at one end: it can be drawn to the border of the box, or hidden. Always false for `order`. */
  container: z.boolean(),
});
export type RunGraphEdge = z.infer<typeof runGraphEdgeSchema>;

/** Answer of `GET .../pipelines/:runRef/graph`: one node per step name of the run, and how data flows between them. */
export const pipelineRunGraphSchema = z.object({
  nodes: z.array(runGraphNodeSchema),
  edges: z.array(runGraphEdgeSchema),
  /** The run has more than `MAX_RUN_STEPS` steps, or more than that many record writes: the graph and its records are partial. */
  truncated: z.boolean(),
});
export type PipelineRunGraph = z.infer<typeof pipelineRunGraphSchema>;

/** An item the run generated (a page, a section, a chunk, an embedding, a record...) and the nodes that output and take it. */
const runItemSchema = z.object({
  kind: z.string(),
  ref: z.string(),
  /** The version key the lineage compares (the label, else the hash); `""` when none. */
  versionKey: z.string(),
  versionLabel: z.string().nullable(),
  /** Visible name; never empty. */
  name: z.string(),
  /** Node ids of the steps that output it. */
  producedBy: z.array(z.string()),
  /** Node ids of the steps that take it as input. */
  consumedBy: z.array(z.string()),
});
export type RunItem = z.infer<typeof runItemSchema>;

/** Params of `GET .../pipelines/:runRef/items`. `edge` is an edge id of the graph, `step` a node id. */
export const runItemsQuerySchema = runParamsSchema.and(
  z.object({
    kind: filterText.optional(),
    edge: filterText.optional(),
    step: filterText.optional(),
    cursor: z.string().min(1).max(MAX_FILTER_TEXT).optional(),
    limit: z.number().int().min(1).max(MAX_RUN_ITEMS_PAGE).default(50),
  }),
);
export type RunItemsQuery = z.infer<typeof runItemsQuerySchema>;

/** Answer of `GET .../pipelines/:runRef/items`: a page of items by kind, ref and version, and the kinds of the whole run. */
export const runItemsPageSchema = pageOutput(runItemSchema).extend({
  /** Distinct items of the whole run by kind, whatever the filters and the page. */
  kinds: z.array(artifactCountSchema),
  /** The run has more than `MAX_RUN_STEPS` steps or record writes: the items and `kinds` are partial. */
  truncated: z.boolean(),
});
export type RunItemsPage = z.infer<typeof runItemsPageSchema>;

/** Params of `GET .../pipelines/:runRef/items/path`: the item by kind, ref and, optionally, version key. */
export const runItemPathQuerySchema = runParamsSchema.and(
  z.object({
    kind: z.string().max(MAX_FILTER_TEXT),
    ref: z.string().min(1).max(MAX_FILTER_TEXT),
    version: z.string().max(MAX_FILTER_TEXT).optional(),
  }),
);
export type RunItemPathQuery = z.infer<typeof runItemPathQuerySchema>;

/** Answer of `GET .../pipelines/:runRef/items/path`: the lineage of one item inside the run, both ways. */
export const runItemPathSchema = z.object({
  /** Node ids of the graph on the path. */
  nodes: z.array(z.string()),
  /** Edge ids of the graph on the path (data edges). */
  edges: z.array(z.string()),
  /** The item, the items it derives from and the items derived from it. */
  items: z.array(runItemSchema),
  /** The step executions on the path, by start. */
  executions: z.array(
    z.object({
      node: z.string(),
      traceId: z.string(),
      spanId: z.string(),
      span: spanLinkSchema,
    }),
  ),
  /** Where the path stops inside the run with nothing that takes the item: the node and the kind of the item. */
  ends: z.array(z.object({ node: z.string(), kind: z.string() })),
  /** The closure reached `MAX_PATH_ITEMS` and was cut, or the run is partial (more than `MAX_RUN_STEPS` steps or record writes). */
  truncated: z.boolean(),
});
export type RunItemPath = z.infer<typeof runItemPathSchema>;
