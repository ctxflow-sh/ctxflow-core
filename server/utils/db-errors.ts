/** True when a Postgres error is a unique violation (code 23505), also when wrapped by Drizzle. */
export function isUniqueViolation(error: unknown): boolean {
  let current: unknown = error;
  while (typeof current === "object" && current !== null) {
    if ("code" in current && current.code === "23505") return true;
    current = "cause" in current ? current.cause : undefined;
  }
  return false;
}

/**
 * Name and Postgres code of the innermost error, never its message: Drizzle wraps a failed
 * query in a message that holds the SQL and its parameters (which here would be span payloads).
 */
export function describeError(error: unknown): string {
  let current: unknown = error;
  while (
    typeof current === "object" &&
    current !== null &&
    "cause" in current &&
    current.cause
  ) {
    current = current.cause;
  }
  if (typeof current !== "object" || current === null) return "unknown";
  const name =
    "name" in current && typeof current.name === "string"
      ? current.name
      : "Error";
  const code =
    "code" in current && typeof current.code === "string"
      ? ` code=${current.code}`
      : "";
  return `${name}${code}`;
}

/** Postgres or driver code of the innermost error (`23505`, `ECONNRESET`...), if it has one. */
function innermostCode(error: unknown): string | undefined {
  let current: unknown = error;
  while (
    typeof current === "object" &&
    current !== null &&
    "cause" in current &&
    current.cause
  ) {
    current = current.cause;
  }
  return typeof current === "object" &&
    current !== null &&
    "code" in current &&
    typeof current.code === "string"
    ? current.code
    : undefined;
}

/**
 * True for failures that say nothing about the data being written: connection loss or refusal,
 * shutdown, serialization failure or deadlock, a lock that could not be taken, resource limits.
 * The normalizer never dead-letters an event because of one of them (the database may be down,
 * not the span poisoned); a failure without a code is not transient (a bug in our code).
 */
export function isTransientDbError(error: unknown): boolean {
  const code = innermostCode(error);
  if (code === undefined) return false;
  return (
    code.startsWith("08") ||
    code.startsWith("53") ||
    code.startsWith("40") ||
    code === "55P03" ||
    code === "57P01" ||
    code === "57P02" ||
    code === "57P03" ||
    code.startsWith("CONNECT") ||
    code.startsWith("ECONN") ||
    code === "ETIMEDOUT" ||
    code === "EPIPE"
  );
}
