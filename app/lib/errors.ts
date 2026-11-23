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

/** HTTP status of a failed request, when it has one. */
export function errorStatus(error: unknown): number | null {
  if (typeof error === "object" && error !== null) {
    if ("statusCode" in error && typeof error.statusCode === "number") {
      return error.statusCode;
    }
    if ("status" in error && typeof error.status === "number") {
      return error.status;
    }
  }
  return null;
}

/** True for a request that does not exist or is malformed (404, 400): a page of it is "not found", not a retry. */
export function isNotFound(error: unknown): boolean {
  const status = errorStatus(error);
  return status === 404 || status === 400;
}

/** True for a request cancelled by the browser (navigation away): not a failure to show. */
export function isAbort(error: unknown): boolean {
  if (!(error instanceof Error)) return false;
  return (
    error.name === "AbortError" ||
    (error.cause instanceof Error && error.cause.name === "AbortError")
  );
}
