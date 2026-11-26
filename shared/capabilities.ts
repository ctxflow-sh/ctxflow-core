import { z } from "zod";
import type { UsageNotEvaluated } from "../server/semconv/generated";
import type { SignalUnlock } from "./data-views";

/** Signals of core-architecture §2.5, in order. Single source: the `signal_kind` DB enum is built from it. */
export const SIGNALS = [
  "S1",
  "S2",
  "S3",
  "S4",
  "S5",
  "S6",
  "S7",
  "S8",
  "S9",
  "S10",
  "S11",
] as const;
export type SignalId = (typeof SIGNALS)[number];

/** Signals the normalizer derives from the canonical rows; S7 is aggregated from spans. */
export const DERIVED_SIGNALS = ["S1", "S2", "S3", "S4", "S5", "S6"] as const;

/** What each signal is and the integration that unlocks it (core-architecture §2.5). */
export const SIGNAL_CATALOG: Record<
  SignalId,
  {
    name: string;
    /** The integration that unlocks it; for a signal this version does not collect, the release that brings it. */
    unlockedBy: string;
    /** False when this version of the core never records the signal (S8, S11). */
    collected: boolean;
  }
> = {
  S1: {
    collected: true,
    name: "Turn",
    unlockedBy:
      "Agent spans (OTel GenAI invoke_agent, OpenInference AGENT/CHAIN, ctxflow-otel agent.turn)",
  },
  S2: {
    collected: true,
    name: "Identity",
    unlockedBy: "session.id / gen_ai.conversation.id and user.id on the spans",
  },
  S3: {
    collected: true,
    name: "Tools",
    unlockedBy:
      "Tool spans (execute_tool, OpenInference TOOL, ctxflow-otel tool calls)",
  },
  S4: {
    collected: true,
    name: "Retrieval with ids",
    unlockedBy: "Retriever spans with document.id and score",
  },
  S5: {
    collected: true,
    name: "Item metadata",
    unlockedBy: "document.metadata on the retriever spans (C1 keys)",
  },
  S6: {
    collected: true,
    name: "Item content hash",
    unlockedBy:
      "Item text hashes (ctxflow.retrieval.item_hashes) from the ctxflow SDK, or the ctxflow collector for other instrumentation",
  },
  S7: {
    collected: true,
    name: "Usage",
    unlockedBy:
      "ctxflow.usage spans from the ctxflow SDK, or the ctxflow collector for other instrumentation",
  },
  S8: {
    collected: false,
    name: "Ingestion",
    unlockedBy:
      "Not collected by this version: the ingest.* spans of the ctxflow SDK count as index writes (S9) and source reads (S10)",
  },
  S9: {
    collected: true,
    name: "Index writes",
    unlockedBy:
      "ingest.upsert spans of the ctxflow SDK in your ingestion (chunk ids, C1, text hashes)",
  },
  S10: {
    collected: true,
    name: "Source reads",
    unlockedBy:
      "ingest.parse spans of the ctxflow SDK in your ingestion (source id, version, hash)",
  },
  S11: {
    collected: false,
    name: "Target system",
    unlockedBy:
      "Not collected by this version: the target-system audit connector arrives with M16",
  },
};

/** Params of `GET /api/environments/:environmentId/capabilities`. */
export const capabilitiesParamsSchema = z.object({
  environmentId: z.string().min(1),
});

/** Units that carry the signal over units that could: "3 of 5". Never a percentage. */
interface SignalCoverage {
  numerator: number;
  denominator: number;
}

/**
 * `active`: arriving. `stopped`: S2-S7 seen, then silent while turns (S1) keep arriving (the last
 * time it was seen is over 7 days before the last turn). `never_seen`: collected, never arrived.
 * `not_collected`: this version of the core never records it (S8, S11).
 */
export type SignalState = "active" | "stopped" | "never_seen" | "not_collected";

/** Signals that can be `stopped`: the agent-side ones, which arrive with every turn they cover. */
export const STOPPABLE_SIGNALS: readonly SignalId[] = [
  "S2",
  "S3",
  "S4",
  "S5",
  "S6",
  "S7",
];

/** A signal is `stopped` when its last event is more than this many days before the last turn. */
export const STOPPED_AFTER_DAYS = 7;

/** Why the usage evaluator did not evaluate a turn (`ctxflow.usage.not_evaluated` of the semconv registry). */
export type NotEvaluatedReason = UsageNotEvaluated;

/**
 * Turns the usage evaluator reported as not evaluated for `reason` (S7). They are not assessments: no
 * metric counts them, so `used` and `assessed` do not move. Only on S7, and only when there is at
 * least one.
 */
interface SignalUnevaluated {
  reason: NotEvaluatedReason;
  /** Turns reported, all time (the count stops growing once the cause is fixed). */
  turns: number;
  /** ISO 8601, start time of the latest span that reported one. */
  lastSeen: string;
  /** Section of the guide that explains the fix (`CTXFLOW_CUSTODY=collector`). */
  docsPath: string;
}

export interface SignalCapability {
  signal: SignalId;
  name: string;
  present: boolean;
  /** ISO 8601, event time; null while the signal is absent, or present but its rows carry no time. */
  firstSeen: string | null;
  lastSeen: string | null;
  /** Null when the signal has no denominator or is absent (the reader must not show 0 %). */
  coverage: SignalCoverage | null;
  /** The integration that unlocks the signal; null whenever it is present (also when `stopped`). */
  unlockedBy: string | null;
  /** False in S8 and S11: this version of the core never records them. */
  collected: boolean;
  state: SignalState;
  /** Whole days between this signal's `lastSeen` and the last turn; only when `stopped`. */
  stoppedDaysAgo: number | null;
  /** S9 and S10 arrive only when the ingestion runs: a quiet ingestion is not a stopped one. */
  emitsOnChange: boolean;
  /** Section of the guide that explains the integration; null when it is active or has none. */
  docsPath: string | null;
  /** Metrics, omission kinds and views that need this signal, derived from the catalogs. */
  unlocks: SignalUnlock[];
  /** Turns the usage evaluator could not evaluate; null when there are none and for every signal but S7. */
  unevaluated: SignalUnevaluated | null;
}

/**
 * Custody mode a producer declares (`ctxflow.custody.mode` resource attribute, ADR-014): `off`
 * (the SDK sends text), `on` (text removed in the SDK) or `collector` (removed by the customer's
 * collector).
 */
export const CUSTODY_MODES = ["off", "on", "collector"] as const;
export type CustodyMode = (typeof CUSTODY_MODES)[number];

/** A custody key id (`ctxflow.custody.key_id`): 8 lowercase hex that name a key without revealing it. */
export const CUSTODY_KEY_ID_PATTERN = /^[0-9a-f]{8}$/;

/** A key id counts as in use when a producer declared it within this many days. */
export const CUSTODY_KEY_RECENT_DAYS = 7;

/** A custody key id (`ctxflow.custody.key_id`, ADR-014) a producer of the environment declared. */
export interface CustodyKeySeen {
  keyId: string;
  /** ISO 8601: the last request that declared it (updated at most once an hour). */
  lastSeen: string;
}

/**
 * What the declared key ids say: `unknown` when none was declared in the last
 * {@link CUSTODY_KEY_RECENT_DAYS} days (no key, or an SDK that does not declare it: never shown as
 * "no key"), `configured` when one was, `mismatch` when several were (keyed values made with
 * different keys do not join).
 */
export type CustodyKeyState =
  | { state: "unknown" }
  | { state: "configured"; keyId: string }
  | { state: "mismatch"; keyIds: string[] };

/** The {@link CustodyKeyState} of the recent key ids of an environment. */
export function custodyKeyState(
  keys: readonly CustodyKeySeen[],
): CustodyKeyState {
  const [first] = keys;
  if (first === undefined) return { state: "unknown" };
  if (keys.length === 1) return { state: "configured", keyId: first.keyId };
  return { state: "mismatch", keyIds: keys.map((k) => k.keyId) };
}

/**
 * Why the ingest left an attribute out instead of rejecting the request (ADR-015): `unknown_key`, a
 * `ctxflow.*` key this core does not know (an SDK newer than the core); `over_limit`, past a limit
 * of the ingest (attributes per list, key length, value size, array length).
 */
export const IGNORED_ATTRIBUTE_REASONS = ["unknown_key", "over_limit"] as const;
export type IgnoredAttributeReason = (typeof IGNORED_ATTRIBUTE_REASONS)[number];

/**
 * Limits of the ingest past which an attribute is left out (ADR-015): attributes per list (span,
 * event, link, resource, scope; the OTel SDK default), characters of a key, characters of a string
 * of a value the ledger keeps, items of a list in such a value.
 */
export const ATTRIBUTE_LIMITS = {
  perList: 128,
  keyChars: 256,
  valueChars: 8192,
  listItems: 10_000,
} as const;

/** Days the ignored attributes are counted over. */
export const IGNORED_ATTRIBUTES_DAYS = 7;
/** Most frequent ignored keys returned. */
export const IGNORED_TOP_KEYS = 10;

/** One of the most frequent ignored keys. */
export interface IgnoredAttributeKey {
  /**
   * The key as received, cut to 120 characters. An unknown key is named only when it has the
   * shape of a registry key (`ctxflow.` and `a-z 0-9 _ .`, at most 120 characters), else
   * `ctxflow.<unprintable or invalid>`; another non-printable key is a placeholder too.
   */
  key: string;
  reason: IgnoredAttributeReason;
  count: number;
}

/**
 * Attributes the ingest of an environment left out in the last {@link IGNORED_ATTRIBUTES_DAYS}
 * days. Each process writes its counts at most once a minute, so a count can lag by a minute.
 */
export interface IgnoredAttributes {
  total: number;
  byReason: Record<IgnoredAttributeReason, number>;
  /** At most {@link IGNORED_TOP_KEYS}, most frequent first. */
  topKeys: IgnoredAttributeKey[];
  /** ISO 8601: the last time some were counted; null when none in the period. */
  lastSeen: string | null;
}

/** Response of `GET /api/environments/:environmentId/capabilities`: always S1..S11. */
export interface EnvironmentCapabilities {
  environmentId: string;
  signals: SignalCapability[];
  /** Custody mode the SDK last declared; null when no producer declared one. */
  custodyMode: CustodyMode | null;
  /**
   * Key ids declared in the last {@link CUSTODY_KEY_RECENT_DAYS} days, newest first; more than one
   * means values that do not join.
   */
  custodyKeys: CustodyKeySeen[];
  /** Attributes the ingest left out in the last {@link IGNORED_ATTRIBUTES_DAYS} days (ADR-015). */
  ignoredAttributes: IgnoredAttributes;
}

/** {@link IgnoredAttributes} when nothing was ignored. */
export function noIgnoredAttributes(): IgnoredAttributes {
  return {
    total: 0,
    byReason: { unknown_key: 0, over_limit: 0 },
    topKeys: [],
    lastSeen: null,
  };
}
