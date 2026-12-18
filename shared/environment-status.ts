import { z } from "zod";
import { keyRejectionSchema } from "./api-keys";
import { SIGNALS } from "./capabilities";

/**
 * Overall ingest state of one environment, in priority order: a pending key rejection, no live key
 * and no data, then the state of the agent (waiting, silent or receiving). The ingestion pipeline
 * never changes it: it is reported on its own (`ingestion`).
 */
const ingestStateSchema = z.enum([
  "rejected",
  "waiting",
  "no_key",
  "silent",
  "receiving",
]);
export type IngestState = z.infer<typeof ingestStateSchema>;

/** No event of any signal for longer than this makes an environment `silent`. */
export const SILENT_AFTER_MS = 24 * 60 * 60 * 1000;

/** Kind of an environment: Development is quiet by design, so its silence is not a warning. */
export const ENVIRONMENT_KINDS = [
  "development",
  "staging",
  "production",
  "other",
] as const;
export type EnvironmentKind = (typeof ENVIRONMENT_KINDS)[number];
const environmentKindSchema = z.enum(ENVIRONMENT_KINDS);

/** Tone of an ingest state in the fixed palette (aqua is never a state). */
export type IngestTone = "ok" | "attention" | "failed" | "neutral";

/** Tone of `state`: `silent` is grey in Development and amber in every other environment. */
export function ingestTone(
  state: IngestState,
  kind: EnvironmentKind,
): IngestTone {
  switch (state) {
    case "receiving":
      return "ok";
    case "rejected":
      return "failed";
    case "silent":
      return kind === "development" ? "neutral" : "attention";
    case "waiting":
    case "no_key":
      return "neutral";
  }
}

/** Tone of one side of the ingest: the ingestion runs on changes only, so its silence is never an alert. */
export function sideTone(
  state: SideState,
  kind: EnvironmentKind,
  side: "agent" | "ingestion",
): IngestTone {
  if (state === "receiving") return "ok";
  if (state === "silent" && side === "agent" && kind !== "development")
    return "attention";
  return "neutral";
}

/** State of one side (agent or ingestion): no data yet, silent for over a day, or receiving. */
const sideStateSchema = z.enum(["waiting", "silent", "receiving"]);
export type SideState = z.infer<typeof sideStateSchema>;

/** The newest pending rejection plus the key it hit, so the line can name it. */
const statusRejectionSchema = keyRejectionSchema.extend({
  keyId: z.string(),
  keyName: z.string(),
});

/** Params of `GET /api/environments/:environmentId/status`. */
export const environmentStatusParamsSchema = z.object({
  environmentId: z.string().min(1),
});

/** One side of the ingest: its state and the newest event of its signals (ISO 8601; null before the first). */
const sideStatusSchema = z.object({
  state: sideStateSchema,
  lastEventAt: z.iso.datetime().nullable(),
});

/**
 * Response of `GET /api/environments/:environmentId/status`, and the `status` of every row of
 * `GET /api/projects/:projectId/environments`.
 */
export const environmentStatusSchema = z.object({
  environmentId: z.string(),
  kind: environmentKindSchema,
  /** Overall state: `rejected` and `no_key` come from the keys and cover both sides, else the agent's. */
  state: ingestStateSchema,
  /** The agent's traces. Never `silent` before its first trace. */
  agent: sideStatusSchema,
  /** The instrumented ingestion; null when it never sent anything. */
  ingestion: sideStatusSchema.nullable(),
  /** Same as `agent.lastEventAt`. */
  lastEventAt: z.iso.datetime().nullable(),
  /** Set only in `rejected`: the newest pending 401. Null for callers without `apiKey:read`. */
  rejection: statusRejectionSchema.nullable(),
  /** Agent-side signals in state `stopped` while turns keep arriving. */
  stopped: z.array(
    z.object({
      signal: z.enum(SIGNALS),
      name: z.string(),
      daysAgo: z.number().int(),
    }),
  ),
  /** Keys that are not revoked. */
  activeKeys: z.number().int(),
});
export type EnvironmentStatus = z.infer<typeof environmentStatusSchema>;

/** A row of `GET /api/projects/:projectId/environments`. */
export const environmentRowSchema = z.object({
  id: z.string(),
  projectId: z.string(),
  name: z.string(),
  slug: z.string(),
  /** ISO 8601. */
  createdAt: z.iso.datetime(),
  status: environmentStatusSchema,
});

const SIDE_RANK: Record<SideState, number> = {
  silent: 3,
  waiting: 2,
  receiving: 1,
};

/** The one glyph of an environment: the keys' state, else the worse of the agent and the ingestion. */
export function glyphOf(status: EnvironmentStatus): {
  state: IngestState;
  tone: IngestTone;
} {
  if (status.state === "rejected" || status.state === "no_key")
    return { state: status.state, tone: ingestTone(status.state, status.kind) };
  const ing = status.ingestion;
  const side =
    ing !== null && SIDE_RANK[ing.state] > SIDE_RANK[status.agent.state]
      ? { side: ing, name: "ingestion" as const }
      : { side: status.agent, name: "agent" as const };
  return {
    state: side.side.state,
    tone: sideTone(side.side.state, status.kind, side.name),
  };
}
