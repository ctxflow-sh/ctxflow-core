import type { ApiKeyRejectionReason, ApiKeySummary } from "~~/shared/tenancy";

/** A rejection older than this no longer says why data is missing now. */
export const RECENT_REJECTION_MS = 60 * 60 * 1000;

/** One word per reason, as shown after "Rejected 2 min ago". */
export const REJECTION_LABEL: Record<ApiKeyRejectionReason, string> = {
  revoked: "revoked",
  wrong_secret: "wrong secret",
};

/** What each reason means and what to do, for the (i) popover. */
export const REJECTION_HELP: Record<ApiKeyRejectionReason, string> = {
  revoked:
    "A request used a key that was revoked, so ctxflow answered 401 and the collector drops that data. Create a new key and put it in the collector.",
  wrong_secret:
    "A request used this key's prefix with a different secret, so ctxflow answered 401 and the collector drops that data. Copy the full key again into the collector (CTXFLOW_API_KEY).",
};

/** A key's last rejection: when and why. */
export interface KeyRejection {
  at: string;
  reason: ApiKeyRejectionReason;
}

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

/** `just now`, `2 min ago`, `3 h ago`, `2 d ago`. */
export function formatAgo(iso: string, nowMs: number): string {
  const seconds = Math.max(0, Math.round((nowMs - Date.parse(iso)) / 1000));
  if (seconds < 60) return "just now";
  const minutes = Math.floor(seconds / 60);
  if (minutes < 60) return `${minutes} min ago`;
  const hours = Math.floor(minutes / 60);
  return hours < 24 ? `${hours} h ago` : `${Math.floor(hours / 24)} d ago`;
}
