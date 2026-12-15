import { z } from "zod";
import { API_KEY_REJECTION_REASONS } from "./tenancy";
import type { ApiKeySummary } from "./tenancy";

/** A rejection older than this no longer says why data is missing now. */
const RECENT_REJECTION_MS = 60 * 60 * 1000;

/** A key's last rejection: when and why. */
export const keyRejectionSchema = z.object({
  at: z.iso.datetime(),
  reason: z.enum(API_KEY_REJECTION_REASONS),
});
export type KeyRejection = z.infer<typeof keyRejectionSchema>;

/**
 * The last 401 of a key that still matters: after the key's last accepted request (a key that
 * works again is not a problem) and, when `nowMs` is given, not older than {@link RECENT_REJECTION_MS}.
 */
export function pendingRejection(
  key: ApiKeySummary,
  nowMs?: number,
): KeyRejection | null {
  if (key.lastRejectedAt === null || key.lastRejectionReason === null)
    return null;
  const at = Date.parse(key.lastRejectedAt);
  if (key.lastUsedAt !== null && Date.parse(key.lastUsedAt) >= at) return null;
  if (nowMs !== undefined && nowMs - at > RECENT_REJECTION_MS) return null;
  return { at: key.lastRejectedAt, reason: key.lastRejectionReason };
}

/** The most recent pending rejection among `keys`, or null. */
export function latestRejection(
  keys: readonly ApiKeySummary[],
  nowMs?: number,
): KeyRejection | null {
  let latest: KeyRejection | null = null;
  for (const key of keys) {
    const rejection = pendingRejection(key, nowMs);
    if (
      rejection !== null &&
      (latest === null || Date.parse(rejection.at) > Date.parse(latest.at))
    )
      latest = rejection;
  }
  return latest;
}
