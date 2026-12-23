import { z } from "zod";
import { ApiError, errorCode, errorStatus } from "@/lib/errors";
import type {
  EvalsAddedTurnsBody,
  EvalsTurnSelectionBody,
} from "@/generated/api/types.gen";

/** A name for a turn that has no text read yet: the start of its trace id. */
export const shortTrace = (traceId: string): string => traceId.slice(0, 8);

/** Where adding the turns of a selection stands. */
export interface AddProgress {
  added: number;
  alreadyThere: number;
  leftOut: number;
  /** The cursor of the turns not read yet; null when the whole selection was read. */
  cursor: string | null;
  /** The queue has no room left and the selection was not read to its end. */
  queueFull: boolean;
}

export const NOTHING_ADDED: AddProgress = {
  added: 0,
  alreadyThere: 0,
  leftOut: 0,
  cursor: null,
  queueFull: false,
};

/** The counts so far with those of one more request. */
export function addedUp(
  total: AddProgress,
  page: EvalsAddedTurnsBody,
): AddProgress {
  return {
    added: total.added + page.added,
    alreadyThere: total.alreadyThere + page.alreadyThere,
    leftOut: total.leftOut + page.leftOut,
    cursor: page.more ? page.nextCursor : null,
    queueFull: page.queueFull,
  };
}

/** The counts of an addition as one sentence. */
export function addSummary(p: AddProgress): string {
  return `${p.added} added, ${p.alreadyThere} already there, ${p.leftOut} did not fit or no longer exist.`;
}

/** What a queue can be filled with: every variant of the body but the cursor. */
export type TurnSelection = Omit<EvalsTurnSelectionBody, "cursor">;

const zLimit = z.object({ code: z.literal("limit_reached"), max: z.number() });

/** True when the queue has no room for one more turn. */
export const isQueueFull = (error: unknown): boolean =>
  errorCode(error) === "limit_reached" &&
  zLimit.safeParse(error instanceof ApiError ? error.data : undefined).success;

/** True when the server refused because the reservation is not this person's now. */
export const isNotHeld = (error: unknown): boolean =>
  errorStatus(error) === 409;
