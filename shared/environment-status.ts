import { z } from "zod";
import { pendingRejection, type KeyRejection } from "./api-keys";
import type { EnvironmentCapabilities, SignalId } from "./capabilities";
import type { ApiKeySummary } from "./tenancy";

/**
 * Ingest state of one environment, in priority order: a pending key rejection, then no data yet
 * (with or without a live key), then silence, else receiving.
 */
export const INGEST_STATES = [
  "rejected",
  "waiting",
  "no_key",
  "silent",
  "receiving",
] as const;
export type IngestState = (typeof INGEST_STATES)[number];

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

/** The newest pending rejection plus the key it hit, so the line can name it. */
export interface StatusRejection extends KeyRejection {
  keyId: string;
  keyName: string;
}

/** Params of `GET /api/environments/:environmentId/status`. */
export const environmentStatusParamsSchema = z.object({
  environmentId: z.string().min(1),
});

/**
 * Response of `GET /api/environments/:environmentId/status`, and the `status` of every row of
 * `GET /api/projects/:projectId/environments`.
 */
export interface EnvironmentStatus {
  environmentId: string;
  kind: EnvironmentKind;
  state: IngestState;
  /** ISO 8601: newest event of any signal; null before the first one. */
  lastEventAt: string | null;
  /** Set only in `rejected`: the newest pending 401. */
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

/** Newest `lastSeen` over all signals, ISO 8601; null when none was ever seen. */
function newestEvent(caps: EnvironmentCapabilities): string | null {
  let newest: string | null = null;
  for (const s of caps.signals) {
    if (
      s.lastSeen !== null &&
      (newest === null || Date.parse(s.lastSeen) > Date.parse(newest))
    )
      newest = s.lastSeen;
  }
  return newest;
}

/** The ingest status of an environment from its keys and signals at `now` (ms since epoch). */
export function deriveStatus(
  keys: readonly ApiKeySummary[],
  capabilities: EnvironmentCapabilities,
  environmentKind: EnvironmentKind,
  now: number,
): EnvironmentStatus {
  const lastEventAt = newestEvent(capabilities);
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
  let state: IngestState;
  if (rejection !== null) state = "rejected";
  else if (lastEventAt === null)
    state = activeKeys === 0 ? "no_key" : "waiting";
  else if (now - Date.parse(lastEventAt) > SILENT_AFTER_MS) state = "silent";
  else state = "receiving";
  return {
    environmentId: capabilities.environmentId,
    kind: environmentKind,
    state,
    lastEventAt,
    rejection,
    stopped,
    activeKeys,
  };
}
