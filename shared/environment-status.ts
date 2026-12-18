/**
 * Overall ingest state of one environment, in priority order: a pending key rejection, no live key
 * and no data, then the state of the agent (waiting, silent or receiving). The ingestion pipeline
 * never changes it: it is reported on its own (`ingestion`). The values are the ones of the status
 * the API returns; a new value there fails the type check where it reaches these rules.
 */
export type IngestState =
  "rejected" | "waiting" | "no_key" | "silent" | "receiving";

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
export type SideState = "waiting" | "silent" | "receiving";

const SIDE_RANK: Record<SideState, number> = {
  silent: 3,
  waiting: 2,
  receiving: 1,
};

/** The one glyph of an environment: the keys' state, else the worse of the agent and the ingestion. */
export function glyphOf(status: {
  state: IngestState;
  kind: EnvironmentKind;
  agent: { state: SideState };
  ingestion: { state: SideState } | null;
}): {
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
