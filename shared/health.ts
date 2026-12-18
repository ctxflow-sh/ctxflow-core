/**
 * Health of an environment (UX pass, phase 3, B1): the landing view. Four primary tiles, a row of
 * secondary figures, at most 5 "Needs attention" rows and the figures that are not measured. The
 * contract of `GET /api/environments/:environmentId/health`, one definition for server and app.
 */
import { z } from "zod";
import { agentRefSchema } from "./agent-read";
import { SIGNALS } from "./capabilities";
import { API_KEY_REJECTION_REASONS } from "./tenancy";
import { figureSchema, lagStatsSchema, ratioSchema } from "./data-views";
import { RANGE_ORDER_ISSUE, rangeFields, rangeOrdered } from "./metrics";

/** The four primary tiles, in display order. */
export const HEALTH_TILES = [
  "stale",
  "missing-retrieval",
  "never-retrieved",
  "failed-tools",
] as const;
export type HealthTileId = (typeof HEALTH_TILES)[number];

/** Every figure of Health that can be "not measured": the tiles and three secondary figures. */
const healthFigureIdSchema = z.enum([
  ...HEALTH_TILES,
  "failed-retrievals",
  "context-delivered",
  "index-lag",
]);
export type HealthFigureId = z.infer<typeof healthFigureIdSchema>;

/** People-facing name of each figure: 2-3 plain words, never a code. */
export const HEALTH_FIGURE_LABEL: Record<HealthFigureId, string> = {
  stale: "Stale context",
  "missing-retrieval": "Missing retrieval",
  "never-retrieved": "Never retrieved",
  "failed-tools": "Failed tools",
  "failed-retrievals": "Failed retrieval calls",
  "context-delivered": "Items per turn",
  "index-lag": "Index lag",
};

/** Rows of "Needs attention" the response carries; the rest is counted in `moreAttention`. */
export const MAX_ATTENTION = 5;

/** Days of the turns sparkline. */
export const TURNS_SPARK_DAYS = 7;

/** Query of `GET /api/environments/:environmentId/health`: `from` inclusive, `to` exclusive. */
export const healthQuerySchema = z
  .object(rangeFields)
  .refine(rangeOrdered, RANGE_ORDER_ISSUE);
export type HealthQuery = z.infer<typeof healthQuerySchema>;

/** Most days of the per-day series of the data figures: the series covers the range, its last days when longer (or with no start). */
export const KPI_SPARK_DAYS = 90;

/** Pipelines listed by "last run per pipeline"; the rest is counted in `more`. */
export const MAX_LAST_RUNS = 5;

/** Spans the ledger received in the range per UTC day; a trace counts once, on the day of its first span in the range. */
const ingestReceivedSchema = z.object({
  spans: z.number().int(),
  traces: z.number().int(),
  byDay: z.array(
    z.object({
      day: z.string(),
      spans: z.number().int(),
      traces: z.number().int(),
    }),
  ),
});
export type IngestReceived = z.infer<typeof ingestReceivedSchema>;

/** The last 401 of a key (the only one kept: there is no count). */
const keyLastRejectionSchema = z.object({
  keyId: z.string(),
  keyName: z.string(),
  /** ISO 8601. */
  at: z.string(),
  reason: z.enum(API_KEY_REJECTION_REASONS),
});
export type KeyLastRejection = z.infer<typeof keyLastRejectionSchema>;

/** The newest run of a pipeline name. */
const pipelineLastRunSchema = z.object({
  /** Pipeline name; null for a run with none. */
  name: z.string().nullable(),
  runRef: z.string(),
  /** Distinct step names of the run by first start (at most `RUN_STEP_NAMES_SHOWN`); what names a run with no `name`. */
  stepNames: z.array(z.string()),
  /** How many distinct step names the run has, also the ones `stepNames` leaves out. */
  stepNameCount: z.number().int(),
  /** ISO 8601. */
  startedAt: z.string(),
  /** `failed` before `open` before `ok`, as the run page shows it. */
  status: z.enum(["ok", "failed", "open"]),
});
export type PipelineLastRun = z.infer<typeof pipelineLastRunSchema>;

/** Runs started in the range, in total and per UTC day. */
const pipelineRunCountsSchema = z.object({
  total: z.number().int(),
  byDay: z.array(z.object({ day: z.string(), runs: z.number().int() })),
});
export type PipelineRunCounts = z.infer<typeof pipelineRunCountsSchema>;

/** Run duration (first step start to last step end) of the closed runs of the range. */
const runDurationSchema = z.object({
  p50Ms: z.number(),
  p95Ms: z.number(),
  /** Closed runs the percentiles are over. */
  runs: z.number().int(),
});
export type RunDuration = z.infer<typeof runDurationSchema>;

/** New artifacts and new versions of one `kind` (`""` is a plain value). */
const artifactKindCountSchema = z.object({
  kind: z.string(),
  artifacts: z.number().int(),
  versions: z.number().int(),
});

/** Artifacts and versions first seen in the range: totals per kind and per UTC day. */
const artifactsCreatedSchema = z.object({
  byKind: z.array(artifactKindCountSchema),
  byDay: z.array(
    z.object({
      day: z.string(),
      artifacts: z.number().int(),
      versions: z.number().int(),
    }),
  ),
});
export type ArtifactsCreated = z.infer<typeof artifactsCreatedSchema>;

/** Chunk writes (insert, update) and deletes the index events recorded in the range. */
const chunkWritesSchema = z.object({
  written: z.number().int(),
  deleted: z.number().int(),
});
export type ChunkWrites = z.infer<typeof chunkWritesSchema>;

/** Turns that received an item whose version was already replaced when it was read, per UTC day. */
const freshnessTrendSchema = z.object({
  /** Turns with at least one item of known state, and those with a stale one among them. */
  turns: ratioSchema,
  byDay: z.array(
    z.object({
      day: z.string(),
      known: z.number().int(),
      stale: z.number().int(),
    }),
  ),
});
export type FreshnessTrend = z.infer<typeof freshnessTrendSchema>;

/** The figures of the data side. A figure with no signal is `unavailable` with the reason, never 0. */
const healthDataSchema = z.object({
  ingest: z.object({
    received: figureSchema(ingestReceivedSchema),
    /** Newest event per side (ISO 8601); null before the first. */
    lastReceived: z.object({
      agent: z.string().nullable(),
      ingestion: z.string().nullable(),
    }),
    /** Last rejection of each key that has one; unavailable without `apiKey:read`. */
    rejections: figureSchema(z.array(keyLastRejectionSchema)),
  }),
  pipelines: z.object({
    runs: figureSchema(pipelineRunCountsSchema),
    /** Runs with a failed step no later attempt took over, over the runs of the range. */
    failedRuns: figureSchema(ratioSchema),
    /** Distinct inputs of failed steps that did not get through, in the runs of the range. */
    notThrough: figureSchema(z.number()),
    duration: figureSchema(runDurationSchema),
    /** The newest run of each pipeline name (all time), newest first, at most {@link MAX_LAST_RUNS}. */
    lastRuns: figureSchema(
      z.object({
        runs: z.array(pipelineLastRunSchema),
        more: z.number().int(),
      }),
    ),
  }),
  artifacts: z.object({
    created: figureSchema(artifactsCreatedSchema),
    /** Documents that got a version after their first one in the range. */
    documentsUpdated: figureSchema(z.number()),
    chunks: figureSchema(chunkWritesSchema),
  }),
  freshness: figureSchema(freshnessTrendSchema),
});
export type HealthData = z.infer<typeof healthDataSchema>;

/** The headline of the delivered context: items over turns. */
const deliveredSummarySchema = z.object({
  chunks: z.number().int(),
  turns: z.number().int(),
  /** Items over turns (the field is `chunks` for compatibility: it counts chunks and records). */
  perTurn: z.number(),
});
export type DeliveredSummary = z.infer<typeof deliveredSummarySchema>;

/** One "Needs attention" row. The server ranks them (red first, then by count). */
const attentionItemSchema = z.discriminatedUnion("kind", [
  z.object({
    kind: z.literal("failed_tool"),
    tool: z.string(),
    calls: z.number().int(),
    /** The newest turn with a failed call of the tool (the row opens it by `turnRef`). */
    turnRef: z.string(),
  }),
  z.object({
    kind: z.literal("stale_document"),
    /** The declared `source_id` of the document (the `?document=` filter of Conversations). */
    documentRef: z.string(),
    /** Title the instrumentation declared for the document; null when none. */
    sourceTitle: z.string().nullable(),
    /** True when the source was deleted, false when it changed after the version served. */
    deleted: z.boolean(),
    turns: z.number().int(),
  }),
  z.object({
    kind: z.literal("no_retrieval"),
    agent: agentRefSchema,
    turns: z.number().int(),
  }),
  z.object({
    kind: z.literal("deleted_still_indexed"),
    documentRef: z.string(),
    sourceTitle: z.string().nullable(),
    chunks: z.number().int(),
  }),
  z.object({
    kind: z.literal("stopped_signal"),
    signal: z.enum(SIGNALS),
    name: z.string(),
    daysAgo: z.number().int(),
  }),
]);
export type AttentionItem = z.infer<typeof attentionItemSchema>;

/**
 * A figure Health cannot measure, and the signal that would unlock it. Only signals this version
 * collects: the others stay on Data received.
 */
const notMeasuredSchema = z.object({
  figure: healthFigureIdSchema,
  /** People-facing name of the figure ("Stale context"). */
  label: z.string(),
  signal: z.enum(SIGNALS),
  docsPath: z.string().nullable(),
});
export type NotMeasured = z.infer<typeof notMeasuredSchema>;

/** Response of `GET /api/environments/:environmentId/health`. */
export const healthSummarySchema = z.object({
  environmentId: z.string(),
  /** The range applied (ISO 8601): `from` inclusive, `to` exclusive. */
  range: z.object({ from: z.string(), to: z.string() }),
  /** Turns in the range. */
  turns: z.number().int(),
  /** ISO 8601: the newest turn of the environment, of all time (an empty range says when data last came). */
  lastTurnAt: z.string().nullable(),
  /**
   * Each tile as numerator over denominator. `unavailable` when a signal it needs is missing
   * (`unlockedBy` set) or there is nothing to count in the range (`unlockedBy` null).
   */
  tiles: z.record(z.enum(HEALTH_TILES), figureSchema(ratioSchema)),
  /** Turns per UTC day, oldest first: the days up to the range end, or to the newest turn. */
  turnsByDay: z.array(z.object({ day: z.string(), turns: z.number().int() })),
  /**
   * Failed retrieval calls (generic retrieval, rerank) over those calls: not tool calls, so they are
   * not in the `failed-tools` tile. A native retrieval tool is a tool call and is counted there.
   */
  failedRetrievals: figureSchema(ratioSchema),
  /** Items (chunks and records) given to the model per turn (the delivered-context view). */
  contextDelivered: figureSchema(deliveredSummarySchema),
  /** Source to index lag (median and p95 seconds), from the index health view. */
  indexLag: figureSchema(
    lagStatsSchema.pick({ medianSeconds: true, p95Seconds: true }),
  ),
  /** Signals `active` over the signals this version collects. */
  dataReceived: z.object({
    active: z.number().int(),
    collected: z.number().int(),
  }),
  /** At most {@link MAX_ATTENTION} rows. */
  attention: z.array(attentionItemSchema),
  /** Rows the cap left out. */
  moreAttention: z.number().int(),
  notMeasured: z.array(notMeasuredSchema),
  /** The data side: ingestion, pipelines, artifacts and freshness of the context. */
  data: healthDataSchema,
});
export type HealthSummary = z.infer<typeof healthSummarySchema>;
