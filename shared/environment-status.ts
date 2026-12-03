import { z } from "zod";
import { pendingRejection, type KeyRejection } from "./api-keys";
import type { EnvironmentCapabilities, SignalId } from "./capabilities";
import type { ApiKeySummary } from "./tenancy";

/**
 * Overall ingest state of one environment, in priority order: a pending key rejection, no live key
 * and no data, then the state of the agent (waiting, silent or receiving). The ingestion pipeline
 * never changes it: it is reported on its own (`ingestion`).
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

/** Kind of an environment from its slug (`dev`, `staging`, `prod` are the defaults of every project). */
export function environmentKindOf(slug: string): EnvironmentKind {
  switch (slug) {
    case "dev":
      return "development";
    case "staging":
      return "staging";
    case "prod":
      return "production";
    default:
      return "other";
  }
}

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

/** The newest pending rejection plus the key it hit, so the line can name it. */
interface StatusRejection extends KeyRejection {
  keyId: string;
  keyName: string;
}

/** Params of `GET /api/environments/:environmentId/status`. */
export const environmentStatusParamsSchema = z.object({
  environmentId: z.string().min(1),
});

/** State of one side (agent or ingestion): no data yet, silent for over a day, or receiving. */
export type SideState = "waiting" | "silent" | "receiving";

/** One side of the ingest: its state and the newest event of its signals (ISO 8601; null before the first). */
export interface SideStatus {
  state: SideState;
  lastEventAt: string | null;
}

/**
 * Response of `GET /api/environments/:environmentId/status`, and the `status` of every row of
 * `GET /api/projects/:projectId/environments`.
 */
export interface EnvironmentStatus {
  environmentId: string;
  kind: EnvironmentKind;
  /** Overall state: `rejected` and `no_key` come from the keys and cover both sides, else the agent's. */
  state: IngestState;
  /** The agent's traces (S1). Never `silent` before its first trace. */
  agent: SideStatus;
  /** The instrumented ingestion (S9, S10); null when it never sent anything. */
  ingestion: SideStatus | null;
  /** Same as `agent.lastEventAt`. */
  lastEventAt: string | null;
  /** Set only in `rejected`: the newest pending 401. Null for callers without `apiKey:read`. */
  rejection: StatusRejection | null;
  /** Agent-side signals in state `stopped` while turns keep arriving. */
  stopped: { signal: SignalId; name: string; daysAgo: number }[];
  /** Keys that are not revoked. */
  activeKeys: number;
}

/** A row of `GET /api/projects/:projectId/environments`. */
export interface EnvironmentRow {
  id: string;
  projectId: string;
  name: string;
  slug: string;
  /** ISO 8601. */
  createdAt: string;
  status: EnvironmentStatus;
}

const INGESTION_SIGNALS: readonly SignalId[] = ["S9", "S10"];

/** Newest `lastSeen` among `signals` of the capabilities, ISO 8601; null when none was ever seen. */
function newestEvent(
  caps: EnvironmentCapabilities,
  signals: readonly SignalId[],
): string | null {
  let newest: string | null = null;
  for (const s of caps.signals) {
    if (
      signals.includes(s.signal) &&
      s.lastSeen !== null &&
      (newest === null || Date.parse(s.lastSeen) > Date.parse(newest))
    )
      newest = s.lastSeen;
  }
  return newest;
}

/** Newest event of each side (ISO 8601); null for a side that never sent anything. */
export function lastEventBySide(caps: EnvironmentCapabilities): {
  agent: string | null;
  ingestion: string | null;
} {
  return {
    agent: newestEvent(caps, ["S1"]),
    ingestion: newestEvent(caps, INGESTION_SIGNALS),
  };
}

function sideOf(lastEventAt: string | null, now: number): SideStatus {
  if (lastEventAt === null) return { state: "waiting", lastEventAt };
  const silent = now - Date.parse(lastEventAt) > SILENT_AFTER_MS;
  return { state: silent ? "silent" : "receiving", lastEventAt };
}

/** The ingest status of an environment from its keys and signals at `now` (ms since epoch). */
export function deriveStatus(
  keys: readonly ApiKeySummary[],
  capabilities: EnvironmentCapabilities,
  environmentKind: EnvironmentKind,
  now: number,
): EnvironmentStatus {
  const agent = sideOf(newestEvent(capabilities, ["S1"]), now);
  const ingestionLast = newestEvent(capabilities, INGESTION_SIGNALS);
  const ingestion = ingestionLast === null ? null : sideOf(ingestionLast, now);
  const activeKeys = keys.filter((k) => k.revokedAt === null).length;
  const stopped = capabilities.signals.flatMap((s) =>
    s.state === "stopped" && s.stoppedDaysAgo !== null
      ? [{ signal: s.signal, name: s.name, daysAgo: s.stoppedDaysAgo }]
      : [],
  );
  let rejection: StatusRejection | null = null;
  for (const k of keys) {
    const r = pendingRejection(k, now);
    if (
      r !== null &&
      (rejection === null || Date.parse(r.at) > Date.parse(rejection.at))
    )
      rejection = { ...r, keyId: k.id, keyName: k.name };
  }
  let state: IngestState = agent.state;
  if (rejection !== null) state = "rejected";
  else if (activeKeys === 0 && agent.lastEventAt === null && ingestion === null)
    state = "no_key";
  return {
    environmentId: capabilities.environmentId,
    kind: environmentKind,
    state,
    agent,
    ingestion,
    lastEventAt: agent.lastEventAt,
    rejection,
    stopped,
    activeKeys,
  };
}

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
