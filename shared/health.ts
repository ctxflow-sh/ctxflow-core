/**
 * Health of an environment (UX pass, phase 3, B1): the landing view. Four primary tiles, a row of
 * secondary figures, at most 5 "Needs attention" rows and the figures that are not measured. The
 * contract of `GET /api/environments/:environmentId/health`, one definition for server and web.
 */
import { z } from "zod";
import type { AgentRef } from "./agent-read";
import type { SignalId } from "./capabilities";
import type { ApiKeyRejectionReason } from "./tenancy";
import type { Figure, LagStats, Ratio } from "./data-views";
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
export type HealthFigureId =
  HealthTileId | "failed-retrievals" | "context-delivered" | "index-lag";

/** People-facing name of each figure: 2-3 plain words, never a code. */
export const HEALTH_FIGURE_LABEL: Record<HealthFigureId, string> = {
  stale: "Stale context",
  "missing-retrieval": "Missing retrieval",
  "never-retrieved": "Never retrieved",
  "failed-tools": "Failed tools",
  "failed-retrievals": "Failed retrievals",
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
export interface IngestReceived {
  spans: number;
  traces: number;
  byDay: { day: string; spans: number; traces: number }[];
}

/** The last 401 of a key (the only one kept: there is no count). */
export interface KeyLastRejection {
  keyId: string;
  keyName: string;
  /** ISO 8601. */
  at: string;
  reason: ApiKeyRejectionReason;
}

/** The newest run of a pipeline name. */
export interface PipelineLastRun {
  /** Pipeline name; null for a run with none. */
  name: string | null;
  runRef: string;
  /** Distinct step names of the run by first start (at most `RUN_STEP_NAMES_SHOWN`); what names a run with no `name`. */
  stepNames: string[];
  /** How many distinct step names the run has, also the ones `stepNames` leaves out. */
  stepNameCount: number;
  /** ISO 8601. */
  startedAt: string;
  /** `failed` before `open` before `ok`, as the run page shows it. */
  status: "ok" | "failed" | "open";
}

/** Runs started in the range, in total and per UTC day. */
export interface PipelineRunCounts {
  total: number;
  byDay: { day: string; runs: number }[];
}

/** Run duration (first step start to last step end) of the closed runs of the range. */
export interface RunDuration {
  p50Ms: number;
  p95Ms: number;
  /** Closed runs the percentiles are over. */
  runs: number;
}

/** New artifacts and new versions of one `kind` (`""` is a plain value). */
interface ArtifactKindCount {
  kind: string;
  artifacts: number;
  versions: number;
}

/** Artifacts and versions first seen in the range: totals per kind and per UTC day. */
export interface ArtifactsCreated {
  byKind: ArtifactKindCount[];
  byDay: { day: string; artifacts: number; versions: number }[];
}

/** Chunk writes (insert, update) and deletes the index events recorded in the range. */
export interface ChunkWrites {
  written: number;
  deleted: number;
}

/** Turns that received an item whose version was already replaced when it was read, per UTC day. */
export interface FreshnessTrend {
  /** Turns with at least one item of known state, and those with a stale one among them. */
  turns: Ratio;
  byDay: { day: string; known: number; stale: number }[];
}

/** The figures of the data side. A figure with no signal is `unavailable` with the reason, never 0. */
export interface HealthData {
  ingest: {
    received: Figure<IngestReceived>;
    /** Newest event per side (ISO 8601); null before the first. */
    lastReceived: { agent: string | null; ingestion: string | null };
    /** Last rejection of each key that has one; unavailable without `apiKey:read`. */
    rejections: Figure<KeyLastRejection[]>;
  };
  pipelines: {
    runs: Figure<PipelineRunCounts>;
    /** Runs with a failed step no later attempt took over, over the runs of the range. */
    failedRuns: Figure<Ratio>;
    /** Distinct inputs of failed steps that did not get through, in the runs of the range. */
    notThrough: Figure<number>;
    duration: Figure<RunDuration>;
    /** The newest run of each pipeline name (all time), newest first, at most {@link MAX_LAST_RUNS}. */
    lastRuns: Figure<{ runs: PipelineLastRun[]; more: number }>;
  };
  artifacts: {
    created: Figure<ArtifactsCreated>;
    /** Documents that got a version after their first one in the range. */
    documentsUpdated: Figure<number>;
    chunks: Figure<ChunkWrites>;
  };
  freshness: Figure<FreshnessTrend>;
}

/** The headline of the delivered context: items over turns. */
export interface DeliveredSummary {
  chunks: number;
  turns: number;
  /** Items over turns (the field is `chunks` for compatibility: it counts chunks and records). */
  perTurn: number;
}

/** One "Needs attention" row. The server ranks them (red first, then by count). */
export type AttentionItem =
  | {
      kind: "failed_tool";
      tool: string;
      calls: number;
      /** The newest turn with a failed call of the tool (the row opens it by `turnRef`). */
      turnId: number;
      turnRef: string;
    }
  | {
      kind: "stale_document";
      /** The C1 `source_id` of the document (the `?document=` filter of Conversations). */
      documentRef: string;
      /** Title the instrumentation declared for the document; null when none. */
      sourceTitle: string | null;
      /** True when the source was deleted, false when it changed after the version served. */
      deleted: boolean;
      turns: number;
    }
  | { kind: "no_retrieval"; agent: AgentRef; turns: number }
  | {
      kind: "deleted_still_indexed";
      documentRef: string;
      sourceTitle: string | null;
      chunks: number;
    }
  | { kind: "stopped_signal"; signal: SignalId; name: string; daysAgo: number };

/**
 * A figure Health cannot measure, and the signal that would unlock it. Only signals this version
 * collects: the others stay on Data received.
 */
export interface NotMeasured {
  figure: HealthFigureId;
  /** People-facing name of the figure ("Stale context"). */
  label: string;
  signal: SignalId;
  docsPath: string | null;
}

/** Response of `GET /api/environments/:environmentId/health`. */
export interface HealthSummary {
  environmentId: string;
  /** The range applied (ISO 8601); null bounds are open (all time). */
  range: { from: string | null; to: string | null };
  /** Turns in the range. */
  turns: number;
  /** ISO 8601: the newest turn of the environment, of all time (an empty range says when data last came). */
  lastTurnAt: string | null;
  /**
   * Each tile as numerator over denominator. `unavailable` when a signal it needs is missing
   * (`unlockedBy` set) or there is nothing to count in the range (`unlockedBy` null).
   */
  tiles: Record<HealthTileId, Figure<Ratio>>;
  /** Turns per UTC day, oldest first: the days up to the range end, or to the newest turn. */
  turnsByDay: { day: string; turns: number }[];
  /**
   * Failed retrieval calls (generic retrieval, rerank) over those calls: not tool calls, so they are
   * not in the `failed-tools` tile. A native retrieval tool is a tool call and is counted there.
   */
  failedRetrievals: Figure<Ratio>;
  /** Items (chunks and records) given to the model per turn (the delivered-context view). */
  contextDelivered: Figure<DeliveredSummary>;
  /** Source to index lag (median and p95 seconds), from the index health view. */
  indexLag: Figure<Pick<LagStats, "medianS" | "p95S">>;
  /** Signals `active` over the signals this version collects. */
  dataReceived: { active: number; collected: number };
  /** At most {@link MAX_ATTENTION} rows. */
  attention: AttentionItem[];
  /** Rows the cap left out. */
  moreAttention: number;
  notMeasured: NotMeasured[];
  /** The data side: ingestion, pipelines, artifacts and freshness of the context. */
  data: HealthData;
}
