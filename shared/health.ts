/**
 * Health of an environment (UX pass, phase 3, B1): the landing view. Four primary tiles, a row of
 * secondary figures, at most 5 "Needs attention" rows and the figures that are not measured. The
 * contract of `GET /api/environments/:environmentId/health`, one definition for server and web.
 */
import { z } from "zod";
import type { AgentRef } from "./agent-read";
import type { SignalId } from "./capabilities";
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
}
