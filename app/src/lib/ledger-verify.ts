/** Pure helpers of the chain verification of the ledger viewer: what a run is, the texts, the pace. */
import type {
  LedgerVerificationBody,
  LedgerVerificationLimitBody,
} from "@/generated/api/types.gen";

/** Milliseconds between two reads of a verification that is running. */
export const VERIFY_POLL_MS = 1500;
/** Verifications the page reads: the newest is the one that runs, or the last result. */
export const VERIFY_LIST_LIMIT = 5;
/** Milliseconds a success toast stays. */
export const VERIFY_TOAST_OK_MS = 6000;

/** Name of the phase a run reports (the server declares the codes). */
const VERIFY_PHASE_NAME: Record<
  NonNullable<LedgerVerificationBody["phase"]>,
  string
> = {
  floor: "Reading the floor and the head",
  chain: "Checking the chain",
  head: "Checking that the head closes",
};

/** What the status row shows for a run in progress. */
export type VerifyActivity = "queued" | "running" | "paused";

/** The activity of a run, null when it ended. */
export function activityOf(
  run: LedgerVerificationBody | undefined,
): VerifyActivity | null {
  if (run === undefined) return null;
  if (run.status === "queued") return "queued";
  if (run.status === "running") return run.paused ? "paused" : "running";
  return null;
}

/** Whether a run has ended (its result or its error is final). */
export function isEnded(run: LedgerVerificationBody): boolean {
  return run.status === "succeeded" || run.status === "failed";
}

/** The newest run when it is in progress. */
export function activeRun(
  runs: LedgerVerificationBody[],
): LedgerVerificationBody | undefined {
  const newest = runs[0];
  return newest !== undefined && !isEnded(newest) ? newest : undefined;
}

/** How the last ended run left the chain. */
export type LastVerification =
  | { kind: "none" }
  | { kind: "intact"; at: string; upTo: number; fromSeq: number | null }
  | { kind: "broken"; at: string; seq: number; reason: string }
  | { kind: "unfinished"; at: string; reason: string };

/** The last ended run among `runs` (newest first), as the idle row tells it. */
export function lastVerification(
  runs: LedgerVerificationBody[],
): LastVerification {
  const run = runs.find(isEnded);
  if (run === undefined) return { kind: "none" };
  const at = run.finishedAt ?? run.requestedAt;
  if (run.status === "failed" || run.result === null)
    return { kind: "unfinished", at, reason: run.error ?? "unknown error" };
  const { result } = run;
  if (!result.ok && result.error !== null)
    return {
      kind: "broken",
      at,
      seq: result.error.seq,
      reason: result.error.reason,
    };
  return {
    kind: "intact",
    at,
    upTo: result.upTo,
    // The retention removed events ahead of the check: it covers the chain from the new floor on.
    fromSeq:
      result.floorRaised && result.floor !== null ? result.floor + 1 : null,
  };
}

/** The `seq` where the last verification found the chain broken, null when it did not. */
export function brokenSeqOf(last: LastVerification): number | null {
  return last.kind === "broken" ? last.seq : null;
}

/** Whether the daily limit is used up. */
export function limitReached(limit: LedgerVerificationLimitBody): boolean {
  return limit.perDay !== null && limit.usedToday >= limit.perDay;
}

const MINUTE = 60_000;
const HOUR = 3_600_000;

/** A length of time: "40 s", "5 min", "2.5 h". */
function durationText(ms: number): string {
  if (ms >= 2 * HOUR) return `${+(ms / HOUR).toFixed(1)} h`;
  if (ms >= MINUTE) return `${Math.round(ms / MINUTE)} min`;
  return `${Math.max(1, Math.round(ms / 1000))} s`;
}

/** "just now" under a minute, else "5 min ago". */
export function agoText(ms: number): string {
  return ms < MINUTE ? "just now" : `${durationText(ms)} ago`;
}

/** "Daily limit reached. ... again at 02:00 CET, in 5 h." (the next 00:00 UTC in the zone of the viewer). */
export function limitText(
  limit: LedgerVerificationLimitBody,
  now: number,
  locale?: string,
): string {
  const reset = new Date(limit.resetsAt);
  const parts = new Intl.DateTimeFormat(locale, {
    hour: "2-digit",
    minute: "2-digit",
    hourCycle: "h23",
    timeZoneName: "short",
  }).formatToParts(reset);
  const pick = (type: string): string =>
    parts.find((p) => p.type === type)?.value ?? "";
  const clock = `${pick("hour")}:${pick("minute")} ${pick("timeZoneName")}`;
  const left = Math.max(0, reset.getTime() - now);
  return `Daily limit reached. Verify chain is available again at ${clock}, in ${durationText(left)}.`;
}

/** A read of the progress of a run: when it was read and how many events were done. */
export interface PaceSample {
  at: number;
  done: number;
}

/** Samples kept to measure the pace: the last few reads. */
export const PACE_SAMPLES = 6;

/**
 * Time left in the phase, from the pace of the last reads: null until there are two samples that moved,
 * "less than 1 min" when under a minute.
 */
export function timeLeftText(
  samples: PaceSample[],
  done: number,
  total: number | null,
): string | null {
  const first = samples[0];
  const last = samples.at(-1);
  if (total === null || first === undefined || last === undefined) return null;
  const elapsed = last.at - first.at;
  const moved = last.done - first.done;
  if (samples.length < 2 || elapsed <= 0 || moved <= 0) return null;
  const left = ((total - done) / moved) * elapsed;
  return left < MINUTE
    ? "less than 1 min left"
    : `about ${durationText(left)} left`;
}

/** The progress of the phase of a run: the percent (floored) and the numbers of the bar. */
export interface PhaseProgress {
  /** The phase counts events (only the check of the chain does). */
  counts: boolean;
  done: number;
  /** Null when the total is not known. */
  total: number | null;
  percent: number;
}

/** The progress of the current phase: phases 1 and 3 have no counts and their bar is empty until they end. */
export function phaseProgress(run: LedgerVerificationBody): PhaseProgress {
  if (run.phase !== "chain")
    return { counts: false, done: 0, total: 1, percent: 0 };
  // Never more done than total, never a negative total (the floor may rise above the head the run started with).
  const total = run.total === null ? null : Math.max(run.total, 0);
  const done =
    total === null
      ? Math.max(run.done, 0)
      : Math.min(Math.max(run.done, 0), total);
  const percent =
    total === null || total === 0
      ? 0
      : Math.min(100, Math.floor((done / total) * 100));
  return { counts: true, done, total, percent };
}

const NUMBER = new Intl.NumberFormat("en-US");

/** A count with thousands separators ("1,240,000"). */
function countText(n: number): string {
  return NUMBER.format(n);
}

/** The step line of a run: "Step 2 of 3 · Checking the chain · 1,240 of 4,918 events · about 9 min left". */
export function stepLine(
  run: LedgerVerificationBody,
  progress: PhaseProgress,
  timeLeft: string | null,
): string {
  const parts = [
    `Step ${Math.max(run.phaseIndex, 1)} of ${run.phaseCount}`,
    run.phase === null ? "" : VERIFY_PHASE_NAME[run.phase],
  ];
  if (progress.counts) {
    parts.push(
      progress.total === null
        ? `${countText(progress.done)} events checked`
        : `${countText(progress.done)} of ${countText(progress.total)} events`,
    );
    if (timeLeft !== null) parts.push(timeLeft);
  }
  return parts.filter((p) => p !== "").join(" · ");
}
