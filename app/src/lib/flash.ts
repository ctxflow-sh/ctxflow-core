/** A one-shot message that survives a full page reload (shown once, by the root component). */
const KEY = "ctxflow:flash";

/** Returns the stored message and removes it, or null. */
export function takeFlash(): string | null {
  try {
    const message = sessionStorage.getItem(KEY);
    if (message !== null) sessionStorage.removeItem(KEY);
    return message;
  } catch {
    return null;
  }
}
