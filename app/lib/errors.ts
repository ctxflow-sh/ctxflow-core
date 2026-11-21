/** Human-readable message of a failed request (Nitro `statusMessage`, Better Auth `message`). */
export function errorMessage(error: unknown, fallback: string): string {
  if (typeof error === "object" && error !== null) {
    if (
      "statusMessage" in error &&
      typeof error.statusMessage === "string" &&
      error.statusMessage !== ""
    ) {
      return error.statusMessage;
    }
    if (
      "message" in error &&
      typeof error.message === "string" &&
      error.message !== ""
    ) {
      return error.message;
    }
  }
  return fallback;
}
