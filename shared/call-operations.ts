/** Longest window an aggregate takes. The UI defaults to the last 24 hours. */
const MAX_WINDOW_DAYS = 30;
export const MAX_WINDOW_MS = MAX_WINDOW_DAYS * 24 * 3_600_000;
