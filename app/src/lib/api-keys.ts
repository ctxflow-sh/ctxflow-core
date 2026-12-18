import type { EnvkeysKeyBody } from "@/generated/api/types.gen";

/** Why ingestion rejected a request that can be attributed to a key. */
export type ApiKeyRejectionReason = NonNullable<
  EnvkeysKeyBody["lastRejectionReason"]
>;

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

/** `just now`, `2 min ago`, `3 h ago`, `2 d ago`. */
export function formatAgo(iso: string, nowMs: number): string {
  const seconds = Math.max(0, Math.round((nowMs - Date.parse(iso)) / 1000));
  if (seconds < 60) return "just now";
  const minutes = Math.floor(seconds / 60);
  if (minutes < 60) return `${minutes} min ago`;
  const hours = Math.floor(minutes / 60);
  return hours < 24 ? `${hours} h ago` : `${Math.floor(hours / 24)} d ago`;
}
