/** A rejection older than this no longer says why data is missing now. */
const RECENT_REJECTION_MS = 60 * 60 * 1000;

/** A key's last rejection: when and why. */
export interface KeyRejection<Reason extends string> {
  /** ISO 8601 time of the rejection. */
  at: string;
  reason: Reason;
}

/** What the rules read of an environment key: the use and the last rejection of the key. */
export interface KeyActivity<Reason extends string> {
  lastUsedAt: string | null;
  lastRejectedAt: string | null;
  lastRejectionReason: Reason | null;
}

/**
 * The last 401 of a key that still matters: after the key's last accepted request (a key that
 * works again is not a problem) and, when `nowMs` is given, not older than {@link RECENT_REJECTION_MS}.
 */
export function pendingRejection<Reason extends string>(
  key: KeyActivity<Reason>,
  nowMs?: number,
): KeyRejection<Reason> | null {
  if (key.lastRejectedAt === null || key.lastRejectionReason === null)
    return null;
  const at = Date.parse(key.lastRejectedAt);
  if (key.lastUsedAt !== null && Date.parse(key.lastUsedAt) >= at) return null;
  if (nowMs !== undefined && nowMs - at > RECENT_REJECTION_MS) return null;
  return { at: key.lastRejectedAt, reason: key.lastRejectionReason };
}

/** The most recent pending rejection among `keys`, or null. */
export function latestRejection<Reason extends string>(
  keys: readonly KeyActivity<Reason>[],
  nowMs?: number,
): KeyRejection<Reason> | null {
  let latest: KeyRejection<Reason> | null = null;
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
