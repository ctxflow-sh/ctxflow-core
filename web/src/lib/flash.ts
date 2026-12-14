/** A one-shot message that survives a full page reload (shown once, by the root component). */
const KEY = "ctxflow:flash";

/** Stores `message` to show after the next reload. */
export function setFlash(message: string): void {
  try {
    sessionStorage.setItem(KEY, message);
  } catch {
    // Storage blocked: the message is lost, nothing else depends on it.
  }
}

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
