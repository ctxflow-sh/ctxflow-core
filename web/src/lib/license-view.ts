/** View helpers of the license screens. The server resolves the state; the UI only shows it. */

/** What the app-wide license banner says. */
export type LicenseBannerKind = "sub_end" | "grace" | "expired";

const DAY = new Intl.DateTimeFormat("en-GB", {
  timeZone: "UTC",
  day: "numeric",
  month: "short",
  year: "numeric",
});

/** `5 Dec 2026` (UTC) from epoch seconds. */
export function formatEpochDay(seconds: number): string {
  return DAY.format(new Date(seconds * 1000));
}

/** Where the activation token waits while the user signs in (this browser only, never sent to the server). */
const ACTIVATION_TOKEN_KEY = "ctxflow:license-activation-token";

/** Keeps the token for the page that activates (the sign-in may finish in another tab). */
export function stashActivationToken(token: string): void {
  localStorage.setItem(
    ACTIVATION_TOKEN_KEY,
    JSON.stringify({ token, at: Date.now() }),
  );
}
