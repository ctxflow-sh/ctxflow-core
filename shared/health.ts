/**
 * Health of an environment (UX pass, phase 3, B1): the landing view. Four primary tiles, a row of
 * secondary figures, at most 5 "Needs attention" rows and the figures that are not measured. The
 * data comes from `GET /api/environments/:environmentId/health`; this file keeps what the UI adds to it.
 */
/** The four primary tiles, in display order. */
export const HEALTH_TILES = [
  "stale",
  "missing-retrieval",
  "never-retrieved",
  "failed-tools",
] as const;
export type HealthTileId = (typeof HEALTH_TILES)[number];

/** People-facing name of each figure: 2-3 plain words, never a code. */
export const HEALTH_FIGURE_LABEL = {
  stale: "Stale context",
  "missing-retrieval": "Missing retrieval",
  "never-retrieved": "Never retrieved",
  "failed-tools": "Failed tools",
  "failed-retrievals": "Failed retrieval calls",
  "context-delivered": "Items per turn",
  "index-lag": "Lag from source change",
} as const;
